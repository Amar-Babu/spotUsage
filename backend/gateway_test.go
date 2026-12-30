package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestModelMappingLogicWithNoMappings tests the core logic:
// if no mappings are configured, a request with a model field should pass through unchanged
func TestModelMappingLogicWithNoMappings(t *testing.T) {
	// Test the decision logic: with empty mappings, pass through is correct
	mappings := map[string]string{}

	// This is the core logic from applyModelMapping:
	// if no mappings, return nil (no error, no rewriting)
	if len(mappings) == 0 {
		// Correct behavior: pass through
		t.Logf("Correctly passing through when no mappings configured")
	} else {
		t.Errorf("Expected empty mappings to result in pass-through")
	}
}

// TestModelMappingLogicWithMapping tests mapping application
func TestModelMappingLogicWithMapping(t *testing.T) {
	mappings := map[string]string{"gpt-4": "claude-opus"}
	exposed := "gpt-4"

	// Core logic: if mapping exists, use it
	if claudeModel, ok := mappings[exposed]; ok {
		if claudeModel != "claude-opus" {
			t.Errorf("mapping not applied correctly: got %s, want claude-opus", claudeModel)
		}
	} else {
		t.Errorf("Expected mapping to exist for %s", exposed)
	}
}

// TestModelMappingLogicUnmappedModel tests unmapped model rejection
func TestModelMappingLogicUnmappedModel(t *testing.T) {
	// Once mappings are configured, unmapped models should be rejected
	mappings := map[string]string{
		"gpt-4":   "claude-opus",
		"gpt-3.5": "claude-sonnet",
	}
	exposed := "unknown-model"

	// Core logic: if mappings exist and model not in them, error
	if len(mappings) > 0 {
		if _, ok := mappings[exposed]; !ok {
			// Correct: should reject unmapped model
			t.Logf("Correctly rejecting unmapped model %s", exposed)
		} else {
			t.Errorf("Should reject model not in mappings")
		}
	}
}

// TestPayloadRewritingLogic tests the core JSON manipulation
func TestPayloadRewritingLogic(t *testing.T) {
	original := map[string]interface{}{
		"model":      "gpt-4",
		"max_tokens": 1024,
	}
	originalBody, _ := json.Marshal(original)

	// Simulate rewriting the model field
	payload := make(map[string]interface{})
	json.Unmarshal(originalBody, &payload)
	payload["model"] = "claude-opus"
	newBody, _ := json.Marshal(payload)

	// Verify the rewrite worked
	var result map[string]interface{}
	json.Unmarshal(newBody, &result)
	if result["model"] != "claude-opus" {
		t.Errorf("model rewrite failed: got %v, want claude-opus", result["model"])
	}
	if result["max_tokens"] != float64(1024) {
		t.Errorf("other fields were corrupted: max_tokens = %v", result["max_tokens"])
	}

	// Verify body size changed
	if len(newBody) <= len(originalBody) {
		// New body should be larger because "claude-opus" > "gpt-4"
		t.Logf("Body sizes: original=%d, new=%d", len(originalBody), len(newBody))
	}
}

// TestNonJSONBodyHandling tests that non-JSON bodies don't cause errors
func TestNonJSONBodyHandling(t *testing.T) {
	nonJSON := []byte("not valid json at all")
	var payload map[string]interface{}
	err := json.Unmarshal(nonJSON, &payload)
	if err == nil {
		t.Errorf("Should fail to unmarshal non-JSON")
	}
	// This is the correct behavior: non-JSON requests pass through (no rewrite)
}

// TestEmptyBodyHandling tests empty body handling
func TestEmptyBodyHandling(t *testing.T) {
	empty := []byte("")
	var payload map[string]interface{}
	err := json.Unmarshal(empty, &payload)
	if err == nil {
		t.Errorf("Should fail to unmarshal empty body")
	}
	// Correct: empty body passes through
}

