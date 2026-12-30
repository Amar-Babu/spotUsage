package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/amarbabu/spotUsage/backend/claudeusage"
	"github.com/amarbabu/spotUsage/backend/localusage"
)

// housekeepingTick is how often the fetcher wakes up to check whether the
// user-configured refresh interval has elapsed. It's independent of that
// interval so a config change (spotusage config set --refresh-interval)
// takes effect within one tick instead of requiring a restart.
const housekeepingTick = 15 * time.Second

const defaultRefreshInterval = 10 * time.Minute

// minScanInterval bounds how often EnsureFresh can trigger an on-demand
// LOCAL scan — independent of, and much smaller than, the user-configured
// background RefreshIntervalSeconds. Local transcript scanning is cheap
// (~40ms for a typical multi-file history), so this exists only to stop a
// pathological rapid-fire caller (e.g. `watch --interval 1s`) from
// rescanning on literally every call, not to gate normal usage. Without
// this on-demand path, every consumer — status, the hook, the statusline,
// the gateway's own blocking check — was only as fresh as the last
// background tick, which defaults to 10 minutes: a real usability bug,
// not just a cosmetic one, since a stale blocking decision means the
// gateway can stay wrongly blocked (or wrongly open) for up to that long.
const minScanInterval = 2 * time.Second

// minOAuthFetchInterval is separate from, and much larger than,
// minScanInterval: the OAuth usage fetch hits a live, undocumented
// Anthropic endpoint, not a local file. The community tool that discovered
// it (github.com/ohugonnot/claude-code-statusline) explicitly warns against
// polling it too aggressively ("do not set to 0, causes rate limiting") and
// defaults to 300s.
//
// This used to be 60s — more aggressive than that documented-safe default —
// on the reasoning that EnsureFresh is on-demand rather than a continuous
// background poll. In practice the tray's own status polling (10s interval,
// frontend/electron/main.ts) drives EnsureFresh continuously anyway, so the
// 60s value meant we were fetching this endpoint roughly 5x more often than
// the community tool considers safe. Live-confirmed: this endpoint returned
// 429 continuously for hours at a time on this account, on more than one
// occasion, strongly suggesting our own polling (not Claude Code's, which
// only calls this on-demand — e.g. when the user runs /usage) was the
// dominant source of load against a per-account rate limit shared with
// Claude Code CLI itself. Matching the documented-safe 300s cadence.
const minOAuthFetchInterval = 300 * time.Second

// maxOAuthBackoff caps how far consecutive failures push the retry interval
// out — see oauthBackoff. Confirmed live: a rate-limited window
// (api.anthropic.com/api/oauth/usage returning 429) can last well over an
// hour; retrying at a fixed cadence the whole time both keeps the backend
// stuck reporting the degraded "estimated" usage_source far longer than
// necessary and adds to whatever is causing the rate limit in the first
// place. 30 minutes (kept above 4x minOAuthFetchInterval so backoff still
// has room to actually grow across a few failures before hitting the cap)
// is long enough to stop contributing to a sustained limit while still
// recovering promptly once it lifts.
const maxOAuthBackoff = 30 * time.Minute

// oauthBackoff returns how long to wait before the next OAuth fetch attempt,
// given how many consecutive failures preceded it: minOAuthFetchInterval on
// the first attempt (or after a success), doubling per additional failure
// and capped at maxOAuthBackoff. This is what makes Scan's OAuth fetch a
// real "check and sync" routine rather than a blind fixed-interval retry
// that just keeps hammering an endpoint that's already told it to slow
// down — a live incident (repeated 429s for over an hour, confirmed in
// backend.log) is exactly what motivated this.
func oauthBackoff(consecutiveFailures int) time.Duration {
	d := minOAuthFetchInterval
	for i := 0; i < consecutiveFailures; i++ {
		d *= 2
		if d >= maxOAuthBackoff {
			return maxOAuthBackoff
		}
	}
	return d
}

