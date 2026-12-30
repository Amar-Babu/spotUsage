package claudeusage

import (
	"encoding/json"
	"testing"
	"time"
)

// realBlob mirrors the actual shape stored by Claude Code, including the
// fields this package never reads. Those are the ones a write-back is most
// likely to silently drop, which is why they're here.
const realBlob = `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-old","refreshToken":"sk-ant-ort01-old",` +
	`"expiresAt":1785419579270,"refreshTokenExpiresAt":1787594844270,` +
	`"scopes":["user:inference","user:profile"],"subscriptionType":"pro","rateLimitTier":"default_claude_ai"}}`

func TestParseCredentialsReadsExpiry(t *testing.T) {
	creds, err := parseCredentials([]byte(realBlob))
	if err != nil {
		t.Fatalf("parseCredentials failed: %v", err)
	}
	if creds.refreshToken != "sk-ant-ort01-old" {
		t.Errorf("refreshToken = %q", creds.refreshToken)
	}
	if got, want := creds.expiresAt.UnixMilli(), int64(1785419579270); got != want {
		t.Errorf("expiresAt = %d, want %d", got, want)
	}
}

// The bug this whole change exists to fix: an expired stored token was used
// verbatim, forever, producing an endless 401 streak.
func TestNeedsRefreshDetectsExpiredToken(t *testing.T) {
	cases := []struct {
		name      string
		expiresAt time.Time
		want      bool
	}{
		{"expired hours ago", time.Now().Add(-8 * time.Hour), true},
		{"expiring inside the skew", time.Now().Add(refreshSkew / 2), true},
		{"valid for hours", time.Now().Add(6 * time.Hour), false},
		{"no expiry recorded", time.Time{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &credentials{expiresAt: tc.expiresAt}
			if got := c.needsRefresh(); got != tc.want {
				t.Errorf("needsRefresh() = %v, want %v", got, tc.want)
			}
		})
	}
}

// A write-back that drops scopes or subscriptionType would corrupt the
// credential store Claude Code depends on — a far worse outcome than the
// stale-token bug being fixed.
func TestMarshalPreservesUnknownFieldsAndUpdatesRotatedOnes(t *testing.T) {
	creds, err := parseCredentials([]byte(realBlob))
	if err != nil {
		t.Fatalf("parseCredentials failed: %v", err)
	}
	creds.accessToken = "sk-ant-oat01-new"
	creds.refreshToken = "sk-ant-ort01-new"
	creds.expiresAt = time.UnixMilli(1799999999000)

	blob, err := creds.marshal()
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	var got struct {
		OAuth struct {
			AccessToken           string   `json:"accessToken"`
			RefreshToken          string   `json:"refreshToken"`
			ExpiresAt             int64    `json:"expiresAt"`
			RefreshTokenExpiresAt int64    `json:"refreshTokenExpiresAt"`
			Scopes                []string `json:"scopes"`
			SubscriptionType      string   `json:"subscriptionType"`
			RateLimitTier         string   `json:"rateLimitTier"`
		} `json:"claudeAiOauth"`
	}
	if err := json.Unmarshal(blob, &got); err != nil {
		t.Fatalf("re-parse failed: %v", err)
	}

	if got.OAuth.AccessToken != "sk-ant-oat01-new" || got.OAuth.RefreshToken != "sk-ant-ort01-new" {
		t.Errorf("rotated fields not written: %+v", got.OAuth)
	}
	if got.OAuth.ExpiresAt != 1799999999000 {
		t.Errorf("expiresAt = %d, want milliseconds 1799999999000", got.OAuth.ExpiresAt)
	}
	if got.OAuth.RefreshTokenExpiresAt != 1787594844270 {
		t.Error("dropped refreshTokenExpiresAt")
	}
	if len(got.OAuth.Scopes) != 2 {
		t.Errorf("dropped scopes: %v", got.OAuth.Scopes)
	}
	if got.OAuth.SubscriptionType != "pro" || got.OAuth.RateLimitTier != "default_claude_ai" {
		t.Errorf("dropped subscription fields: %+v", got.OAuth)
	}
}

// Round-tripping must be stable: re-parsing what we wrote has to yield the
// same values, or the next refresh cycle reads back garbage.
func TestMarshalRoundTrips(t *testing.T) {
	creds, err := parseCredentials([]byte(realBlob))
	if err != nil {
		t.Fatalf("parseCredentials failed: %v", err)
	}
	blob, err := creds.marshal()
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	again, err := parseCredentials(blob)
	if err != nil {
		t.Fatalf("re-parse failed: %v", err)
	}
	if again.accessToken != creds.accessToken || again.refreshToken != creds.refreshToken {
		t.Error("tokens changed across a round trip")
	}
	if !again.expiresAt.Equal(creds.expiresAt) {
		t.Errorf("expiresAt changed across a round trip: %v -> %v", creds.expiresAt, again.expiresAt)
	}
}

func TestUsableRejectsTheTokenThatJustFailed(t *testing.T) {
	c := &credentials{accessToken: "tok-a", expiresAt: time.Now().Add(time.Hour)}

	if !usable(c, "") {
		t.Error("a valid token with no known-stale token should be usable")
	}
	if usable(c, "tok-a") {
		t.Error("the exact token that just returned 401 must not be reused")
	}
	if !usable(c, "tok-old") {
		t.Error("a token differing from the failed one means someone already refreshed; use it")
	}
}

func TestParseCredentialsRejectsMissingOAuthObject(t *testing.T) {
	if _, err := parseCredentials([]byte(`{"somethingElse":{}}`)); err == nil {
		t.Error("expected an error when claudeAiOauth is absent")
	}
}
