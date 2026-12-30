package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func testSecret() []byte {
	return []byte("test-signing-secret-32-bytes-ok!")
}

func TestSignAndVerifyGatewayTokenRoundTrip(t *testing.T) {
	secret := testSecret()
	token, jti, expiresAt, err := signGatewayToken(secret)
	if err != nil {
		t.Fatalf("signGatewayToken failed: %v", err)
	}
	if jti == "" {
		t.Fatal("expected non-empty jti")
	}
	if expiresAt.Before(time.Now()) {
		t.Fatal("expiresAt should be in the future")
	}
	if strings.Count(token, ".") != 2 {
		t.Fatalf("expected a 3-segment JWT (header.payload.signature), got: %q", token)
	}

	claims, err := verifyGatewayToken(secret, token)
	if err != nil {
		t.Fatalf("verifyGatewayToken failed on a freshly signed token: %v", err)
	}
	if claims.Jti != jti {
		t.Errorf("claims.Jti = %q, want %q", claims.Jti, jti)
	}
	if claims.Sub != "spotusage-gateway" {
		t.Errorf("claims.Sub = %q, want %q", claims.Sub, "spotusage-gateway")
	}
}

func TestVerifyGatewayTokenRejectsWrongSecret(t *testing.T) {
	token, _, _, err := signGatewayToken(testSecret())
	if err != nil {
		t.Fatalf("signGatewayToken failed: %v", err)
	}

	_, err = verifyGatewayToken([]byte("a-completely-different-secret"), token)
	if err == nil {
		t.Fatal("expected verification to fail with the wrong secret, got nil error")
	}
}

func TestVerifyGatewayTokenRejectsTamperedPayload(t *testing.T) {
	secret := testSecret()
	token, _, _, err := signGatewayToken(secret)
	if err != nil {
		t.Fatalf("signGatewayToken failed: %v", err)
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("expected 3 segments, got %d", len(parts))
	}
	// Flip a character in the payload segment — simulates an attacker
	// trying to extend expiry or change the jti without the secret.
	tampered := parts[0] + "." + flipLastChar(parts[1]) + "." + parts[2]

	_, err = verifyGatewayToken(secret, tampered)
	if err == nil {
		t.Fatal("expected verification to fail on a tampered payload, got nil error")
	}
}

func TestVerifyGatewayTokenRejectsExpiredToken(t *testing.T) {
	secret := testSecret()

	// signGatewayToken always issues a token valid for gatewayTokenTTL —
	// to test expiry without waiting an hour, build one by hand with the
	// same signing logic but a past expiry.
	claims := gatewayTokenClaims{
		Sub: "spotusage-gateway",
		Jti: "test-jti",
		Iat: time.Now().Add(-2 * time.Hour).Unix(),
		Exp: time.Now().Add(-time.Hour).Unix(), // already expired
	}
	token := signClaimsForTest(t, secret, claims)

	_, err := verifyGatewayToken(secret, token)
	if err == nil {
		t.Fatal("expected verification to fail on an expired token, got nil error")
	}
	if !strings.Contains(err.Error(), "expired") {
		t.Errorf("expected an 'expired' error, got: %v", err)
	}
}

func TestVerifyGatewayTokenRejectsMalformedToken(t *testing.T) {
	secret := testSecret()
	cases := []string{
		"",
		"not-a-jwt",
		"only.two",
		"a.b.c.d", // 4 segments
	}
	for _, tc := range cases {
		if _, err := verifyGatewayToken(secret, tc); err == nil {
			t.Errorf("expected verification to fail for malformed token %q, got nil error", tc)
		}
	}
}

// flipLastChar mutates the last character of a base64url segment to
// something different, keeping the segment decodable (still valid
// base64url) so the failure being tested is signature mismatch, not a
// decoding error.
func flipLastChar(s string) string {
	if s == "" {
		return "A"
	}
	last := s[len(s)-1]
	replacement := byte('A')
	if last == 'A' {
		replacement = 'B'
	}
	return s[:len(s)-1] + string(replacement)
}

// signClaimsForTest signs arbitrary claims (including already-expired
// ones) the way signGatewayToken does internally, without exposing that
// flexibility in the real signing function — production code should never
// be able to mint an already-expired token.
func signClaimsForTest(t *testing.T, secret []byte, claims gatewayTokenClaims) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	payloadSegment := base64.RawURLEncoding.EncodeToString(payload)
	signingInput := jwtHeaderSegment + "." + payloadSegment

	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signingInput))
	sigSegment := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	return signingInput + "." + sigSegment
}
