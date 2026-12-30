// Credential handling for the live usage fetch: reading Claude Code's OAuth
// credentials, and — the part that matters — renewing the access token when
// it expires instead of spinning on 401s until a human intervenes.
//
// Why this file exists at all: the access token Claude Code stores lasts
// roughly 8 hours, and *nothing* renews it in the background. Claude Code
// renews it lazily, as a side effect of making a request. So on any machine
// where Claude Code sits idle longer than the token's lifetime — overnight,
// a weekend, a day spent in another editor — the stored token goes stale and
// this package's Fetch() got a 401 on every attempt until the user happened
// to start a session. Confirmed in backend.log: unbroken 401 streaks through
// the small hours, clearing on their own the moment a session started.
//
// That produced the worst possible failure shape: the tray showed a
// permanent "Auth Error — run claude auth login" banner while Claude Code
// itself was perfectly happy and never once prompted for a login, because
// nothing was actually wrong with the credentials. The advice was wrong, the
// alarm was wrong, and the usage numbers silently degraded to the local
// estimate. Renewing the token here is what makes that whole class of
// failure go away rather than be reported more politely.
//
// Refreshing carries one genuine hazard, and most of the care below is
// spent on it: Anthropic *rotates* refresh tokens. A refresh consumes the
// old refresh token and issues a new one. If this package refreshes and then
// fails to persist the result where Claude Code looks, Claude Code is left
// holding a dead refresh token and the user really does get logged out — the
// exact outcome this file exists to prevent, caused by the fix for it. So
// every refresh here is serialized, written back losslessly to the same
// store Claude Code reads, and abandoned (rather than forced) if Claude Code
// turns out to have refreshed first.
package claudeusage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	// tokenEndpoint and oauthClientID are Claude Code's own public OAuth
	// client registration — the same pair the CLI uses for its own silent
	// renewals. Like usageEndpoint (see oauth.go) this is undocumented and
	// carries no stability guarantee; a change here surfaces as
	// ErrReauthRequired, which degrades to the local estimate rather than
	// breaking anything.
	tokenEndpoint = "https://console.anthropic.com/v1/oauth/token"
	oauthClientID = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"

	keychainService = "Claude Code-credentials"

	// refreshSkew renews slightly ahead of the stated expiry so a token
	// doesn't lapse mid-flight between the expiry check and the request
	// landing at Anthropic. Deliberately small: every minute of lead time
	// widens the window in which both this process and Claude Code might
	// decide a refresh is due, and concurrent refreshes are the one thing
	// worth avoiding here (see the package doc on rotation).
	refreshSkew = 2 * time.Minute
)

// ErrReauthRequired means the stored refresh token itself was rejected —
// the one case where the user genuinely does have to log in again, and
// therefore the only case where telling them so is correct. Everything
// else (expired access token, transient network failure, rate limiting)
// is recoverable without them.
var ErrReauthRequired = errors.New("Claude Code credentials are no longer valid; run /login in Claude Code")

// refreshMu serializes refreshes between goroutines in this process. The
// lock file (see withRefreshLock) covers the separate daemon/tray/CLI
// processes. Both are needed: two refreshes racing means one of them burns
// a refresh token the other is about to rely on.
var refreshMu sync.Mutex

// credentials is Claude Code's stored credential blob, parsed just enough to
// use and renew it while preserving everything else verbatim.
//
// raw and oauthRaw keep the original JSON objects field-for-field so a
// write-back can replace exactly the three fields a refresh changes and
// leave the rest — scopes, subscriptionType, rateLimitTier,
// refreshTokenExpiresAt, and any field a future Claude Code version adds —
// bit-identical. Round-tripping through a typed struct would silently drop
// unknown fields, which for a credential store shared with another program
// is a corruption bug waiting to happen.
type credentials struct {
	accessToken  string
	refreshToken string
	expiresAt    time.Time // zero when the blob carries no expiry

	raw      map[string]json.RawMessage
	oauthRaw map[string]json.RawMessage
	fromFile bool // read from ~/.claude/.credentials.json rather than Keychain
}

// needsRefresh reports whether the access token is expired, or close enough
// that it shouldn't be relied on. A blob with no expiry is treated as fine:
// the request itself will report a 401 if it isn't, and Fetch handles that.
func (c *credentials) needsRefresh() bool {
	if c.expiresAt.IsZero() {
		return false
	}
	return time.Now().After(c.expiresAt.Add(-refreshSkew))
}

// accessTokenFor returns a usable access token, renewing it if necessary.
//
// stale is the token that just came back 401 from the usage endpoint, or ""
// on a first attempt. Passing it is what makes the retry path safe against a
// thundering herd: if the store already holds a *different* token than the
// one that failed, some other process (or Claude Code) has already renewed
// and this call just uses that result instead of spending the refresh token
// on a second, redundant renewal.
func accessTokenFor(stale string) (string, error) {
	creds, err := readCredentials()
	if err != nil {
		return "", err
	}
	if usable(creds, stale) {
		return creds.accessToken, nil
	}

	refreshMu.Lock()
	defer refreshMu.Unlock()

	release, err := withRefreshLock()
	if err != nil {
		return "", err
	}
	defer release()

	// Re-read after taking both locks. Waiting for the lock is precisely the
	// window in which whoever held it did the refresh we were about to do.
	creds, err = readCredentials()
	if err != nil {
		return "", err
	}
	if usable(creds, stale) {
		return creds.accessToken, nil
	}

	refreshed, err := refreshCredentials(creds)
	if err != nil {
		return "", err
	}
	return refreshed.accessToken, nil
}

