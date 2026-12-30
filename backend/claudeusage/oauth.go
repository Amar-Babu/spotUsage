// Package claudeusage fetches the real, server-authoritative session/weekly
// usage percentages from Anthropic — the same numbers Claude Code's own
// /usage command shows — instead of approximating them from summed local
// transcript tokens (see backend/localusage, which remains as a fallback
// for when this isn't available).
//
// This calls an UNDOCUMENTED Anthropic endpoint
// (https://api.anthropic.com/api/oauth/usage), discovered and used by
// community tools (e.g. github.com/ohugonnot/claude-code-statusline).
// Undocumented means: no stability guarantee, no official support, and it
// could change or disappear without notice. Every caller of this package
// MUST treat failures as "fall back to the local estimate", never as fatal.
package claudeusage

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const usageEndpoint = "https://api.anthropic.com/api/oauth/usage"

// Window mirrors one of the "five_hour"/"seven_day" objects in the
// endpoint's response.
type Window struct {
	UtilizationPercent float64   `json:"utilization"`
	ResetsAt           time.Time `json:"resets_at"`
}

// Usage is the subset of the endpoint's response this package exposes.
// The real payload has several more fields (spend, extra_usage, per-model
// scoped limits) that nothing here needs yet.
type Usage struct {
	Session Window `json:"five_hour"`
	Weekly  Window `json:"seven_day"`
}

// Fetch retrieves live usage from Anthropic using the same OAuth credentials
// Claude Code itself uses, renewing the access token first if it has expired
// (see credentials.go). Returns an error (never panics, never exits) if
// credentials can't be found or the request fails for any reason — callers
// fall back to backend/localusage's estimate in that case.
func Fetch() (*Usage, error) {
	token, err := accessTokenFor("")
	if err != nil {
		return nil, fmt.Errorf("read Claude Code OAuth token: %w", err)
	}

	usage, status, err := fetchUsage(token)
	if status != http.StatusUnauthorized {
		return usage, err
	}

	// A 401 on a token that looked unexpired means the stored expiry lied —
	// the token was revoked early, or a clock is off, or Claude Code rotated
	// credentials out from under us. Renewing and retrying once converts
	// what used to be a self-sustaining 401 streak (the original bug: retry
	// the same dead token every 30 minutes forever) into a single recovered
	// fetch. accessTokenFor is told which token failed so it renews rather
	// than handing back the same one.
	token, rerr := accessTokenFor(token)
	if rerr != nil {
		return nil, fmt.Errorf("%v; renewing credentials also failed: %w", err, rerr)
	}
	usage, _, err = fetchUsage(token)
	return usage, err
}

// fetchUsage performs one usage request and reports the HTTP status
// alongside the result so Fetch can distinguish "credentials rejected" from
// every other failure without re-parsing an error string.
func fetchUsage(token string) (*Usage, int, error) {
	req, err := http.NewRequest(http.MethodGet, usageEndpoint, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "spotusage")

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("request %s: %w", usageEndpoint, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode != http.StatusOK {
		// This error is logged verbatim by backend/usage.go and can end up in
		// a user-shared debug-bundle (cli/cmd/debug-bundle.go) — cap how much
		// of the response body rides along. This endpoint is undocumented
		// (see package doc), so an error body's shape isn't guaranteed; on a
		// 401 in particular there's no reason to trust it doesn't echo back
		// account-identifying detail. The status code and error type (JSON's
		// first ~200 bytes) are enough to diagnose "fetch failed" without
		// carrying the full body along for the ride.
		return nil, resp.StatusCode, fmt.Errorf("%s: %s (%s)", usageEndpoint, resp.Status, truncateForLog(body))
	}

	var usage Usage
	if err := json.Unmarshal(body, &usage); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("decode usage response: %w", err)
	}
	return &usage, resp.StatusCode, nil
}

// truncateForLog bounds how much of an HTTP error body ends up in a log
// line or error chain — see the comment where this is called for why.
func truncateForLog(body []byte) string {
	const maxLen = 200
	if len(body) <= maxLen {
		return string(body)
	}
	return string(body[:maxLen]) + "...(truncated)"
}

// parseToken extracts just the access token from a stored credential blob.
// Credential reading, expiry tracking and renewal all live in
// credentials.go; this remains as the narrow "what's the token" accessor.
func parseToken(data []byte) (string, error) {
	creds, err := parseCredentials(data)
	if err != nil {
		return "", err
	}
	return creds.accessToken, nil
}
