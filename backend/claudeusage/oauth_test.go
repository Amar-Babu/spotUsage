package claudeusage

import (
	"encoding/json"
	"testing"
)

func TestParseTokenExtractsNestedField(t *testing.T) {
	data := []byte(`{"claudeAiOauth":{"accessToken":"sk-ant-test-token-value","refreshToken":"r"}}`)
	token, err := parseToken(data)
	if err != nil {
		t.Fatalf("parseToken failed: %v", err)
	}
	if token != "sk-ant-test-token-value" {
		t.Errorf("token = %q, want %q", token, "sk-ant-test-token-value")
	}
}

func TestParseTokenMissingFieldErrors(t *testing.T) {
	data := []byte(`{"claudeAiOauth":{"refreshToken":"r"}}`)
	if _, err := parseToken(data); err == nil {
		t.Error("expected an error when accessToken is missing, got nil")
	}
}

func TestParseTokenInvalidJSONErrors(t *testing.T) {
	if _, err := parseToken([]byte("not json")); err == nil {
		t.Error("expected an error for invalid JSON, got nil")
	}
}

func TestUsageResponseUnmarshalsRealShape(t *testing.T) {
	// Real (redacted) response body captured from the live endpoint —
	// regression coverage for the actual field names or a silent breaking
	// change would surface as a nil/zero Usage instead of an error, easy
	// to miss without this.
	body := []byte(`{"five_hour":{"utilization":4.0,"resets_at":"2026-07-08T06:30:00.277524+00:00"},` +
		`"seven_day":{"utilization":42.0,"resets_at":"2026-07-10T04:00:00.277547+00:00"}}`)

	var usage Usage
	if err := json.Unmarshal(body, &usage); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if usage.Session.UtilizationPercent != 4.0 {
		t.Errorf("Session.UtilizationPercent = %v, want 4.0", usage.Session.UtilizationPercent)
	}
	if usage.Weekly.UtilizationPercent != 42.0 {
		t.Errorf("Weekly.UtilizationPercent = %v, want 42.0", usage.Weekly.UtilizationPercent)
	}
	if usage.Session.ResetsAt.IsZero() || usage.Weekly.ResetsAt.IsZero() {
		t.Error("expected both ResetsAt timestamps to parse, got a zero time")
	}
}
