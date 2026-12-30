package main

import (
	"net/http/httptest"
	"testing"
)

func TestProviderRouterZeroConfigDefaultsToAnthropic(t *testing.T) {
	cfg := defaultConfig()
	router := NewProviderRouter(cfg)

	proxy, adapter, _, model, err := router.Route("claude-opus-4", cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if proxy == nil || adapter == nil {
		t.Fatal("expected a resolved proxy and adapter")
	}
	if model != "" {
		t.Errorf("expected no model rewrite in zero-config passthrough, got %q", model)
	}
	if _, ok := adapter.(*anthropicAdapter); !ok {
		t.Errorf("expected anthropicAdapter, got %T", adapter)
	}
}

func TestProviderRouterLegacyModelMappingsFallback(t *testing.T) {
	cfg := defaultConfig()
	cfg.ModelMappings = map[string]string{"gpt-4": "claude-opus-4"}
	router := NewProviderRouter(cfg)

	_, adapter, _, model, err := router.Route("gpt-4", cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if model != "claude-opus-4" {
		t.Errorf("expected legacy mapping to resolve to claude-opus-4, got %q", model)
	}
	if _, ok := adapter.(*anthropicAdapter); !ok {
		t.Errorf("expected legacy ModelMappings to implicitly route to anthropic, got %T", adapter)
	}
}

func TestProviderRouterLegacyModelMappingsRejectsUnmapped(t *testing.T) {
	cfg := defaultConfig()
	cfg.ModelMappings = map[string]string{"gpt-4": "claude-opus-4"}
	router := NewProviderRouter(cfg)

	_, _, _, _, err := router.Route("unknown-model", cfg)
	if err == nil {
		t.Fatal("expected an error for a model with no configured mapping")
	}
}

func TestProviderRouterExplicitModelRoute(t *testing.T) {
	cfg := defaultConfig()
	cfg.Providers = map[string]ProviderConfig{
		"openai-test": {Type: ProviderTypeOpenAI, APIKeyEnv: "SPOTUSAGE_TEST_OPENAI_KEY"},
	}
	cfg.ModelRoutes = map[string]ModelRoute{
		"gpt-4o": {Provider: "openai-test", Model: "gpt-4o-2024-08-06"},
	}
	router := NewProviderRouter(cfg)

	_, adapter, _, model, err := router.Route("gpt-4o", cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if model != "gpt-4o-2024-08-06" {
		t.Errorf("expected resolved model gpt-4o-2024-08-06, got %q", model)
	}
	if _, ok := adapter.(*openaiAdapter); !ok {
		t.Errorf("expected openaiAdapter, got %T", adapter)
	}
}

func TestProviderRouterExplicitRouteUnknownProviderErrors(t *testing.T) {
	cfg := defaultConfig()
	cfg.ModelRoutes = map[string]ModelRoute{
		"gpt-4o": {Provider: "not-configured", Model: "gpt-4o"},
	}
	router := NewProviderRouter(cfg)

	_, _, _, _, err := router.Route("gpt-4o", cfg)
	if err == nil {
		t.Fatal("expected an error when a model route names an unconfigured provider")
	}
}

func TestOpenAIAdapterInjectsBearerAuth(t *testing.T) {
	t.Setenv("SPOTUSAGE_TEST_OPENAI_KEY", "sk-test-123")
	adapter := &openaiAdapter{cfg: ProviderConfig{Type: ProviderTypeOpenAI, APIKeyEnv: "SPOTUSAGE_TEST_OPENAI_KEY"}}

	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	req.Header.Set("Authorization", "Bearer caller-token")
	if err := adapter.Rewrite(req, ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer sk-test-123" {
		t.Errorf("expected injected OpenAI key, got %q", got)
	}
}

func TestOpenAIAdapterErrorsWithoutAPIKey(t *testing.T) {
	t.Setenv("SPOTUSAGE_TEST_OPENAI_KEY_UNSET", "")
	adapter := &openaiAdapter{cfg: ProviderConfig{Type: ProviderTypeOpenAI, APIKeyEnv: "SPOTUSAGE_TEST_OPENAI_KEY_UNSET"}}

	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	if err := adapter.Rewrite(req, ""); err == nil {
		t.Fatal("expected an error when the configured API key env var is unset")
	}
}

func TestGoogleAdapterInjectsAPIKeyHeader(t *testing.T) {
	t.Setenv("SPOTUSAGE_TEST_GOOGLE_KEY", "goog-test-456")
	adapter := &googleAdapter{cfg: ProviderConfig{Type: ProviderTypeGoogle, APIKeyEnv: "SPOTUSAGE_TEST_GOOGLE_KEY"}}

	req := httptest.NewRequest("POST", "/v1beta/models/gemini-pro:generateContent", nil)
	req.Header.Set("Authorization", "Bearer caller-token")
	if err := adapter.Rewrite(req, ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := req.Header.Get("x-goog-api-key"); got != "goog-test-456" {
		t.Errorf("expected injected Google key, got %q", got)
	}
	if got := req.Header.Get("Authorization"); got != "" {
		t.Errorf("expected Authorization header cleared, got %q", got)
	}
}

func TestProviderRouterProxyForFallbackLookup(t *testing.T) {
	cfg := defaultConfig()
	cfg.Providers = map[string]ProviderConfig{
		"openai-primary":  {Type: ProviderTypeOpenAI, APIKeyEnv: "SPOTUSAGE_TEST_OPENAI_KEY"},
		"google-fallback": {Type: ProviderTypeGoogle, APIKeyEnv: "SPOTUSAGE_TEST_GOOGLE_KEY"},
	}
	router := NewProviderRouter(cfg)

	proxy, adapter, ok := router.proxyFor("google-fallback")
	if !ok {
		t.Fatal("expected google-fallback to be found")
	}
	if proxy == nil || adapter == nil {
		t.Fatal("expected non-nil proxy and adapter")
	}
	if _, isGoogle := adapter.(*googleAdapter); !isGoogle {
		t.Errorf("expected googleAdapter, got %T", adapter)
	}

	if _, _, ok := router.proxyFor("not-configured"); ok {
		t.Error("expected lookup of an unconfigured provider ID to fail")
	}
}

func TestAnthropicAdapterPreservesCallerAuthByDefault(t *testing.T) {
	adapter := &anthropicAdapter{cfg: ProviderConfig{Type: ProviderTypeAnthropic}}

	req := httptest.NewRequest("POST", "/v1/messages", nil)
	req.Header.Set("Authorization", "Bearer caller-own-token")
	if err := adapter.Rewrite(req, ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer caller-own-token" {
		t.Errorf("expected caller's Authorization header untouched, got %q", got)
	}
}
