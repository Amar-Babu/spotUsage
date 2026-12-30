package apiclient

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetDecodesJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/status" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{"is_running": true, "session_usage_percent": 42.5})
	}))
	defer srv.Close()

	var out GatewayStatus
	if err := New(srv.URL).Get("/api/status", &out); err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if !out.IsRunning || out.SessionUsagePercent != 42.5 {
		t.Errorf("unexpected decoded value: %+v", out)
	}
}

func TestPostSendsJSONBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("expected Content-Type application/json, got %q", ct)
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["session_threshold_percentage"] != float64(80) {
			t.Errorf("unexpected body: %+v", body)
		}
		json.NewEncoder(w).Encode(map[string]string{"status": "updated"})
	}))
	defer srv.Close()

	var out map[string]string
	err := New(srv.URL).Post("/api/config", ConfigUpdateRequest{SessionThresholdPercentage: 80}, &out)
	if err != nil {
		t.Fatalf("Post failed: %v", err)
	}
	if out["status"] != "updated" {
		t.Errorf("unexpected response: %+v", out)
	}
}

// TestPostSendsEmptyModelMappingsExplicitly guards against a regression:
// ConfigUpdateRequest.ModelMappings deliberately has no `omitempty` (see
// its doc comment) because `spotusage models remove` on the last mapping
// legitimately needs to send an empty (non-nil) map, distinct from "don't
// touch model mappings at all." With `omitempty`, Go's encoding/json drops
// a zero-length map the same as nil, silently losing that removal.
func TestPostSendsEmptyModelMappingsExplicitly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		val, present := body["model_mappings"]
		if !present {
			t.Error("expected model_mappings key present in JSON body, but it was omitted")
		}
		if m, ok := val.(map[string]any); !ok || len(m) != 0 {
			t.Errorf("expected model_mappings to be an explicit empty object, got: %#v", val)
		}
		json.NewEncoder(w).Encode(map[string]string{"status": "updated"})
	}))
	defer srv.Close()

	req := ConfigUpdateRequest{ModelMappings: map[string]string{}} // simulates removing the last mapping
	var out map[string]string
	if err := New(srv.URL).Post("/api/config", req, &out); err != nil {
		t.Fatalf("Post failed: %v", err)
	}
}

func TestNonSuccessStatusReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	var out struct{}
	err := New(srv.URL).Get("/api/status", &out)
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("expected error mentioning 500, got: %v", err)
	}
}

func TestConnectionErrorIsWrapped(t *testing.T) {
	var out struct{}
	err := New("http://127.0.0.1:1").Get("/api/status", &out)
	if err == nil || !strings.Contains(err.Error(), "SpotUsage backend") {
		t.Fatalf("expected friendly hint in error, got: %v", err)
	}
}
