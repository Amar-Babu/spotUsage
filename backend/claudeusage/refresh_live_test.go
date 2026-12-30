package claudeusage

import (
	"os"
	"testing"
	"time"
)

// TestLiveRefreshEndToEnd exercises the real credential renewal against
// Anthropic: it forces a refresh, confirms the new access token is accepted
// by the usage endpoint, and confirms the rotated credentials were written
// back where Claude Code will find them.
//
// Opt-in via SPOTUSAGE_LIVE_REFRESH_TEST=1 because it has real side effects
// — a refresh consumes the current refresh token and rotates in a new one.
// That is exactly why it exists: the renewal path only fires when a token
// ages out, typically overnight and unobserved, so without a deliberate way
// to run it on demand its first real execution would be in the dark.
func TestLiveRefreshEndToEnd(t *testing.T) {
	if os.Getenv("SPOTUSAGE_LIVE_REFRESH_TEST") != "1" {
		t.Skip("set SPOTUSAGE_LIVE_REFRESH_TEST=1 to run (rotates real credentials)")
	}

	before, err := readCredentials()
	if err != nil {
		t.Fatalf("readCredentials: %v", err)
	}
	t.Logf("before: expiresAt=%s fromFile=%v", before.expiresAt.Format(time.RFC3339), before.fromFile)

	// Passing the current access token as "stale" is what forces renewal
	// rather than reuse — the same path Fetch takes after a 401.
	token, err := accessTokenFor(before.accessToken)
	if err != nil {
		t.Fatalf("accessTokenFor forced a refresh and failed: %v", err)
	}
	if token == before.accessToken {
		t.Fatal("access token unchanged; no refresh happened")
	}

	after, err := readCredentials()
	if err != nil {
		t.Fatalf("re-reading credentials after refresh: %v", err)
	}
	if after.accessToken != token {
		t.Error("the renewed access token was not persisted where Claude Code reads it")
	}
	if !after.expiresAt.After(time.Now()) {
		t.Errorf("persisted expiresAt is not in the future: %s", after.expiresAt)
	}
	if after.refreshToken == "" {
		t.Fatal("refresh token was blanked — Claude Code would be unable to renew")
	}

	// Fields this package doesn't manage must survive the write-back, or the
	// credential store is corrupted for Claude Code even though the tokens
	// look right.
	for _, field := range []string{"scopes", "subscriptionType", "refreshTokenExpiresAt"} {
		if _, ok := after.oauthRaw[field]; !ok {
			t.Errorf("write-back dropped %q from the credential blob", field)
		}
	}

	if _, _, err := fetchUsage(token); err != nil {
		t.Fatalf("renewed token was rejected by the usage endpoint: %v", err)
	}
	t.Logf("after:  expiresAt=%s — renewed token accepted by the usage endpoint",
		after.expiresAt.Format(time.RFC3339))
}
