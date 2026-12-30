package main

import (
	"net/http"
	"testing"
	"time"
)

func TestCacheLayerExactMatchHitAndMiss(t *testing.T) {
	cfg := defaultConfig()
	cfg.CacheEnabled = true
	cfg.CacheTTLSeconds = 60
	cache := NewCacheLayer()

	body := []byte(`{"messages":[{"role":"user","content":"hello"}]}`)
	if _, hit := cache.Lookup(cfg, "anthropic", "claude-opus-4", body); hit {
		t.Fatal("expected a miss before anything is stored")
	}

	cache.Store(cfg, "anthropic", "claude-opus-4", body, 200, http.Header{"Content-Type": {"application/json"}}, []byte(`{"id":"resp-1"}`))

	entry, hit := cache.Lookup(cfg, "anthropic", "claude-opus-4", body)
	if !hit {
		t.Fatal("expected a hit for the exact same request")
	}
	if string(entry.Body) != `{"id":"resp-1"}` {
		t.Errorf("unexpected cached body: %s", entry.Body)
	}

	differentBody := []byte(`{"messages":[{"role":"user","content":"goodbye"}]}`)
	if _, hit := cache.Lookup(cfg, "anthropic", "claude-opus-4", differentBody); hit {
		t.Error("expected a miss for a different request body")
	}
}

func TestCacheLayerDisabledNeverStoresOrHits(t *testing.T) {
	cfg := defaultConfig()
	cfg.CacheEnabled = false
	cache := NewCacheLayer()

	body := []byte(`{"messages":[{"role":"user","content":"hello"}]}`)
	cache.Store(cfg, "anthropic", "claude-opus-4", body, 200, http.Header{}, []byte(`{}`))

	if _, hit := cache.Lookup(cfg, "anthropic", "claude-opus-4", body); hit {
		t.Error("expected no hit when caching is disabled")
	}
}

func TestCacheLayerTTLExpiry(t *testing.T) {
	cfg := defaultConfig()
	cfg.CacheEnabled = true
	cfg.CacheTTLSeconds = 1 // 1s, but we bypass the wait by checking against a synthetic old StoredAt via re-store timing
	cache := NewCacheLayer()

	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	cache.Store(cfg, "anthropic", "claude-opus-4", body, 200, http.Header{}, []byte(`{}`))

	if _, hit := cache.Lookup(cfg, "anthropic", "claude-opus-4", body); !hit {
		t.Fatal("expected a hit immediately after storing")
	}

	time.Sleep(1200 * time.Millisecond)
	if _, hit := cache.Lookup(cfg, "anthropic", "claude-opus-4", body); hit {
		t.Error("expected the entry to have expired after TTL elapsed")
	}
}

func TestCacheLayerDifferentProviderOrModelMisses(t *testing.T) {
	cfg := defaultConfig()
	cfg.CacheEnabled = true
	cfg.CacheTTLSeconds = 60
	cache := NewCacheLayer()

	body := []byte(`{"messages":[{"role":"user","content":"hello"}]}`)
	cache.Store(cfg, "anthropic", "claude-opus-4", body, 200, http.Header{}, []byte(`{}`))

	if _, hit := cache.Lookup(cfg, "openai-test", "claude-opus-4", body); hit {
		t.Error("expected a miss for the same body against a different provider")
	}
	if _, hit := cache.Lookup(cfg, "anthropic", "claude-sonnet", body); hit {
		t.Error("expected a miss for the same body against a different target model")
	}
}

func TestCacheLayerSemanticMatchAboveThreshold(t *testing.T) {
	cfg := defaultConfig()
	cfg.CacheEnabled = true
	cfg.CacheSemanticEnabled = true
	cfg.CacheSemanticThreshold = 0.9
	cfg.CacheTTLSeconds = 60
	cache := NewCacheLayer()

	original := []byte(`{"messages":[{"role":"user","content":"what is the capital of france"}]}`)
	cache.Store(cfg, "anthropic", "claude-opus-4", original, 200, http.Header{}, []byte(`{"answer":"Paris"}`))

	// Same words, different JSON structure (not an exact byte match) —
	// should still hit via the semantic path.
	nearDuplicate := []byte(`{"messages":[{"role":"user","content":"what is the capital of france"}],"max_tokens":100}`)
	entry, hit := cache.Lookup(cfg, "anthropic", "claude-opus-4", nearDuplicate)
	if !hit {
		t.Fatal("expected a semantic cache hit for near-identical wording")
	}
	if string(entry.Body) != `{"answer":"Paris"}` {
		t.Errorf("unexpected cached body: %s", entry.Body)
	}
}

func TestCacheLayerSemanticMissForUnrelatedText(t *testing.T) {
	cfg := defaultConfig()
	cfg.CacheEnabled = true
	cfg.CacheSemanticEnabled = true
	cfg.CacheSemanticThreshold = 0.9
	cfg.CacheTTLSeconds = 60
	cache := NewCacheLayer()

	original := []byte(`{"messages":[{"role":"user","content":"what is the capital of france"}]}`)
	cache.Store(cfg, "anthropic", "claude-opus-4", original, 200, http.Header{}, []byte(`{"answer":"Paris"}`))

	unrelated := []byte(`{"messages":[{"role":"user","content":"write a python function to sort a list"}]}`)
	if _, hit := cache.Lookup(cfg, "anthropic", "claude-opus-4", unrelated); hit {
		t.Error("expected no semantic hit for an unrelated prompt")
	}
}

func TestCacheLayerSemanticDisabledDoesNotFuzzyMatch(t *testing.T) {
	cfg := defaultConfig()
	cfg.CacheEnabled = true
	cfg.CacheSemanticEnabled = false
	cfg.CacheTTLSeconds = 60
	cache := NewCacheLayer()

	original := []byte(`{"messages":[{"role":"user","content":"what is the capital of france"}]}`)
	cache.Store(cfg, "anthropic", "claude-opus-4", original, 200, http.Header{}, []byte(`{"answer":"Paris"}`))

	nearDuplicate := []byte(`{"messages":[{"role":"user","content":"what is the capital of france"}],"max_tokens":100}`)
	if _, hit := cache.Lookup(cfg, "anthropic", "claude-opus-4", nearDuplicate); hit {
		t.Error("expected no fuzzy match when semantic caching is disabled, even though it's near-identical")
	}
}

func TestIsStreamingRequestDetectsStreamFlag(t *testing.T) {
	if !isStreamingRequest([]byte(`{"model":"x","stream":true}`)) {
		t.Error("expected stream:true to be detected")
	}
	if isStreamingRequest([]byte(`{"model":"x","stream":false}`)) {
		t.Error("expected stream:false to not be detected as streaming")
	}
	if isStreamingRequest([]byte(`{"model":"x"}`)) {
		t.Error("expected absent stream field to default to non-streaming")
	}
}

func TestHashingVectorCosineSimilaritySelf(t *testing.T) {
	vec := hashingVector("what is the capital of france")
	sim := cosineSimilarity(vec, vec)
	if sim < 0.999 {
		t.Errorf("expected a vector's similarity to itself to be ~1.0, got %v", sim)
	}
}
