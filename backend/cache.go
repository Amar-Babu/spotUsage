package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
)

// cacheContextKey carries the info ModifyResponse needs to store a
// response (provider ID, resolved target model, and the exact request body
// bytes that were sent) — stashed on the request context in gateway.go
// before proxy.ServeHTTP, retrieved via resp.Request.Context() since
// httputil.ReverseProxy clones the request with the same context.
type cacheContextKey struct{}

type cacheContext struct {
	providerID string
	model      string
	body       []byte
	useCase    string
}

// useCaseHeader is the caller-supplied tag (G-B4) used to break cost down
// by feature/call-site rather than just provider+model — e.g.
// "X-SpotUsage-Use-Case: search-ranking". Optional; empty if not sent.
const useCaseHeader = "X-SpotUsage-Use-Case"

func withCacheContext(r *http.Request, providerID, model string, body []byte) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), cacheContextKey{}, &cacheContext{
		providerID: providerID,
		model:      model,
		body:       body,
		useCase:    r.Header.Get(useCaseHeader),
	}))
}

// cacheModifyResponse is installed as every provider proxy's
// ModifyResponse. It stores 2xx, non-streaming responses for future cache
// hits, then restores the response body (reading it drains the original
// reader) so the real client still receives it unchanged.
func cacheModifyResponse(cfg *Config, resp *http.Response) error {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	cc, _ := resp.Request.Context().Value(cacheContextKey{}).(*cacheContext)
	if cc == nil || isStreamingRequest(cc.body) {
		return nil
	}

	respBody, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		resp.Body = io.NopCloser(strings.NewReader(""))
		return nil
	}
	resp.Body = io.NopCloser(bytes.NewReader(respBody))

	// Cost/usage recording (G-A4) and response caching (G-A3) share this
	// hook since both need the same "read the 2xx, non-streaming response
	// body once" work — recording happens regardless of CacheEnabled,
	// caching only when it's on.
	recordProviderUsageFromResponse(cfg, cc.providerID, cc.model, cc.useCase, respBody)

	if cfg.CacheEnabled {
		globalCache.Store(cfg, cc.providerID, cc.model, cc.body, resp.StatusCode, resp.Header, respBody)
	}
	return nil
}

// CacheEntry is one stored response: enough to replay it byte-for-byte to a
// later matching request without touching the upstream provider again.
type CacheEntry struct {
	Status   int
	Headers  http.Header
	Body     []byte
	StoredAt time.Time
	// text/vector are only populated when semantic caching is enabled —
	// see extractCacheText/hashingVector below.
	text   string
	vector []float64
}

// CacheLayer holds cached provider responses. Exact-match lookups are O(1)
// via a hash of (provider, model, body); semantic lookups are O(n) over
// currently-live entries — acceptable for a single-user local gateway's
// cache size, not intended to scale past that.
type CacheLayer struct {
	mu      sync.Mutex
	exact   map[string]*CacheEntry
	entries []*CacheEntry // same objects as exact's values, kept for semantic scan order
}

func NewCacheLayer() *CacheLayer {
	return &CacheLayer{exact: make(map[string]*CacheEntry)}
}

var globalCache = NewCacheLayer()

