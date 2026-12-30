package main

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/amarbabu/spotUsage/backend/claudeusage"
	"github.com/amarbabu/spotUsage/backend/db"
)

// TestEnsureFresh covers both sides of the freshness fix in one test
// sharing a single UsageManager/db connection deliberately: db.Init()
// caches a package-level singleton (it's only ever called once per process
// in main.go), so separate Test functions each calling db.Init() with a
// different path would silently share the first one's connection — not a
// bug this test needs to work around by fighting the singleton, just a
// reason to keep both assertions in one place instead of pretending
// they're isolated.
func TestEnsureFresh(t *testing.T) {
	database, err := db.Init(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Init failed: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	um := NewUsageManager(NewConfigManager(database))
	// Stub out the live network+Keychain call: a unit test hitting
	// api.anthropic.com and macOS Keychain is slow, network-dependent, and
	// was observed to potentially hang for minutes on a Keychain
	// permission prompt for the freshly-compiled test binary.
	um.oauthFetch = func() (*claudeusage.Usage, error) {
		return nil, errors.New("stub: no live fetch in tests")
	}

	t.Run("debounces rapid calls", func(t *testing.T) {
		// Guards the other side of the fix: EnsureFresh must not rescan on
		// literally every call either, since a tight polling loop (e.g.
		// `watch --interval 1s`) would otherwise hammer the filesystem for
		// no benefit within the same LastScan generation.
		um.Scan()
		first := um.LastScan()
		if first.IsZero() {
			t.Fatal("expected LastScan to be set after Scan()")
		}

		um.EnsureFresh()
		um.EnsureFresh()
		second := um.LastScan()

		if !second.Equal(first) {
			t.Errorf("EnsureFresh triggered a rescan within minScanInterval (%v): "+
				"LastScan changed from %v to %v", minScanInterval, first, second)
		}
	})

	t.Run("rescans once stale", func(t *testing.T) {
		// The actual fix: once cached data is older than minScanInterval,
		// EnsureFresh does trigger a fresh scan — this is what makes
		// status/the hook/the statusline see current data instead of being
		// stuck on whatever the last background tick (up to 10 minutes by
		// default) produced.
		stale := um.LastScan()

		time.Sleep(minScanInterval + 100*time.Millisecond)
		um.EnsureFresh()
		fresh := um.LastScan()

		if !fresh.After(stale) {
			t.Errorf("expected EnsureFresh to rescan after minScanInterval elapsed: "+
				"LastScan was %v, still %v after waiting", stale, fresh)
		}
	})
}

// TestScanRespectsOAuthFetchDebounce guards minOAuthFetchInterval
// specifically: repeated Scan() calls (e.g. via EnsureFresh on every
// prompt through the hook) must not call oauthFetch on every single scan —
// that would translate directly into hammering the live, undocumented,
// rate-limit-sensitive Anthropic endpoint.
func TestScanRespectsOAuthFetchDebounce(t *testing.T) {
	database, err := db.Init(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Init failed: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	um := NewUsageManager(NewConfigManager(database))
	calls := 0
	um.oauthFetch = func() (*claudeusage.Usage, error) {
		calls++
		return &claudeusage.Usage{}, nil
	}

	um.Scan()
	um.Scan()
	um.Scan()

	if calls != 1 {
		t.Errorf("oauthFetch called %d times across 3 rapid Scan() calls, want 1 "+
			"(minOAuthFetchInterval should have suppressed the other two)", calls)
	}
}

// TestForceScanBypassesOAuthFetchDebounce guards the counterpart behavior to
// TestScanRespectsOAuthFetchDebounce: the user-triggered "refresh usage now"
// action must always reach Anthropic immediately, even if a normal Scan()
// just ran and would otherwise still be inside minOAuthFetchInterval. An
// early/unexpected quota reset on Anthropic's side would otherwise sit
// undetected until the next scheduled background fetch.
func TestForceScanBypassesOAuthFetchDebounce(t *testing.T) {
	database, err := db.Init(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Init failed: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	um := NewUsageManager(NewConfigManager(database))
	calls := 0
	um.oauthFetch = func() (*claudeusage.Usage, error) {
		calls++
		return &claudeusage.Usage{}, nil
	}

	um.Scan() // sets lastOAuthTry to now, well inside minOAuthFetchInterval
	if calls != 1 {
		t.Fatalf("oauthFetch called %d times after first Scan(), want 1", calls)
	}

	um.ForceScan()
	if calls != 2 {
		t.Errorf("oauthFetch called %d times after ForceScan(), want 2 "+
			"(ForceScan must ignore minOAuthFetchInterval/backoff entirely)", calls)
	}
}

// TestOAuthBackoffGrowsOnRepeatedFailureAndResetsOnSuccess guards against a
// real, live-confirmed incident: the OAuth usage endpoint returned 429 Too
// Many Requests continuously for over an hour (see backend.log), and the
// old fixed minOAuthFetchInterval retried every 60s the entire time —
// neither backing off nor recovering any faster, and likely prolonging the
// rate limit itself. oauthBackoff must grow with consecutive failures (up
// to maxOAuthBackoff) and drop back to the base interval the moment a
// fetch succeeds.
func TestOAuthBackoffGrowsOnRepeatedFailureAndResetsOnSuccess(t *testing.T) {
	if got := oauthBackoff(0); got != minOAuthFetchInterval {
		t.Errorf("oauthBackoff(0) = %v, want base interval %v", got, minOAuthFetchInterval)
	}
	if got := oauthBackoff(1); got != 2*minOAuthFetchInterval {
		t.Errorf("oauthBackoff(1) = %v, want %v", got, 2*minOAuthFetchInterval)
	}
	if got := oauthBackoff(2); got != 4*minOAuthFetchInterval {
		t.Errorf("oauthBackoff(2) = %v, want %v", got, 4*minOAuthFetchInterval)
	}
	// A long failure streak must cap at maxOAuthBackoff, not grow unbounded.
	if got := oauthBackoff(20); got != maxOAuthBackoff {
		t.Errorf("oauthBackoff(20) = %v, want capped at %v", got, maxOAuthBackoff)
	}

	database, err := db.Init(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Init failed: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	um := NewUsageManager(NewConfigManager(database))
	failing := true
	um.oauthFetch = func() (*claudeusage.Usage, error) {
		if failing {
			return nil, errors.New("429 Too Many Requests")
		}
		return &claudeusage.Usage{}, nil
	}

	um.Scan() // failure 1: streak -> 1
	if um.oauthFailureStreak != 1 {
		t.Fatalf("after 1 failed fetch, oauthFailureStreak = %d, want 1", um.oauthFailureStreak)
	}

	// Force lastOAuthTry back so the next Scan() is due despite backoff
	// (rather than sleeping minutes in a unit test), then fail again.
	um.mu.Lock()
	um.lastOAuthTry = time.Now().Add(-oauthBackoff(um.oauthFailureStreak) - time.Second)
	um.mu.Unlock()
	um.Scan() // failure 2: streak -> 2
	if um.oauthFailureStreak != 2 {
		t.Fatalf("after 2 failed fetches, oauthFailureStreak = %d, want 2", um.oauthFailureStreak)
	}

	// Now let it succeed — streak must reset to 0, not merely stop growing.
	failing = false
	um.mu.Lock()
	um.lastOAuthTry = time.Now().Add(-oauthBackoff(um.oauthFailureStreak) - time.Second)
	um.mu.Unlock()
	um.Scan()
	if um.oauthFailureStreak != 0 {
		t.Errorf("after a successful fetch, oauthFailureStreak = %d, want reset to 0", um.oauthFailureStreak)
	}
}

// TestOAuthUsageFallsBackOnError confirms OAuthUsage() surfaces the fetch
// error rather than silently returning a zero-value Usage — GatewayManager
// (main.go resolveUsage) depends on this to know when to fall back to the
// local token-limit estimate instead of trusting a stub/empty live result.
func TestOAuthUsageFallsBackOnError(t *testing.T) {
	database, err := db.Init(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Init failed: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	um := NewUsageManager(NewConfigManager(database))
	wantErr := errors.New("no credentials")
	um.oauthFetch = func() (*claudeusage.Usage, error) { return nil, wantErr }

	um.Scan()

	usage, err := um.OAuthUsage()
	if usage != nil {
		t.Errorf("expected nil Usage on fetch error, got %+v", usage)
	}
	if err == nil {
		t.Fatal("expected OAuthUsage to surface the fetch error, got nil")
	}
}
