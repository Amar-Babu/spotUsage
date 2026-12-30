package cmd

import (
	"strings"
	"testing"
)

// TestRedactSecretsNoLeftoverTokenFragments guards against the exact bug a
// security review caught in this file: earlier redaction patterns used
// narrow character classes ([A-Za-z0-9_-] / [A-Za-z0-9_.-]) that stopped at
// the first "+", "/", or unlisted "." in a real token, leaving the tail of
// the token in cleartext immediately next to a "[REDACTED]" marker that
// reads as reassuring — worse than no redaction, since it looks safe.
// Confirmed live before the fix:
//
//	"Bearer sk-ant-oat01-abc123XYZ+def456/ghi789==" -> "[REDACTED]+def456/ghi789=="
//
// Each case asserts the exact secret substring is gone — not a blanket
// "no long alphanumeric run survives" heuristic, which false-positives on
// perfectly safe URLs/hostnames that happen to be long.
func TestRedactSecretsNoLeftoverTokenFragments(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		secrets []string // substrings that must NOT appear anywhere in the output
	}{
		{
			name:    "bearer token with base64 special chars",
			input:   "Bearer sk-ant-oat01-abc123XYZ+def456/ghi789==",
			secrets: []string{"abc123XYZ", "def456", "ghi789"},
		},
		{
			name:    "sk-ant token with dot suffix",
			input:   "token: sk-ant-api03-R2VuZXJpY1Rva2VuLnZhbHVl.signature",
			secrets: []string{"R2VuZXJpY1Rva2VuLnZhbHVl", "signature"},
		},
		{
			name:    "three-segment JWT",
			input:   "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c",
			secrets: []string{"eyJhbGciOiJIUzI1NiJ9", "SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"},
		},
		{
			name:    "token echoed inside an API error body",
			input:   `live usage fetch failed: https://api.anthropic.com/api/oauth/usage: 401 Unauthorized ({"error":"invalid token sk-ant-oat01-realtoken123456789ABCDEF"})`,
			secrets: []string{"realtoken123456789ABCDEF"},
		},
		{
			name:    "api_key= form",
			input:   "curl https://api.example.com?api_key=abcdef0123456789ABCDEF0123456789",
			secrets: []string{"abcdef0123456789ABCDEF0123456789"},
		},
		{
			name:    "keychain URI",
			input:   "keychain://claude-code-credentials/some-secret-blob-value-1234567890",
			secrets: []string{"some-secret-blob-value-1234567890"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := &Bundle{}
			b.addSection("TEST", tc.input)
			b.redactSecrets()
			out := b.content["TEST"]

			for _, secret := range tc.secrets {
				if strings.Contains(out, secret) {
					t.Errorf("secret fragment %q survived redaction: %q", secret, out)
				}
			}
			if !strings.Contains(out, "REDACTED") {
				t.Errorf("expected some redaction marker in output, got: %q", out)
			}
		})
	}
}

// TestCollectDoctorChecksSharesDoctorDiagnostics guards queue item #12
// (reconcile doctor and debug-bundle): the bundle's "DOCTOR CHECKS" section
// must come from the exact same collectDiagnostics() doctor itself prints,
// not a separate/divergent set of checks. Doesn't assert on any specific
// check's pass/fail (that depends on whether a real backend happens to be
// running when the test executes) — just that every diagnostic name doctor
// would report actually shows up in the bundle section.
func TestCollectDoctorChecksSharesDoctorDiagnostics(t *testing.T) {
	b := &Bundle{}
	b.collectDoctorChecks()

	out, ok := b.content["DOCTOR CHECKS"]
	if !ok {
		t.Fatal("expected a DOCTOR CHECKS section, found none")
	}

	for _, check := range collectDiagnostics() {
		if !strings.Contains(out, check.name) {
			t.Errorf("DOCTOR CHECKS section missing diagnostic %q that collectDiagnostics() reports:\n%s", check.name, out)
		}
	}
}

// TestRedactSecretsPreservesNonSensitiveLines makes sure the whole-line
// fallback (redactLinesMentioningAuth) doesn't over-fire on ordinary
// diagnostic output that just happens to contain numbers.
func TestRedactSecretsPreservesNonSensitiveLines(t *testing.T) {
	b := &Bundle{}
	b.addSection("TEST", "session usage window rolled over: 74359643 -> 67903226 tokens")
	b.redactSecrets()
	out := b.content["TEST"]

	if strings.Contains(out, "REDACTED") {
		t.Errorf("ordinary log line was redacted unnecessarily: %q", out)
	}
	if !strings.Contains(out, "74359643") {
		t.Errorf("ordinary log line content was altered: %q", out)
	}
}