// usable reports whether these credentials can be used as-is: unexpired, and
// not the specific token a caller already saw rejected.
func usable(c *credentials, stale string) bool {
	if c.needsRefresh() {
		return false
	}
	return stale == "" || c.accessToken != stale
}

// refreshCredentials exchanges the refresh token for a new access token and
// persists the result. Callers must hold both refreshMu and the lock file.
func refreshCredentials(old *credentials) (*credentials, error) {
	body, err := json.Marshal(map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": old.refreshToken,
		"client_id":     oauthClientID,
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(http.MethodPost, tokenEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "spotusage")

	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("refresh access token: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		// invalid_grant is the endpoint's way of saying the refresh token is
		// spent or revoked — genuinely unrecoverable without a human. Every
		// other status (429, 5xx, a network blip) is transient and must not
		// be reported as "you need to log in again": that message is the
		// original bug, and misfiring it on a rate limit would reintroduce
		// exactly the false alarm this change removes.
		if resp.StatusCode == http.StatusBadRequest && bytes.Contains(respBody, []byte("invalid_grant")) {
			return nil, ErrReauthRequired
		}
		return nil, fmt.Errorf("refresh access token: %s (%s)", resp.Status, truncateForLog(respBody))
	}

	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(respBody, &tok); err != nil {
		return nil, fmt.Errorf("decode refresh response: %w", err)
	}
	if tok.AccessToken == "" {
		return nil, errors.New("refresh response contained no access_token")
	}

	next := &credentials{
		accessToken:  tok.AccessToken,
		refreshToken: tok.RefreshToken,
		raw:          old.raw,
		oauthRaw:     old.oauthRaw,
		fromFile:     old.fromFile,
	}
	// A response that omits refresh_token means the old one is still valid
	// (no rotation this time) — keep it rather than blanking the field.
	if next.refreshToken == "" {
		next.refreshToken = old.refreshToken
	}
	if tok.ExpiresIn > 0 {
		next.expiresAt = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	}

	if err := persistCredentials(old, next); err != nil {
		// The refresh already happened server-side, so the old refresh token
		// is spent whether or not this write landed. Returning the new token
		// anyway keeps *this* fetch working; the error is what tells the
		// operator that Claude Code's copy may now be stale.
		return next, fmt.Errorf("refreshed access token but could not persist it: %w", err)
	}
	return next, nil
}

// persistCredentials writes renewed credentials back to wherever Claude Code
// keeps them, and refuses to do so if Claude Code got there first.
//
// The guard is the important half. Between reading the credentials and
// finishing the HTTP refresh, Claude Code may have run a refresh of its own
// — the lock file only coordinates spotUsage's own processes, it has no
// authority over the CLI. If the stored refresh token has changed underneath
// us, Claude Code's newer credentials are the live ones and ours are already
// superseded; overwriting them would hand Claude Code a spent token and log
// the user out. Standing down is always the safe move, because the worst
// case is one wasted refresh and a fetch that falls back to the local
// estimate for a cycle.
func persistCredentials(old, next *credentials) error {
	current, err := readCredentials()
	if err == nil && current.refreshToken != old.refreshToken {
		return errors.New("credentials changed underneath us (Claude Code refreshed first); not overwriting")
	}

	blob, err := next.marshal()
	if err != nil {
		return err
	}
	if next.fromFile {
		return writeCredentialsFile(blob)
	}
	return writeCredentialsKeychain(blob)
}

// marshal rebuilds the stored JSON blob with only the refreshed fields
// replaced — see the credentials doc comment on why this goes through the
// preserved raw maps instead of a struct.
func (c *credentials) marshal() ([]byte, error) {
	oauthObj := make(map[string]json.RawMessage, len(c.oauthRaw)+3)
	for k, v := range c.oauthRaw {
		oauthObj[k] = v
	}

	access, err := json.Marshal(c.accessToken)
	if err != nil {
		return nil, err
	}
	refresh, err := json.Marshal(c.refreshToken)
	if err != nil {
		return nil, err
	}
	oauthObj["accessToken"] = access
	oauthObj["refreshToken"] = refresh
	if !c.expiresAt.IsZero() {
		// Milliseconds since epoch — the unit Claude Code already stores in
		// this field. Writing seconds here would read back as a date in 1970
		// and make every subsequent check think the token was expired.
		ms, err := json.Marshal(c.expiresAt.UnixMilli())
		if err != nil {
			return nil, err
		}
		oauthObj["expiresAt"] = ms
	}

	encodedOAuth, err := json.Marshal(oauthObj)
	if err != nil {
		return nil, err
	}

	top := make(map[string]json.RawMessage, len(c.raw)+1)
	for k, v := range c.raw {
		top[k] = v
	}
	top["claudeAiOauth"] = encodedOAuth
	return json.Marshal(top)
}

// readCredentials finds Claude Code's stored credentials, preferring the
// cross-platform file and falling back to the macOS Keychain (where Claude
// Code puts them on this platform instead).
func readCredentials() (*credentials, error) {
	if data, err := os.ReadFile(credentialsFilePath()); err == nil {
		creds, perr := parseCredentials(data)
		if perr == nil {
			creds.fromFile = true
			return creds, nil
		}
	}

	if runtime.GOOS == "darwin" {
		out, err := exec.Command("security", "find-generic-password",
			"-s", keychainService, "-w").Output()
		if err == nil {
			return parseCredentials(out)
		}
	}

	return nil, fmt.Errorf("no Claude Code credentials found (checked %s"+
		" and macOS Keychain) — is Claude Code installed and logged in?", credentialsFilePath())
}

func credentialsFilePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".credentials.json"
	}
	return filepath.Join(home, ".claude", ".credentials.json")
}

