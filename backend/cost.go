package main

import (
	"encoding/json"
	"log"

	"github.com/amarbabu/spotUsage/backend/db"
)

// extractUsageTokens reads (input, output) token counts out of a provider
// response body. Each provider shapes its usage field differently — this
// tries all three known shapes rather than dispatching strictly by
// providerType, so a provider configured with a slightly different response
// shape (e.g. an Anthropic-compatible proxy) still has a chance to match.
// ok is false when no recognized usage shape was found (nothing recorded,
// not a zero-usage request).
func extractUsageTokens(respBody []byte) (inputTokens, outputTokens int64, ok bool) {
	var payload map[string]interface{}
	if json.Unmarshal(respBody, &payload) != nil {
		return 0, 0, false
	}

	// Anthropic / OpenAI shape: {"usage": {"input_tokens"/"prompt_tokens":
	// N, "output_tokens"/"completion_tokens": N}}
	if usage, ok := payload["usage"].(map[string]interface{}); ok {
		in := firstNumber(usage, "input_tokens", "prompt_tokens")
		out := firstNumber(usage, "output_tokens", "completion_tokens")
		if in > 0 || out > 0 {
			return in, out, true
		}
	}

	// Google Generative AI shape: {"usageMetadata": {"promptTokenCount": N,
	// "candidatesTokenCount": N}}
	if usage, ok := payload["usageMetadata"].(map[string]interface{}); ok {
		in := firstNumber(usage, "promptTokenCount")
		out := firstNumber(usage, "candidatesTokenCount")
		if in > 0 || out > 0 {
			return in, out, true
		}
	}

	return 0, 0, false
}

func firstNumber(m map[string]interface{}, keys ...string) int64 {
	for _, k := range keys {
		if v, ok := m[k].(float64); ok {
			return int64(v)
		}
	}
	return 0
}

// computeCostUSD applies a provider's configured Pricing (nil = unconfigured,
// cost reported as 0 — see ProviderConfig.Pricing's doc comment) to a
// token count.
func computeCostUSD(pricing *ProviderPricing, inputTokens, outputTokens int64) float64 {
	if pricing == nil {
		return 0
	}
	return float64(inputTokens)/1_000_000*pricing.InputPerMillionUSD +
		float64(outputTokens)/1_000_000*pricing.OutputPerMillionUSD
}

// recordProviderUsageFromResponse extracts token usage from a successful
// response body and logs it (best-effort — a DB hiccup here must never
// affect the actual proxied response, same fail-open philosophy as
// gateway auth metering in gateway.go's checkGatewayAuth). useCase is the
// caller-supplied X-SpotUsage-Use-Case header value (G-B4), empty if not sent.
func recordProviderUsageFromResponse(cfg *Config, providerID, model, useCase string, respBody []byte) {
	inputTokens, outputTokens, ok := extractUsageTokens(respBody)
	if !ok {
		return
	}
	var pricing *ProviderPricing
	if pc, ok := cfg.Providers[providerID]; ok {
		pricing = pc.Pricing
	}
	cost := computeCostUSD(pricing, inputTokens, outputTokens)
	if err := db.RecordProviderUsage(providerID, model, inputTokens, outputTokens, cost, useCase); err != nil {
		log.Printf("failed to record provider usage for %q: %v", providerID, err)
	}
}
