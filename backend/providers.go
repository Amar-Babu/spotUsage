package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Provider type identifiers. Only these three are supported in this first
// pass — see the G-A1 plan for why full request/response schema translation
// (a caller sends one shape, any provider accepts it) is out of scope here:
// each provider adapter expects the request body already in that provider's
// own native shape. This gets routing + auth injection + model-field
// rewrite working across providers, which everything else in the SpotGateway
// roadmap (cost attribution, caching, load balancing) needs as a foundation.
const (
	ProviderTypeAnthropic = "anthropic"
	ProviderTypeOpenAI    = "openai"
	ProviderTypeGoogle    = "google"
)

// ProviderConfig describes one configured upstream LLM provider.
type ProviderConfig struct {
	// Type selects which ProviderAdapter handles this provider's requests:
	// "anthropic", "openai", or "google".
	Type string `json:"type"`
	// BaseURL overrides the provider type's default endpoint. Empty means
	// use the type's default (see defaultBaseURL). Kept overridable now
	// even though nothing uses it yet, since Azure/Bedrock-compatible
	// endpoints (a later roadmap item) will need it.
	BaseURL string `json:"base_url,omitempty"`
	// APIKeyEnv names an environment variable spotUsage reads this
	// provider's API key from at request time. Never stored in the DB in
	// plaintext — unlike Anthropic (where the caller's own Authorization
	// header is forwarded untouched), OpenAI/Google need a key injected
	// since the caller's header is Anthropic-shaped.
	APIKeyEnv string `json:"api_key_env,omitempty"`
	// Pricing is optional per-provider $/million-token rates, used to
	// compute cost_usd when recording provider_usage rows (see
	// backend/cost.go). Left unset, usage is still tracked in tokens —
	// cost is simply reported as 0, since Anthropic doesn't publish exact
	// per-plan rates and guessing would be worse than an honest unknown
	// (same "0 means unconfigured" convention Config.SessionTokenLimit
	// already uses).
	Pricing *ProviderPricing `json:"pricing,omitempty"`
}

// ProviderPricing is $ per million tokens, input and output priced
// separately since providers charge very different rates for each.
type ProviderPricing struct {
	InputPerMillionUSD  float64 `json:"input_per_million_usd"`
	OutputPerMillionUSD float64 `json:"output_per_million_usd"`
}

// ModelRoute maps an exposed model name to a specific provider + that
// provider's own model identifier. FallbackProvider, if set, names a
// second provider ID to try (with the same target Model name) when the
// primary Provider's circuit breaker is open or its request ultimately
// fails after retries — see gateway.go's failover handling.
type ModelRoute struct {
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	FallbackProvider string `json:"fallback_provider,omitempty"`
}

func defaultBaseURL(providerType string) string {
	switch providerType {
	case ProviderTypeOpenAI:
		return "https://api.openai.com"
	case ProviderTypeGoogle:
		return "https://generativelanguage.googleapis.com"
	default:
		return AnthropicAPIURL
	}
}

// ProviderAdapter transforms an outbound request for a specific provider:
// its own auth scheme, its own path shape, and (for the Anthropic adapter)
// the legacy model-mapping rewrite/rejection behavior.
type ProviderAdapter interface {
	// Rewrite mutates the outbound request in place — headers, path, and
	// body (model field) — for the given resolved target model.
	Rewrite(r *http.Request, model string) error
}

// anthropicAdapter preserves today's exact behavior: the caller's own
// Authorization header is forwarded untouched (see gateway.go's Start doc
// comment on why — this proxy doesn't inject SpotUsage's own credentials
// for the default provider), and the request body's "model" field is
// rewritten to the resolved target model when one was determined via
// ModelRoutes/ModelMappings.
type anthropicAdapter struct {
	cfg ProviderConfig
}

func (a *anthropicAdapter) Rewrite(r *http.Request, model string) error {
	if a.cfg.APIKeyEnv != "" {
		if key := os.Getenv(a.cfg.APIKeyEnv); key != "" {
			r.Header.Set("x-api-key", key)
		}
	}
	if model == "" {
		return nil
	}
	return rewriteModelField(r, model)
}