func parseCredentials(data []byte) (*credentials, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, fmt.Errorf("parse credentials JSON: %w", err)
	}
	inner, ok := top["claudeAiOauth"]
	if !ok {
		return nil, errors.New("credentials JSON has no claudeAiOauth object")
	}
	var oauthObj map[string]json.RawMessage
	if err := json.Unmarshal(inner, &oauthObj); err != nil {
		return nil, fmt.Errorf("parse claudeAiOauth object: %w", err)
	}

	creds := &credentials{raw: top, oauthRaw: oauthObj}
	if err := json.Unmarshal(oauthObj["accessToken"], &creds.accessToken); err != nil || creds.accessToken == "" {
		return nil, errors.New("credentials JSON has no claudeAiOauth.accessToken field")
	}
	if v, ok := oauthObj["refreshToken"]; ok {
		_ = json.Unmarshal(v, &creds.refreshToken)
	}
	if v, ok := oauthObj["expiresAt"]; ok {
		var ms int64
		if json.Unmarshal(v, &ms) == nil && ms > 0 {
			creds.expiresAt = time.UnixMilli(ms)
		}
	}
	return creds, nil
}

func writeCredentialsFile(blob []byte) error {
	path := credentialsFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	// Write-and-rename so a crash mid-write can't leave Claude Code reading a
	// truncated credential file — losing the credentials outright is the
	// failure this whole file is trying to avoid.
	tmp := path + ".spotusage-tmp"
	if err := os.WriteFile(tmp, blob, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// writeCredentialsKeychain updates the existing Keychain item in place
// (-U), preserving its account attribute so Claude Code still finds it.
//
// The secret is passed as an argv element, which is briefly visible to
// other processes on the machine via the process list. That is not great,
// and it is worth naming rather than glossing: the alternative is a cgo
// Keychain binding, a new build dependency for this one call. On a
// single-user machine, where any process able to read the process list can
// already run `security find-generic-password -w` and read the credential
// outright, the exposure does not change the threat model.
func writeCredentialsKeychain(blob []byte) error {
	account, err := keychainAccount()
	if err != nil {
		return err
	}
	cmd := exec.Command("security", "add-generic-password",
		"-U", "-s", keychainService, "-a", account, "-w", string(blob))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("security add-generic-password: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// keychainAccount reads the existing item's account attribute rather than
// assuming the local username: writing under a different account name would
// create a second item instead of updating the one Claude Code reads,
// leaving the CLI on stale credentials.
func keychainAccount() (string, error) {
	out, err := exec.Command("security", "find-generic-password", "-s", keychainService).Output()
	if err != nil {
		return "", fmt.Errorf("locate keychain item: %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, `"acct"`) {
			continue
		}
		if i := strings.Index(line, `="`); i >= 0 {
			return strings.TrimSuffix(line[i+2:], `"`), nil
		}
	}
	return "", errors.New("keychain item has no account attribute")
}

// withRefreshLock serializes refreshes across spotUsage processes (daemon,
// tray, CLI all link this package). Implemented as an exclusive-create lock
// file rather than flock to keep the package dependency-free and buildable
// on every GOOS.
func withRefreshLock() (func(), error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, ".spotUsage")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "oauth_refresh.lock")

	const (
		staleAfter = 60 * time.Second
		waitFor    = 30 * time.Second
		poll       = 200 * time.Millisecond
	)

	deadline := time.Now().Add(waitFor)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			f.Close()
			return func() { os.Remove(path) }, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		// A lock file left behind by a killed process would otherwise wedge
		// every future refresh permanently — exactly the "broken until a
		// human intervenes" shape being removed here.
		if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > staleAfter {
			os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, errors.New("timed out waiting for the credential refresh lock")
		}
		time.Sleep(poll)
	}
}
