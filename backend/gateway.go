package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"strconv"
	"time"

	"github.com/amarbabu/spotUsage/backend/db"
)

const AnthropicAPIURL = "https://api.anthropic.com"

// GatewayServer implements the HTTP proxy for Claude API requests. It relays
// to the resolved provider (see ProviderRouter — Anthropic by default,
// zero-config) and blocks based on real local usage (see UsageManager) —
// it does not estimate tokens from proxied request/response bodies itself,
// since that's a separate concern from the subscription-level session/weekly
// limits this gateway exists to protect.
type GatewayServer struct {
	port    int
	gateway *GatewayManager
	usage   *UsageManager
}

// NewGatewayServer creates a new gateway server
func NewGatewayServer(port int, gateway *GatewayManager, usage *UsageManager) *GatewayServer {
	return &GatewayServer{
		port:    port,
		gateway: gateway,
		usage:   usage,
	}
}

// Start starts the gateway server, bound to loopback only. This is a
// transparent reverse proxy (httputil.NewSingleHostReverseProxy) — it
// forwards each caller's own Authorization header straight through to
// Anthropic rather than injecting SpotUsage's own credentials, but anyone
// who could reach this port could still route arbitrary requests through
// it using whatever caller sends one, consuming that account's quota.
// SpotUsage's documented scope is single-user/single-machine (see
// EXECUTION_QUEUE.md); loopback is the only binding consistent with that.
func (gs *GatewayServer) Start() {
	http.HandleFunc("/v1/", gs.handleProxyRequest)
	http.HandleFunc("/health", gs.handleHealth)

	// nil handler -> http.DefaultServeMux, same as the http.HandleFunc calls
	// above previously relying on http.ListenAndServe(addr, nil)'s default.
	if err := listenLoopback(gs.port, nil, "Gateway Server"); err != nil && err != http.ErrServerClosed {
		log.Fatalf("Gateway Server error: %v", err)
	}
}