func exactCacheKey(providerID, model string, body []byte) string {
	h := sha256.New()
	h.Write([]byte(providerID))
	h.Write([]byte{0})
	h.Write([]byte(model))
	h.Write([]byte{0})
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

func (c *CacheLayer) purgeExpiredLocked(ttl time.Duration) {
	now := time.Now()
	live := c.entries[:0]
	for _, e := range c.entries {
		if now.Sub(e.StoredAt) < ttl {
			live = append(live, e)
		} else {
			for k, v := range c.exact {
				if v == e {
					delete(c.exact, k)
				}
			}
		}
	}
	c.entries = live
}

// Lookup checks for a cached response for this exact request first, then —
// if semantic caching is enabled — for a previous request judged similar
// enough by cosine similarity over a lightweight local text vectorizer
// (see hashingVector). Returns (nil, false) on a miss.
func (c *CacheLayer) Lookup(cfg *Config, providerID, model string, body []byte) (*CacheEntry, bool) {
	if !cfg.CacheEnabled {
		return nil, false
	}
	ttl := time.Duration(cfg.CacheTTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.purgeExpiredLocked(ttl)

	if e, ok := c.exact[exactCacheKey(providerID, model, body)]; ok {
		return e, true
	}

	if !cfg.CacheSemanticEnabled {
		return nil, false
	}
	threshold := cfg.CacheSemanticThreshold
	if threshold <= 0 {
		threshold = 0.95
	}
	text := extractCacheText(body)
	if text == "" {
		return nil, false
	}
	vec := hashingVector(text)
	var best *CacheEntry
	bestSim := 0.0
	for _, e := range c.entries {
		if e.vector == nil {
			continue
		}
		sim := cosineSimilarity(vec, e.vector)
		if sim > bestSim {
			bestSim = sim
			best = e
		}
	}
	if best != nil && bestSim >= threshold {
		return best, true
	}
	return nil, false
}

// Store records a response for future exact/semantic lookups. Callers are
// responsible for only calling this for cacheable outcomes (2xx,
// non-streaming — see gateway.go's ModifyResponse hook).
func (c *CacheLayer) Store(cfg *Config, providerID, model string, body []byte, status int, headers http.Header, respBody []byte) {
	if !cfg.CacheEnabled {
		return
	}
	entry := &CacheEntry{
		Status:   status,
		Headers:  headers.Clone(),
		Body:     respBody,
		StoredAt: time.Now(),
	}
	if cfg.CacheSemanticEnabled {
		entry.text = extractCacheText(body)
		if entry.text != "" {
			entry.vector = hashingVector(entry.text)
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.exact[exactCacheKey(providerID, model, body)] = entry
	c.entries = append(c.entries, entry)
}

// extractCacheText walks a request body's JSON structure and concatenates
// every string value it finds (covers Anthropic's messages[].content,
// OpenAI's messages[].content, and similar shapes across providers)
// — deliberately shape-agnostic rather than parsing each provider's exact
// schema, since this only feeds a similarity heuristic, not the actual
// request.
func extractCacheText(body []byte) string {
	var v interface{}
	if json.Unmarshal(body, &v) != nil {
		return ""
	}
	var sb strings.Builder
	collectStrings(v, &sb)
	return strings.TrimSpace(sb.String())
}

func collectStrings(v interface{}, sb *strings.Builder) {
	switch t := v.(type) {
	case string:
		sb.WriteString(t)
		sb.WriteString(" ")
	case []interface{}:
		for _, item := range t {
			collectStrings(item, sb)
		}
	case map[string]interface{}:
		// "model" is excluded — it's routing metadata already covered by
		// the exact-match key, not part of the semantic content of the
		// request, and including it would let two different-model requests
		// with the same prompt spuriously boost similarity on the wrong
		// signal.
		for k, val := range t {
			if k == "model" {
				continue
			}
			collectStrings(val, sb)
		}
	}
}

const hashingVectorDim = 256

// hashingVector is a dependency-free stand-in for a real embedding model
// (the roadmap's eventual OpenAI/local-embedding integration) — a bag-of-
// words frequency vector, words hashed into a fixed number of buckets (the
// "hashing trick"), L2-normalized. It captures lexical overlap, not true
// semantic meaning (paraphrases with no shared words won't match), which is
// an honest limitation worth the tradeoff of adding zero external API
// dependency or network calls to a caching layer whose whole point is
// avoiding a network call.
func hashingVector(text string) []float64 {
	vec := make([]float64, hashingVectorDim)
	for _, word := range strings.Fields(strings.ToLower(text)) {
		h := fnv32(word) % hashingVectorDim
		vec[h]++
	}
	var norm float64
	for _, x := range vec {
		norm += x * x
	}
	norm = math.Sqrt(norm)
	if norm == 0 {
		return vec
	}
	for i := range vec {
		vec[i] /= norm
	}
	return vec
}

func fnv32(s string) uint32 {
	const offset32 = 2166136261
	const prime32 = 16777619
	h := uint32(offset32)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= prime32
	}
	return h
}

func cosineSimilarity(a, b []float64) float64 {
	if len(a) != len(b) {
		return 0
	}
	var dot float64
	for i := range a {
		dot += a[i] * b[i]
	}
	// Both vectors are already L2-normalized by hashingVector, so dot
	// product alone is the cosine similarity.
	return dot
}

// isStreamingRequest reports whether the request body opts into a
// streaming response ("stream": true) — such responses aren't meaningfully
// cacheable (there's no single "the response" to replay) and are never
// stored or served from cache.
func isStreamingRequest(body []byte) bool {
	var payload map[string]interface{}
	if json.Unmarshal(body, &payload) != nil {
		return false
	}
	stream, _ := payload["stream"].(bool)
	return stream
}