// openaiAdapter injects an OpenAI-style Bearer token. The request body is
// expected to already be in OpenAI's own request shape (see the package
// doc comment above) — only the model field and auth header are touched.
type openaiAdapter struct {
	cfg ProviderConfig
}

func (a *openaiAdapter) Rewrite(r *http.Request, model string) error {
	key := os.Getenv(a.cfg.APIKeyEnv)
	if key == "" {
		return fmt.Errorf("provider %q: environment variable %q is not set", ProviderTypeOpenAI, a.cfg.APIKeyEnv)
	}
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Del("x-api-key")
	if model == "" {
		return nil
	}
	return rewriteModelField(r, model)
}

// googleAdapter injects Google's x-goog-api-key header. Same native-shape
// assumption as openaiAdapter.
type googleAdapter struct {
	cfg ProviderConfig
}

func (a *googleAdapter) Rewrite(r *http.Request, model string) error {
	key := os.Getenv(a.cfg.APIKeyEnv)
	if key == "" {
		return fmt.Errorf("provider %q: environment variable %q is not set", ProviderTypeGoogle, a.cfg.APIKeyEnv)
	}
	r.Header.Set("x-goog-api-key", key)
	r.Header.Del("Authorization")
	r.Header.Del("x-api-key")
	if model == "" {
		return nil
	}
	return rewriteModelField(r, model)
}

// rewriteModelField rewrites the request body's top-level "model" field to
// the given value, leaving every other field untouched. Mirrors the body
// read/restore pattern the old applyModelMapping used.
func rewriteModelField(r *http.Request, model string) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		r.Body = io.NopCloser(bytes.NewReader(nil))
		return nil // let the proxy itself surface the read failure downstream
	}
	r.Body = io.NopCloser(bytes.NewReader(body)) // restored on every path below

	var payload map[string]interface{}
	if json.Unmarshal(body, &payload) != nil {
		return nil // not JSON (or empty body) — nothing to rewrite
	}

	payload["model"] = model
	newBody, err := json.Marshal(payload)
	if err != nil {
		return nil
	}

	r.Body = io.NopCloser(bytes.NewReader(newBody))
	r.ContentLength = int64(len(newBody))
	r.Header.Set("Content-Length", strconv.Itoa(len(newBody)))
	return nil
}

func newAdapter(providerID string, cfg ProviderConfig) (ProviderAdapter, error) {
	switch cfg.Type {
	case ProviderTypeOpenAI:
		return &openaiAdapter{cfg: cfg}, nil
	case ProviderTypeGoogle:
		return &googleAdapter{cfg: cfg}, nil
	case ProviderTypeAnthropic, "":
		return &anthropicAdapter{cfg: cfg}, nil
	default:
		return nil, fmt.Errorf("provider %q: unknown type %q", providerID, cfg.Type)
	}
}

// ProviderRouter resolves an exposed model name to the reverse proxy and
// adapter that should handle it, and holds one cached *httputil.ReverseProxy
// per configured provider (rebuilt on every config load — cheap and
// low-frequency, no diffing needed).
type ProviderRouter struct {
	proxies  map[string]*httputil.ReverseProxy
	adapters map[string]ProviderAdapter
	configs  map[string]ProviderConfig
}

// NewProviderRouter builds a router from the configured providers, always
// including an implicit "anthropic" entry even when Config.Providers is
// empty — this preserves today's zero-config default of proxying straight
// to Anthropic.
func NewProviderRouter(cfg *Config) *ProviderRouter {
	pr := &ProviderRouter{
		proxies:  make(map[string]*httputil.ReverseProxy),
		adapters: make(map[string]ProviderAdapter),
		configs:  make(map[string]ProviderConfig),
	}

	providers := map[string]ProviderConfig{
		"anthropic": {Type: ProviderTypeAnthropic},
	}
	for id, pc := range cfg.Providers {
		providers[id] = pc
	}

	for id, pc := range providers {
		base := pc.BaseURL
		if base == "" {
			base = defaultBaseURL(pc.Type)
		}
		target, err := url.Parse(base)
		if err != nil {
			continue // skip malformed provider config rather than failing router construction
		}
		adapter, err := newAdapter(id, pc)
		if err != nil {
			continue
		}
		proxy := httputil.NewSingleHostReverseProxy(target)
		proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("Proxy error: %v", err)
			http.Error(w, "Gateway error", http.StatusBadGateway)
		}
		breaker := globalBreakers.get(id, cfg.CircuitBreakerFailureThreshold, time.Duration(cfg.CircuitBreakerCooldownSeconds)*time.Second)
		proxy.Transport = newResilientRoundTripper(http.DefaultTransport, id, breaker, cfg.GatewayMaxRetries)
		proxy.ModifyResponse = func(resp *http.Response) error {
			return cacheModifyResponse(cfg, resp)
		}
		pr.proxies[id] = proxy
		pr.adapters[id] = adapter
		pr.configs[id] = pc
	}

	return pr
}