// handleProxyRequest handles incoming proxy requests
func (gs *GatewayServer) handleProxyRequest(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &responseRecorder{ResponseWriter: w}
	w = rec
	trace := &requestTraceState{}
	defer func() {
		enqueueTrace(db.RequestTrace{
			ProviderID: trace.providerID,
			Model:      trace.model,
			Method:     r.Method,
			Path:       r.URL.Path,
			StatusCode: rec.status,
			Outcome:    trace.outcome,
			CacheHit:   trace.cacheHit,
			LatencyMs:  time.Since(start).Milliseconds(),
		})
	}()

	if err := gs.checkGatewayAuth(r); err != nil {
		trace.outcome = "auth_rejected"
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]string{
				"type":    "authentication_error",
				"message": err.Error(),
			},
		})
		log.Printf("Request rejected: %v", err)
		return
	}

	if reason := gs.gateway.blockStatus(); reason.Blocked {
		trace.outcome = "blocked"
		w.Header().Set("Content-Type", "application/json")
		if reason.ResumeAt != nil {
			// RFC 7231 permits Retry-After as either an integer seconds
			// count or an HTTP-date; seconds is simpler for clients to
			// consume programmatically (the CLI, a future webui) than
			// parsing a date.
			seconds := int(time.Until(*reason.ResumeAt).Seconds())
			if seconds < 0 {
				seconds = 0
			}
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
		}
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]string{
				"type":    "rate_limit_error",
				"message": "Session or weekly usage threshold exceeded. Gateway is blocked.",
			},
		})
		if err := db.LogBlockedRequest(reason.Axis, r.Method, r.URL.Path); err != nil {
			log.Printf("failed to log blocked request: %v", err)
		}
		log.Printf("Request blocked: usage threshold exceeded")
		return
	}

	if !gs.gateway.state.IsRunning {
		trace.outcome = "service_unavailable"
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]string{
				"type":    "service_unavailable",
				"message": "Gateway is paused by user.",
			},
		})
		return
	}

	cfg, err := gs.gateway.config.LoadConfig()
	if err != nil {
		cfg = defaultConfig()
	}

	if blocked, spent := checkDailyBudget(cfg); blocked {
		trace.outcome = "budget_exceeded"
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPaymentRequired)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]string{
				"type":    "budget_exceeded_error",
				"message": fmt.Sprintf("Daily spend $%.2f has reached the $%.2f budget (see `spotusage config set --daily-budget-usd`).", spent, cfg.DailyBudgetUSD),
			},
		})
		return
	}

	// Rebuilt from the freshly loaded config on every request rather than
	// reusing gs.router (set once at construction): provider config can
	// change at runtime via POST /api/config, and this is cheap enough
	// (no network calls, just object construction) not to need caching
	// invalidation logic — see the G-A1 plan's "rebuild-on-every-config-
	// load" note. Circuit breaker state, unlike the router itself, is NOT
	// rebuilt per request — see loadbalancer.go's globalBreakers.
	router := NewProviderRouter(cfg)

	// Buffer the body once, centrally, rather than letting each stage
	// (extractModel, adapter.Rewrite) read-and-restore it independently —
	// a failover retry against a second provider needs to replay this same
	// buffer, and the original r.Body (a live connection reader) can only
	// be consumed once.
	var bodyBytes []byte
	if r.Body != nil {
		bodyBytes, _ = readAndReplaceBody(r)
	}
	exposedModel := extractModelFromBytes(bodyBytes)

	proxy, adapter, providerID, targetModel, err := router.Route(exposedModel, cfg)
	if err != nil {
		trace.outcome = "invalid_request"
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]string{
				"type":    "invalid_request_error",
				"message": err.Error(),
			},
		})
		return
	}
	trace.providerID = providerID
	// The model actually being invoked: the resolved rewrite target, or —
	// in the zero-config/no-rewrite case (targetModel == "") — whatever
	// model name the caller's own request body already named.
	effectiveModel := targetModel
	if effectiveModel == "" {
		effectiveModel = exposedModel
	}
	trace.model = effectiveModel

	if !globalRateLimiter.Allow("provider:"+providerID, cfg.RateLimitPerProviderRPM[providerID]) {
		trace.outcome = "rate_limited"
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]string{
				"type":    "rate_limit_error",
				"message": fmt.Sprintf("Rate limit exceeded for provider %q (see `spotusage limits list`).", providerID),
			},
		})
		return
	}
	if !globalRateLimiter.Allow("model:"+effectiveModel, cfg.RateLimitPerModelRPM[effectiveModel]) {
		trace.outcome = "rate_limited"
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]string{
				"type":    "rate_limit_error",
				"message": fmt.Sprintf("Rate limit exceeded for model %q (see `spotusage limits list`).", effectiveModel),
			},
		})
		return
	}

	// Cache lookup happens before touching the upstream provider at all —
	// that's the entire point (saving the network call, not just the
	// latency of waiting for it). Only non-streaming requests are ever
	// cached/served from cache (see isStreamingRequest).
	if !isStreamingRequest(bodyBytes) {
		if entry, hit := globalCache.Lookup(cfg, providerID, effectiveModel, bodyBytes); hit {
			trace.cacheHit = true
			trace.outcome = "cache_hit"
			for k, vs := range entry.Headers {
				for _, v := range vs {
					w.Header().Add(k, v)
				}
			}
			w.Header().Set("X-SpotUsage-Cache", "hit")
			w.WriteHeader(entry.Status)
			w.Write(entry.Body)
			return
		}
	}

	fallbackProviderID := ""
	if route, ok := cfg.ModelRoutes[exposedModel]; ok {
		fallbackProviderID = route.FallbackProvider
	}
	fallbackProxy, fallbackAdapter, hasFallback := (*httputil.ReverseProxy)(nil), ProviderAdapter(nil), false
	if fallbackProviderID != "" {
		if fp, fa, ok := router.proxyFor(fallbackProviderID); ok {
			fallbackProxy, fallbackAdapter, hasFallback = fp, fa, true
		}
	}

	resetBody := func() {
		r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		r.ContentLength = int64(len(bodyBytes))
	}

	resetBody()
	if err := adapter.Rewrite(r, targetModel); err != nil {
		trace.outcome = "invalid_request"
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]string{
				"type":    "invalid_request_error",
				"message": err.Error(),
			},
		})
		return
	}

	if hasFallback {
		// Custom ErrorHandler (fires only when RoundTrip itself returned an
		// error — see resilientRoundTripper — never for a normal HTTP
		// response, even a 4xx/5xx one that was successfully received) lets
		// us retry against the fallback provider instead of writing a 502
		// straight away. Safe to set per-request: proxy is a fresh object
		// from this request's router, not shared/cached.
		proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("provider failed, failing over to %q: %v", fallbackProviderID, err)
			trace.providerID = fallbackProviderID // the response actually served is the fallback's
			resetBody()
			if rerr := fallbackAdapter.Rewrite(r, targetModel); rerr != nil {
				log.Printf("fallback provider %q: rewrite failed: %v", fallbackProviderID, rerr)
				http.Error(w, "Gateway error", http.StatusBadGateway)
				return
			}
			// Re-stash with the fallback's own provider ID — otherwise a
			// successful fallback response would get cached/cost-attributed
			// to the primary provider that actually failed.
			r = withCacheContext(r, fallbackProviderID, targetModel, bodyBytes)
			fallbackProxy.ServeHTTP(w, r)
		}
	}

	r = withCacheContext(r, providerID, effectiveModel, bodyBytes)
	trace.outcome = "proxied"

	log.Printf("Proxying request: %s %s", r.Method, r.RequestURI)
	proxy.ServeHTTP(w, r)
}