// UsageManager tracks Claude usage from two sources:
//   - claudeusage.Fetch(): live, server-authoritative session/weekly
//     percentages — the same numbers Claude Code's own /usage shows.
//     Primary source when available.
//   - localusage.Scan(): local transcript token counts. Always computed
//     (useful on its own as raw token counts), and the fallback for
//     percentages/thresholds when the OAuth fetch fails for any reason
//     (no credentials, network error, the undocumented endpoint changing).
//
// Because each scan recomputes rolling session/weekly windows fresh from
// "now", token counts that age out of a window disappear on the next scan
// automatically — there's no separate "reset" step needed for the local
// counters. The OAuth source reports its own resets_at directly.
type UsageManager struct {
	config *ConfigManager

	// oauthFetch defaults to claudeusage.Fetch (set in NewUsageManager) but
	// is a field, not a direct call, so tests can stub it out. Without
	// this, any test that calls Scan() would make a real network request
	// AND shell out to macOS Keychain (backend/claudeusage.readAccessToken)
	// — slow, network-dependent, and observed to potentially block for
	// minutes on a Keychain permission prompt for the freshly-compiled
	// test binary `go test` produces each run.
	oauthFetch func() (*claudeusage.Usage, error)

	// statuslineRead defaults to claudeusage.ReadStatusline (set in
	// NewUsageManager) and is injectable for the same reason as oauthFetch:
	// so tests aren't coupled to the real home directory. Unlike oauthFetch
	// this reads a small local file, so it is called on demand rather than
	// cached behind a throttle — being always-current is the entire point.
	statuslineRead func() (*claudeusage.Usage, error)

	mu           sync.RWMutex
	session      localusage.WindowUsage
	weekly       localusage.WindowUsage
	lastScan     time.Time
	oauthUsage   *claudeusage.Usage
	oauthErr     error
	lastOAuthTry time.Time
	// oauthFailureStreak counts consecutive OAuth fetch failures, driving
	// oauthBackoff. Reset to 0 the moment a fetch succeeds.
	oauthFailureStreak int
}

// NewUsageManager creates a new usage manager. It reads the refresh
// interval from config (which varies per user) rather than a hardcoded value.
func NewUsageManager(config *ConfigManager) *UsageManager {
	return &UsageManager{
		config:         config,
		oauthFetch:     claudeusage.Fetch,
		statuslineRead: claudeusage.ReadStatusline,
	}
}

// StartFetcher runs the scan loop until ctx is cancelled.
func (um *UsageManager) StartFetcher(ctx context.Context) {
	ticker := time.NewTicker(housekeepingTick)
	defer ticker.Stop()

	um.Scan() // populate immediately on startup rather than waiting a full interval

	for {
		select {
		case <-ctx.Done():
			log.Println("Usage fetcher stopped")
			return
		case <-ticker.C:
			if time.Since(um.LastScan()) >= um.refreshInterval() {
				um.Scan()
			}
		}
	}
}

// EnsureFresh triggers a synchronous scan if the cached data is older than
// minScanInterval. Callers that need current data on demand — the gateway's
// blocking check, the status/usage API handlers — call this instead of
// relying solely on the background ticker, which only guarantees freshness
// up to the much coarser RefreshIntervalSeconds.
func (um *UsageManager) EnsureFresh() {
	if time.Since(um.LastScan()) >= minScanInterval {
		um.Scan()
	}
}

func (um *UsageManager) refreshInterval() time.Duration {
	cfg, err := um.config.LoadConfig()
	if err != nil || cfg.RefreshIntervalSeconds <= 0 {
		return defaultRefreshInterval
	}
	return time.Duration(cfg.RefreshIntervalSeconds) * time.Second
}

// Scan re-reads local transcripts and, at the slower minOAuthFetchInterval
// cadence, re-fetches live OAuth usage. Logs when a local window's total
// drops between scans — since totals only grow within a stable window, a
// drop means messages aged out (a session or weekly boundary rolled over).
func (um *UsageManager) Scan() {
	session, weekly, err := localusage.Scan(time.Now())
	if err != nil {
		log.Printf("local usage scan error: %v", err)
	} else {
		um.mu.Lock()
		prevSession, prevWeekly := um.session, um.weekly
		um.session, um.weekly = session, weekly
		um.lastScan = time.Now()
		um.mu.Unlock()

		if prevSession.TotalTokens > 0 && session.TotalTokens < prevSession.TotalTokens {
			log.Printf("session usage window rolled over: %d -> %d tokens",
				prevSession.TotalTokens, session.TotalTokens)
		}
		if prevWeekly.TotalTokens > 0 && weekly.TotalTokens < prevWeekly.TotalTokens {
			log.Printf("weekly usage window rolled over: %d -> %d tokens",
				prevWeekly.TotalTokens, weekly.TotalTokens)
		}
	}

	um.mu.RLock()
	dueForOAuth := time.Since(um.lastOAuthTry) >= oauthBackoff(um.oauthFailureStreak)
	um.mu.RUnlock()
	if !dueForOAuth {
		return
	}

	um.refreshOAuth()
}

