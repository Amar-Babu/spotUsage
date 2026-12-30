package main

import "testing"

func TestExtractUsageTokensAnthropicShape(t *testing.T) {
	body := []byte(`{"id":"msg_1","usage":{"input_tokens":120,"output_tokens":45}}`)
	in, out, ok := extractUsageTokens(body)
	if !ok {
		t.Fatal("expected a recognized usage shape")
	}
	if in != 120 || out != 45 {
		t.Errorf("expected (120, 45), got (%d, %d)", in, out)
	}
}

func TestExtractUsageTokensOpenAIShape(t *testing.T) {
	body := []byte(`{"id":"chatcmpl-1","usage":{"prompt_tokens":200,"completion_tokens":80,"total_tokens":280}}`)
	in, out, ok := extractUsageTokens(body)
	if !ok {
		t.Fatal("expected a recognized usage shape")
	}
	if in != 200 || out != 80 {
		t.Errorf("expected (200, 80), got (%d, %d)", in, out)
	}
}

func TestExtractUsageTokensGoogleShape(t *testing.T) {
	body := []byte(`{"candidates":[],"usageMetadata":{"promptTokenCount":300,"candidatesTokenCount":150,"totalTokenCount":450}}`)
	in, out, ok := extractUsageTokens(body)
	if !ok {
		t.Fatal("expected a recognized usage shape")
	}
	if in != 300 || out != 150 {
		t.Errorf("expected (300, 150), got (%d, %d)", in, out)
	}
}

func TestExtractUsageTokensUnrecognizedShape(t *testing.T) {
	body := []byte(`{"id":"resp","content":"hello, no usage field here"}`)
	_, _, ok := extractUsageTokens(body)
	if ok {
		t.Error("expected no match for a response with no recognized usage field")
	}
}

func TestExtractUsageTokensMalformedJSON(t *testing.T) {
	_, _, ok := extractUsageTokens([]byte("not json"))
	if ok {
		t.Error("expected no match for malformed JSON")
	}
}

func TestComputeCostUSD(t *testing.T) {
	pricing := &ProviderPricing{InputPerMillionUSD: 3.0, OutputPerMillionUSD: 15.0}
	cost := computeCostUSD(pricing, 1_000_000, 500_000)
	want := 3.0 + 7.5
	if cost != want {
		t.Errorf("expected cost %v, got %v", want, cost)
	}
}

func TestComputeCostUSDNilPricingIsZero(t *testing.T) {
	cost := computeCostUSD(nil, 1_000_000, 1_000_000)
	if cost != 0 {
		t.Errorf("expected 0 cost with unconfigured pricing, got %v", cost)
	}
}