// checkGatewayAuth enforces Config.GatewayAuthRequired (see auth.go and
// types.go's doc comment on that field for why this is opt-in, not
// default-on). When disabled — the default — this always passes; loopback
// binding alone is the trust boundary, same as before this feature existed.
func (gs *GatewayServer) checkGatewayAuth(r *http.Request) error {
	cfg, err := gs.gateway.config.LoadConfig()
	if err != nil {
		// Fail open on a config-read error, not closed: a broken config
		// store shouldn't turn into "the gateway that manages your quota
		// silently stops working." Same fail-open philosophy the
		// UserPromptSubmit hook uses for a down backend (see
		// cli/cmd/hook.go's hookCheckCmd doc comment).
		return nil
	}
	if !cfg.GatewayAuthRequired {
		return nil
	}

	token := r.Header.Get(gatewayTokenHeader)
	if token == "" {
		return fmt.Errorf("missing %s header — mint one with 'spotusage auth token'", gatewayTokenHeader)
	}

	secret, err := loadOrCreateJWTSecret()
	if err != nil {
		return fmt.Errorf("could not load signing key: %w", err)
	}
	claims, err := verifyGatewayToken(secret, token)
	if err != nil {
		return fmt.Errorf("invalid %s: %w", gatewayTokenHeader, err)
	}

	// Signature+expiry alone don't know about revocation — that's tracked
	// server-side (db.GatewayToken), not embedded in the JWT, so a
	// revoked-but-not-yet-expired token is still rejected here.
	record, err := db.GetGatewayToken(claims.Jti)
	if err != nil {
		return fmt.Errorf("could not verify token record: %w", err)
	}
	if record == nil {
		return errors.New("token not recognized (server may have restarted with a new signing key, or the token predates this server)")
	}
	if record.Revoked {
		return errors.New("token has been revoked")
	}

	// Metering — best-effort: a DB hiccup here shouldn't turn into a
	// dropped LLM request. Logged, not propagated as an auth failure.
	// .UTC() for consistency with every other stored timestamp in this
	// table — see cron_watcher.go's fix for why that consistency matters.
	if err := db.RecordGatewayTokenUse(claims.Jti, time.Now().UTC()); err != nil {
		log.Printf("gateway auth: failed to record token use for %s: %v", claims.Jti, err)
	}

	return nil
}

// handleHealth returns health status. CORS-open (unlike the proxy routes)
// because the web dashboard (backend/webui, served from the API server's
// own port) polls this cross-origin to show "gateway reachable" on the
// Connect page — confirmed live that without this header, a real browser
// blocks the fetch even though curl/Electron's fetch don't enforce the
// same-origin check the same way. The response carries no sensitive data
// (two booleans), and this port is loopback-only (see Start()'s doc
// comment), so an open CORS policy here has no meaningful blast radius.
func (gs *GatewayServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":     "healthy",
		"is_blocked": gs.gateway.IsBlocked(),
		"is_running": gs.gateway.state.IsRunning,
	})
}