// ForceScan is like Scan but ignores the OAuth backoff/throttle entirely —
// it always re-reads local transcripts AND always re-fetches live OAuth
// usage, regardless of minOAuthFetchInterval or how long the current
// oauthBackoff streak says to wait. This exists for the user-triggered
// "refresh usage now" action: unlike an unexpected quota reset from
// Anthropic's side (which the background Scan() loop would only notice on
// its next scheduled attempt, up to 30 minutes out during a backoff
// streak), a manual refresh is an explicit, rate-limited-by-the-handler
// request for the truth right now. A success still resets the failure
// streak and a failure still increments it — same bookkeeping as Scan(),
// so a manual check remains honest input to future automatic backoff
// rather than a side channel that bypasses it silently.
func (um *UsageManager) ForceScan() {
	session, weekly, err := localusage.Scan(time.Now())
	if err != nil {
		log.Printf("local usage scan error: %v", err)
	} else {
		um.mu.Lock()
		um.session, um.weekly = session, weekly
		um.lastScan = time.Now()
		um.mu.Unlock()
	}

	um.refreshOAuth()
}

// refreshOAuth unconditionally calls oauthFetch and records the result —
// the shared tail end of both Scan() (gated by dueForOAuth) and ForceScan()
// (never gated).
func (um *UsageManager) refreshOAuth() {
	oauthUsage, oauthErr := um.oauthFetch()
	um.mu.Lock()
	um.oauthUsage, um.oauthErr = oauthUsage, oauthErr
	um.lastOAuthTry = time.Now()
	if oauthErr != nil {
		um.oauthFailureStreak++
	} else {
		um.oauthFailureStreak = 0
	}
	streak := um.oauthFailureStreak
	um.mu.Unlock()

	if oauthErr != nil {
		log.Printf("live usage fetch failed (streak %d, next retry in %s), falling back to local token-limit estimate: %v",
			streak, oauthBackoff(streak), oauthErr)
	}
}

// Session returns the current 5-hour rolling window usage (local transcript
// token counts — always available, independent of the OAuth source).
func (um *UsageManager) Session() localusage.WindowUsage {
	um.mu.RLock()
	defer um.mu.RUnlock()
	return um.session
}

// Weekly returns the current 7-day rolling window usage (local transcript
// token counts).
func (um *UsageManager) Weekly() localusage.WindowUsage {
	um.mu.RLock()
	defer um.mu.RUnlock()
	return um.weekly
}

// OAuthUsage returns the last live-fetched usage and any error from that
// attempt. A non-nil error means "use the local token-limit fallback" —
// callers should not treat it as fatal.
func (um *UsageManager) OAuthUsage() (*claudeusage.Usage, error) {
	um.mu.RLock()
	defer um.mu.RUnlock()
	return um.oauthUsage, um.oauthErr
}

// StatuslineUsage returns the rate-limit numbers Claude Code handed to the
// statusline on its last render (see claudeusage/statusline.go). This is the
// preferred source: it costs a small local file read, is refreshed on every
// statusline render, and — unlike OAuthUsage — can never be throttled or
// rate-limited. A non-nil error means "no usable sample, fall through to
// OAuth", never fatal.
//
// Deliberately not cached behind lastOAuthTry-style throttling: the file is
// tiny and the whole reason it exists is to remove staleness, so re-reading it
// per call is the correct trade.
func (um *UsageManager) StatuslineUsage() (*claudeusage.Usage, error) {
	um.mu.RLock()
	read := um.statuslineRead
	um.mu.RUnlock()
	if read == nil {
		return nil, fmt.Errorf("statusline reader not configured")
	}
	return read()
}

// LastScan returns when the local transcripts were last re-read.
func (um *UsageManager) LastScan() time.Time {
	um.mu.RLock()
	defer um.mu.RUnlock()
	return um.lastScan
}

// percentOf returns the percentage tokens is of limit, or -1 if limit is
// unconfigured (<=0) — "unknown", never a fabricated 0%. Used only as the
// fallback when live OAuth usage isn't available.
func percentOf(tokens, limit int64) float64 {
	if limit <= 0 {
		return -1
	}
	return float64(tokens) / float64(limit) * 100
}
