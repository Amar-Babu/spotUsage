// Gateway authentication: short-lived, signed tokens the caller must present
// (via the X-SpotUsage-Gateway-Token header, kept separate from
// Authorization — that header already carries the caller's own Anthropic
// credentials straight through to Anthropic, see gateway.go's proxy) to use
// the gateway proxy, when Config.GatewayAuthRequired is enabled.
//
// Without this, "loopback-only" (see loopback.go) is the *entire* trust
// boundary: any process on the machine — another user's script, a
// compromised dependency, a browser tab hitting localhost — can ride the
// gateway and burn the real Claude subscription's quota, since the gateway
// forwards whatever Authorization the caller sends straight through.
// Per-connection tokens narrow that: only whoever minted a token (by
// reaching the already-loopback-protected API server) in the last hour can
// use the proxy.
//
// Hand-rolled rather than a JWT library: this project has no JWT dependency
// today (see go.mod — mux/go-sqlite3/cobra/viper only) and the same
// "don't add a dependency for something this small" call already made for
// ID generation (see db/cron.go's GenerateCronID) applies here. JWT itself
// is just header.payload.signature, each base64url-encoded, HMAC-signed —
// simple enough to implement correctly in ~60 lines without a library, and
// doing so keeps the token format standard (any JWT-aware tool can decode
// the header/payload for debugging) even though verification is local-only.
package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const gatewayTokenTTL = 1 * time.Hour

// gatewayTokenHeader is deliberately not "Authorization" — that header
// already carries the caller's own Anthropic credentials straight through
// to Anthropic (see gateway.go's handleProxyRequest / the reverse proxy),
// and overloading it here would break that pass-through.
const gatewayTokenHeader = "X-SpotUsage-Gateway-Token"

var jwtHeaderSegment = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

type gatewayTokenClaims struct {
	Sub string `json:"sub"` // fixed "spotusage-gateway" — single-purpose token, no user identity to carry
	Jti string `json:"jti"` // matches this token's db.GatewayToken.ID — the server-side record for revocation/metering
	Iat int64  `json:"iat"`
	Exp int64  `json:"exp"`
}

// generateTokenID returns a 16-byte crypto/rand hex string — same approach
// as db.GenerateCronID (no UUID dependency in go.mod today).
func generateTokenID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString(b[:8]) // fallback to 8 bytes on error
	}
	return hex.EncodeToString(b)
}

// signGatewayToken issues a new JWT valid for gatewayTokenTTL from now,
// with a fresh jti the caller is expected to persist as a db.GatewayToken
// row before handing the token back to the client.
//
// .UTC() matters here: the returned expiresAt gets stored as
// db.GatewayToken.ExpiresAt and later compared against time.Now() in
// api.go's CountActiveGatewayTokens — see cron_watcher.go's fix (same bug
// class, found and fixed in that file first) for why mixing local- and
// UTC-formatted timestamps in a SQLite TEXT comparison silently gives the
// wrong answer.
func signGatewayToken(secret []byte) (token string, jti string, expiresAt time.Time, err error) {
	now := time.Now().UTC()
	exp := now.Add(gatewayTokenTTL)
	jti = generateTokenID()
	claims := gatewayTokenClaims{Sub: "spotusage-gateway", Jti: jti, Iat: now.Unix(), Exp: exp.Unix()}

	payload, err := json.Marshal(claims)
	if err != nil {
		return "", "", time.Time{}, fmt.Errorf("marshal claims: %w", err)
	}
	payloadSegment := base64.RawURLEncoding.EncodeToString(payload)

	signingInput := jwtHeaderSegment + "." + payloadSegment
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signingInput))
	sigSegment := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	return signingInput + "." + sigSegment, jti, exp, nil
}

// verifyGatewayToken checks the signature and expiry of a token minted by
// signGatewayToken and returns its claims (the caller still needs to check
// the jti against db.GatewayToken for revocation — signature validity alone
// doesn't know about revocation, that's the whole point of tracking it
// server-side). Returns an error describing exactly what failed — callers
// only need to know "reject with 401", but a specific reason is worth
// logging server-side for debugging a misconfigured client.
func verifyGatewayToken(secret []byte, token string) (gatewayTokenClaims, error) {
	var claims gatewayTokenClaims

	segments := splitJWT(token)
	if len(segments) != 3 {
		return claims, errors.New("malformed token: expected 3 segments")
	}
	headerSeg, payloadSeg, sigSeg := segments[0], segments[1], segments[2]

	if headerSeg != jwtHeaderSegment {
		return claims, errors.New("unrecognized token header")
	}

	signingInput := headerSeg + "." + payloadSeg
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signingInput))
	expectedSig := mac.Sum(nil)

	gotSig, err := base64.RawURLEncoding.DecodeString(sigSeg)
	if err != nil {
		return claims, fmt.Errorf("invalid signature encoding: %w", err)
	}
	if !hmac.Equal(gotSig, expectedSig) {
		return claims, errors.New("signature mismatch")
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(payloadSeg)
	if err != nil {
		return claims, fmt.Errorf("invalid payload encoding: %w", err)
	}
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return claims, fmt.Errorf("invalid payload JSON: %w", err)
	}
	if time.Now().Unix() > claims.Exp {
		return claims, errors.New("token expired")
	}
	return claims, nil
}

func splitJWT(token string) []string {
	var segments []string
	start := 0
	for i := 0; i < len(token); i++ {
		if token[i] == '.' {
			segments = append(segments, token[start:i])
			start = i + 1
		}
	}
	segments = append(segments, token[start:])
	return segments
}

// loadOrCreateJWTSecret returns the persistent HMAC signing key, generating
// a new random one on first use. Stored outside the SQLite DB deliberately
// — a debug-bundle or DB backup shouldn't casually include the live signing
// key (compare backend/claudeusage/oauth.go's keychain-first approach for
// the same "don't let secrets ride along with routine diagnostics" instinct
// that motivated the debug-bundle redaction fix).
func loadOrCreateJWTSecret() ([]byte, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, ".spotUsage")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "jwt_secret")

	if data, err := os.ReadFile(path); err == nil && len(data) >= 32 {
		return data, nil
	}

	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("generate signing secret: %w", err)
	}
	if err := os.WriteFile(path, secret, 0600); err != nil {
		return nil, fmt.Errorf("persist signing secret: %w", err)
	}
	return secret, nil
}