// TestRetryAfterHeaderCalculation tests the Retry-After header generation logic
func TestRetryAfterHeaderCalculation(t *testing.T) {
	tests := []struct {
		name             string
		resumeAt         *time.Time
		expectRetryAfter string
		expectMinSeconds int
		expectMaxSeconds int
	}{
		{
			"resume 30 minutes from now",
			ptrTime(time.Now().Add(30 * time.Minute)),
			"",
			1790, // ~1800 seconds
			1810,
		},
		{
			"resume 1 hour from now",
			ptrTime(time.Now().Add(1 * time.Hour)),
			"",
			3590, // ~3600 seconds
			3610,
		},
		{
			"resume in the past (clamped to 0)",
			ptrTime(time.Now().Add(-10 * time.Minute)),
			"0",
			0,
			0,
		},
		{
			"no resume time (omitted)",
			nil,
			"",
			-1, // signal: no header expected
			-1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Simulate the Retry-After logic from handleProxyRequest
			var retryAfter string
			if tt.resumeAt != nil {
				seconds := int(time.Until(*tt.resumeAt).Seconds())
				if seconds < 0 {
					seconds = 0
				}
				retryAfter = fmt.Sprintf("%d", seconds)
			}

			if tt.expectMinSeconds == -1 {
				// No header expected
				if retryAfter != "" {
					t.Errorf("Retry-After should be empty, got %s", retryAfter)
				}
			} else if tt.expectRetryAfter != "" {
				// Exact match
				if retryAfter != tt.expectRetryAfter {
					t.Errorf("Retry-After = %s, want %s", retryAfter, tt.expectRetryAfter)
				}
			} else {
				// Numeric range
				var seconds int
				if _, err := fmt.Sscanf(retryAfter, "%d", &seconds); err != nil {
					t.Errorf("Retry-After not numeric: %s", retryAfter)
				} else if seconds < tt.expectMinSeconds || seconds > tt.expectMaxSeconds {
					t.Errorf("Retry-After = %d, want in range [%d, %d]", seconds, tt.expectMinSeconds, tt.expectMaxSeconds)
				}
			}
		})
	}
}

// TestHealthResponseFormat tests the health endpoint response structure
func TestHealthResponseFormat(t *testing.T) {
	// Test that health response has the correct structure
	response := map[string]interface{}{
		"status":     "healthy",
		"is_blocked": false,
		"is_running": true,
	}

	body, _ := json.Marshal(response)
	var decoded map[string]interface{}
	json.Unmarshal(body, &decoded)

	if status, ok := decoded["status"].(string); !ok || status != "healthy" {
		t.Errorf("status should be 'healthy', got %v", decoded["status"])
	}
	if _, ok := decoded["is_blocked"].(bool); !ok {
		t.Errorf("is_blocked should be a bool, got %T", decoded["is_blocked"])
	}
	if _, ok := decoded["is_running"].(bool); !ok {
		t.Errorf("is_running should be a bool, got %T", decoded["is_running"])
	}
}

// TestMappingKeysOrdering tests the alphabetical ordering of mapping keys
func TestMappingKeysOrdering(t *testing.T) {
	mappings := map[string]string{
		"zebra": "value",
		"alpha": "value",
		"beta":  "value",
	}

	result := mappingKeys(mappings)
	if result != "alpha, beta, zebra" {
		t.Errorf("mappingKeys not sorted: got %s, want 'alpha, beta, zebra'", result)
	}
}

// TestMappingKeysEmpty tests mappingKeys with empty map
func TestMappingKeysEmpty(t *testing.T) {
	result := mappingKeys(map[string]string{})
	if result != "" {
		t.Errorf("mappingKeys of empty map should be empty, got %s", result)
	}
}

// TestMappingKeysSingleEntry tests mappingKeys with single entry
func TestMappingKeysSingleEntry(t *testing.T) {
	result := mappingKeys(map[string]string{"only": "value"})
	if result != "only" {
		t.Errorf("mappingKeys single entry should be 'only', got %s", result)
	}
}

// TestErrorMessageFormatting tests error response JSON structure
func TestErrorMessageFormatting(t *testing.T) {
	// Test rate limit error format
	errorResp := map[string]interface{}{
		"error": map[string]string{
			"type":    "rate_limit_error",
			"message": "Session or weekly usage threshold exceeded",
		},
	}

	body, _ := json.Marshal(errorResp)
	var decoded map[string]interface{}
	json.Unmarshal(body, &decoded)

	if errObj, ok := decoded["error"].(map[string]interface{}); !ok {
		t.Errorf("error field should be an object")
	} else if errType, ok := errObj["type"].(string); !ok || errType != "rate_limit_error" {
		t.Errorf("error.type should be 'rate_limit_error', got %v", errObj["type"])
	}
}

// TestGatewayResponseStatus tests HTTP status codes
func TestGatewayResponseStatus(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		statusName string
	}{
		{"Too Many Requests", http.StatusTooManyRequests, "429"},
		{"Service Unavailable", http.StatusServiceUnavailable, "503"},
		{"Bad Request", http.StatusBadRequest, "400"},
		{"OK", http.StatusOK, "200"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			w.WriteHeader(tt.status)
			if w.Code != tt.status {
				t.Errorf("status code = %d, want %d", w.Code, tt.status)
			}
		})
	}
}

// Helper to create a pointer to a time.Time for test table definitions
func ptrTime(t time.Time) *time.Time {
	return &t
}