// Route resolves the given exposed model name to the proxy, adapter, and
// resolved target-model string that should handle this request, using a
// three-tier fallback:
//  1. Config.ModelRoutes[model] — explicit provider + target model.
//  2. Config.ModelMappings[model] — legacy single-provider mapping,
//     implicitly routed to "anthropic" (preserves existing configs with
//     zero migration).
//  3. No match — passthrough to "anthropic" with the model field left
//     untouched (today's zero-config default).
//
// The returned model string is "" when the request body should be left
// entirely as-is (tier 3, or tier 1/2 targeting Anthropic with no rewrite
// needed... in practice tiers 1/2 always resolve a model, only tier 3
// returns "").
func (pr *ProviderRouter) Route(model string, cfg *Config) (proxy *httputil.ReverseProxy, adapter ProviderAdapter, providerID string, targetModel string, err error) {
	if route, ok := cfg.ModelRoutes[model]; ok {
		providerID := route.Provider
		if providerID == "" {
			providerID = "anthropic"
		}
		proxy, ok := pr.proxies[providerID]
		if !ok {
			return nil, nil, "", "", fmt.Errorf("model route %q: provider %q is not configured (see `spotusage providers list`)", model, providerID)
		}
		return proxy, pr.adapters[providerID], providerID, route.Model, nil
	}

	if len(cfg.ModelMappings) > 0 {
		claudeModel, ok := cfg.ModelMappings[model]
		if !ok {
			return nil, nil, "", "", fmt.Errorf("no model mapping configured for %q (configured: %s) — see `spotusage models add`",
				model, mappingKeys(cfg.ModelMappings))
		}
		return pr.proxies["anthropic"], pr.adapters["anthropic"], "anthropic", claudeModel, nil
	}

	return pr.proxies["anthropic"], pr.adapters["anthropic"], "anthropic", "", nil
}

func mappingKeys(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

// extractModel reads (without consuming) the request body's top-level
// "model" field, restoring the body afterward.
func extractModel(r *http.Request) string {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		r.Body = io.NopCloser(bytes.NewReader(nil))
		return ""
	}
	r.Body = io.NopCloser(bytes.NewReader(body))

	var payload map[string]interface{}
	if json.Unmarshal(body, &payload) != nil {
		return ""
	}
	model, _ := payload["model"].(string)
	return model
}

// readAndReplaceBody fully reads r.Body into memory and replaces it with a
// fresh reader over that buffer, returning the buffered bytes so callers
// (gateway.go's failover handling) can reset the body again later for a
// retry against a different provider — the original r.Body can only be
// consumed once.
func readAndReplaceBody(r *http.Request) ([]byte, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		r.Body = io.NopCloser(bytes.NewReader(nil))
		return nil, err
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return body, nil
}

// extractModelFromBytes reads the top-level "model" field from an
// already-buffered request body, without touching any *http.Request.
func extractModelFromBytes(body []byte) string {
	var payload map[string]interface{}
	if json.Unmarshal(body, &payload) != nil {
		return ""
	}
	model, _ := payload["model"].(string)
	return model
}

// proxyFor returns the cached proxy+adapter for a specific provider ID
// (used by gateway.go's failover handling to look up a ModelRoute's
// FallbackProvider directly, bypassing Route's model-resolution logic).
func (pr *ProviderRouter) proxyFor(providerID string) (*httputil.ReverseProxy, ProviderAdapter, bool) {
	proxy, ok := pr.proxies[providerID]
	if !ok {
		return nil, nil, false
	}
	return proxy, pr.adapters[providerID], true
}
