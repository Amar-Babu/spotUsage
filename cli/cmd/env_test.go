package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// TestGatewayBaseURLUsesConfiguredPort checks that the gateway URL's host
// comes from --api-url (the REST API base) but its port comes from the
// backend's configured GatewayPort — these are independent values, and
// it'd be a real bug to conflate them (e.g. reusing the API port for the
// gateway, or hardcoding 8080).
func TestGatewayBaseURLUsesConfiguredPort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"gateway_port": 9999})
	}))
	defer srv.Close()

	setAPIURLFlag(t, srv.URL, true)
	t.Cleanup(func() { setAPIURLFlag(t, defaultAPIURL, false) })

	got, err := gatewayBaseURL()
	if err != nil {
		t.Fatalf("gatewayBaseURL failed: %v", err)
	}

	gotURL, err := url.Parse(got)
	if err != nil {
		t.Fatalf("gatewayBaseURL() returned an unparseable URL %q: %v", got, err)
	}

	wantURL, _ := url.Parse(srv.URL)
	if gotURL.Hostname() != wantURL.Hostname() {
		t.Errorf("host = %q, want %q (from --api-url)", gotURL.Hostname(), wantURL.Hostname())
	}
	if gotURL.Port() != "9999" {
		t.Errorf("port = %q, want %q (from the backend's configured gateway_port)", gotURL.Port(), "9999")
	}
}
