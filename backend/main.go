package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/amarbabu/spotUsage/backend/claudeusage"
	"github.com/amarbabu/spotUsage/backend/db"
	"github.com/amarbabu/spotUsage/backend/localusage"
	"github.com/amarbabu/spotUsage/backend/pace"
)

var (
	dbPath      = flag.String("db", "", "Path to SQLite database")
	gatewayPort = flag.Int("gateway-port", 8080, "Port for API gateway")
	apiPort     = flag.Int("api-port", 8000, "Port for REST API")
	devMode     = flag.Bool("dev", false, "Enable development mode")
)

func main() {
	flag.Parse()

	// Setup database path
	if *dbPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			log.Fatalf("Failed to get home directory: %v", err)
		}
		*dbPath = filepath.Join(home, ".spotUsage", "spotUsage.db")
	}

	// Initialize database
	database, err := db.Init(*dbPath)
	if err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}
	defer db.Close()

	log.Printf("SpotUsage Backend Starting")
	log.Printf("Database: %s", *dbPath)
	log.Printf("Gateway Port: %d", *gatewayPort)
	log.Printf("API Port: %d", *apiPort)

	// Initialize managers
	configManager := NewConfigManager(database)
	usageManager := NewUsageManager(configManager)
	gatewayManager := NewGatewayManager(configManager, usageManager)

	// Start background services
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start usage fetcher (polls at the user-configured refresh interval)
	go usageManager.StartFetcher(ctx)

	// Start REST API server
	apiServer := NewAPIServer(*apiPort, configManager, usageManager, gatewayManager)
	go apiServer.Start()

	// Start gateway proxy server
	gatewayServer := NewGatewayServer(*gatewayPort, gatewayManager, usageManager)
	go gatewayServer.Start()

	// Start cron watcher (Milestone B — optional durable path) if enabled
	cfg, _ := configManager.LoadConfig()
	if cfg != nil && cfg.CronDurableResumeEnabled {
		watcher := make(chan struct{})
		go RunCronWatcher(watcher)
	}

	// Start session watcher (automatic resume for ANY blocked session, not
	// just /cron-registered ones) if enabled — see AutoResumeSessionsEnabled's
	// doc comment (backend/types.go) for why this is a separate opt-in flag.
	if cfg != nil && cfg.AutoResumeSessionsEnabled {
		sessionWatcher := make(chan struct{})
		go RunSessionWatcher(sessionWatcher)
	}

	// Start the auto-dispatcher if enabled. Unlike the two watchers above it
	// is started unconditionally and re-checks the flag on every tick, so
	// toggling auto-dispatch takes effect without a backend restart — it is
	// the one feature a user is most likely to want to switch off in a hurry.
	dispatcher := make(chan struct{})
	go RunDispatcher(dispatcher, gatewayManager)

	// Start daily usage history snapshotter (queue item #17)
	go runDailyUsageSnapshotter(ctx, gatewayManager)
	go runRequestTraceRetention(ctx)

	log.Println("Services started successfully")
	log.Printf("API Server running on :%d", *apiPort)
	log.Printf("Gateway Proxy running on :%d", *gatewayPort)

	// Wait for interrupt signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan

	log.Println("Shutting down...")
	cancel()
	time.Sleep(1 * time.Second) // Allow goroutines to cleanup
	log.Println("Shutdown complete")
}

// GatewayManager manages gateway state and threshold enforcement
type GatewayManager struct {
	config *ConfigManager
	usage  *UsageManager
	state  *GatewayStatus

	// blockedSinceMu guards blockedSince — read/written from blockStatus(),
	// which runs concurrently on every proxied request (gateway.go) and
	// every status poll (api.go), unlike the rest of GatewayManager's
	// fields which aren't guarded (pre-existing, not addressed here —
	// out of scope for this change, but this new field shouldn't add a
	// fresh data race on top of that).
	// paceMu guards the sample rings below, which are appended from
	// GetStatus — called concurrently from every status poll and every
	// proxied request's blocking check.
	paceMu         sync.Mutex
	sessionSamples []pace.Sample
	weeklySamples  []pace.Sample

	blockedSinceMu sync.Mutex
	// blockedSince is nil while not blocked; set the moment a block
	// begins, cleared the moment it ends. Used to scope
	// GatewayStatus.QueuedRequestCount to "attempts blocked during the
	// *current* streak" rather than an ever-growing lifetime total.
	blockedSince *time.Time
}

// NewGatewayManager creates a new gateway manager
func NewGatewayManager(config *ConfigManager, usage *UsageManager) *GatewayManager {
	return &GatewayManager{
		config: config,
		usage:  usage,
		state: &GatewayStatus{
			IsRunning: true,
		},
	}
}

// effectiveUsage resolves session/weekly percentages, resume times, and
// next-expiry times from whichever source is available. Centralized in
// resolveUsage so IsBlocked() and GetStatus() can't drift into using
// different sources or disagreeing on which axis is over threshold.
type effectiveUsage struct {
	source                              string // "live" or "estimated" — see GatewayStatus.UsageSource
	sessionPercent, weeklyPercent       float64
	sessionResumeAt, weeklyResumeAt     *time.Time
	sessionNextExpiry, weeklyNextExpiry *time.Time
}

// resolveUsage picks the best available usage source, in descending order of
// freshness and reliability:
//
//  1. "statusline" — the rate_limits payload Claude Code hands its own
//     statusline on every render (claudeusage/statusline.go). Authoritative,
//     costs one small local file read, and can never be rate-limited.
//  2. "live" — the undocumented OAuth usage endpoint (claudeusage/oauth.go).
//     Equally authoritative but throttled to 300s and backing off to 30
//     minutes after a 429 streak, so it can lag badly.
//  3. "estimated" — the local transcript token-sum approximation
//     (backend/localusage), used only when neither of the above is available.
//
// The statusline source was added after a live report of the tray showing 12%
// while Claude Code's own statusline showed 23%: source 2 was the primary and
// had backed off. Sources 1 and 2 produce identical numbers when both are
// fresh (verified: 48%/66% vs 48%/67%), so this ordering changes staleness,
// not correctness.
func (gm *GatewayManager) resolveUsage(cfg *Config) effectiveUsage {
	if sl, err := gm.usage.StatuslineUsage(); err == nil && sl != nil {
		return usageFrom("statusline", sl, cfg)
	}
	if oauth, err := gm.usage.OAuthUsage(); err == nil && oauth != nil {
		return usageFrom("live", oauth, cfg)
	}

	session, weekly := gm.usage.Session(), gm.usage.Weekly()
	return effectiveUsage{
		source:            "estimated",
		sessionPercent:    percentOf(session.TotalTokens, cfg.SessionTokenLimit),
		weeklyPercent:     percentOf(weekly.TotalTokens, cfg.WeeklyTokenLimit),
		sessionResumeAt:   resumeAtPtr(session, localusage.SessionWindow, cfg.SessionTokenLimit, cfg.SessionThresholdPercentage),
		weeklyResumeAt:    resumeAtPtr(weekly, localusage.WeeklyWindow, cfg.WeeklyTokenLimit, cfg.WeeklyThresholdPercentage),
		sessionNextExpiry: nextExpiryPtr(session, localusage.SessionWindow),
		weeklyNextExpiry:  nextExpiryPtr(weekly, localusage.WeeklyWindow),
	}
}

// paceSampleRetention bounds how much history the burn-rate rings hold. Two
// hours is long enough to smooth out short bursts within a 5-hour window while
// staying short enough that the rate reflects what the user is doing *now*
// rather than what they did earlier in the window.
const paceSampleRetention = 2 * time.Hour

// recordPace appends the current observation to each axis's ring and returns
// the freshly computed pace for both.
func (gm *GatewayManager) recordPace(eu effectiveUsage, cfg *Config, now time.Time) (*pace.Pace, *pace.Pace) {
	gm.paceMu.Lock()
	defer gm.paceMu.Unlock()

	if eu.sessionNextExpiry != nil {
		gm.sessionSamples = appendSample(gm.sessionSamples, pace.Sample{
			At: now, Percent: eu.sessionPercent, ResetsAt: *eu.sessionNextExpiry,
		}, now)
	}
	if eu.weeklyNextExpiry != nil {
		gm.weeklySamples = appendSample(gm.weeklySamples, pace.Sample{
			At: now, Percent: eu.weeklyPercent, ResetsAt: *eu.weeklyNextExpiry,
		}, now)
	}

	sessionPace := pace.Compute(gm.sessionSamples, now, cfg.SessionThresholdPercentage)
	weeklyPace := pace.Compute(gm.weeklySamples, now, cfg.WeeklyThresholdPercentage)
	return &sessionPace, &weeklyPace
}

// appendSample adds s and drops anything older than paceSampleRetention.
func appendSample(ring []pace.Sample, s pace.Sample, now time.Time) []pace.Sample {
	ring = append(ring, s)
	cutoff := now.Add(-paceSampleRetention)
	firstKept := 0
	for firstKept < len(ring) && ring[firstKept].At.Before(cutoff) {
		firstKept++
	}
	if firstKept == 0 {
		return ring
	}
	// Copy down rather than reslicing so the backing array doesn't grow
	// without bound across the process's lifetime.
	kept := make([]pace.Sample, len(ring)-firstKept)
	copy(kept, ring[firstKept:])
	return kept
}

// usageFrom converts an authoritative claudeusage.Usage (from either the
// statusline sample or the OAuth endpoint — both normalize to the same shape)
// into an effectiveUsage, marking each axis for resume only when it is at or
// over its configured threshold.
func usageFrom(source string, u *claudeusage.Usage, cfg *Config) effectiveUsage {
	sessionResetsAt, weeklyResetsAt := u.Session.ResetsAt, u.Weekly.ResetsAt
	eu := effectiveUsage{
		source:            source,
		sessionPercent:    u.Session.UtilizationPercent,
		weeklyPercent:     u.Weekly.UtilizationPercent,
		sessionNextExpiry: &sessionResetsAt,
		weeklyNextExpiry:  &weeklyResetsAt,
	}
	if u.Session.UtilizationPercent >= cfg.SessionThresholdPercentage {
		eu.sessionResumeAt = &sessionResetsAt
	}
	if u.Weekly.UtilizationPercent >= cfg.WeeklyThresholdPercentage {
		eu.weeklyResumeAt = &weeklyResetsAt
	}
	return eu
}

// BlockReason describes whether the gateway is currently blocked and, if
// so, when it's expected to resume — the gateway proxy uses ResumeAt to
// set a Retry-After header instead of returning a bare 429.
type BlockReason struct {
	Blocked bool
	// ResumeAt is nil when not blocked, OR when blocked but the resume
	// time couldn't be estimated (see EstimateResumeTime's own edge-case
	// fallback) — in that case we deliberately don't guess a number for
	// Retry-After either, consistent with never fabricating what we don't know.
	ResumeAt *time.Time
	// Axis is "session", "weekly", or "both" — which threshold(s) actually
	// triggered the block, empty when Blocked is false. Used for the
	// blocked-request audit log (db.LogBlockedRequest, queue item #18).
	Axis string
}

// blockStatus is the shared logic behind IsBlocked() and the gateway's
// Retry-After header, computed once so the two can never disagree on
// whether — or why — a request should be blocked.
func (gm *GatewayManager) blockStatus() BlockReason {
	gm.usage.EnsureFresh()

	cfg, err := gm.config.LoadConfig()
	if err != nil {
		return BlockReason{}
	}

	eu := gm.resolveUsage(cfg)
	// A negative percent (the local estimate's "unknown, no limit
	// configured" sentinel) can never trigger a block — we won't enforce
	// a threshold we can't actually measure.
	sessionBlocked := cfg.SessionThresholdEnabled && eu.sessionPercent >= 0 && eu.sessionPercent >= cfg.SessionThresholdPercentage
	weeklyBlocked := cfg.WeeklyThresholdEnabled && eu.weeklyPercent >= 0 && eu.weeklyPercent >= cfg.WeeklyThresholdPercentage
	if !sessionBlocked && !weeklyBlocked {
		gm.clearBlockedSince()
		return BlockReason{}
	}

	axis := "session"
	switch {
	case sessionBlocked && weeklyBlocked:
		axis = "both"
	case weeklyBlocked:
		axis = "weekly"
	}

	// Resume only once every blocking axis clears — use the LATEST resume
	// estimate among the axes actually blocking, not the earliest. If any
	// blocking axis has no estimate available, don't report one at all
	// (a partial/optimistic number would be misleading).
	var resumeAt *time.Time
	known := true
	for _, blocking := range []struct {
		blocked  bool
		resumeAt *time.Time
	}{
		{sessionBlocked, eu.sessionResumeAt},
		{weeklyBlocked, eu.weeklyResumeAt},
	} {
		if !blocking.blocked {
			continue
		}
		if blocking.resumeAt == nil {
			known = false
			continue
		}
		if resumeAt == nil || blocking.resumeAt.After(*resumeAt) {
			resumeAt = blocking.resumeAt
		}
	}
	if !known {
		resumeAt = nil
	}

	gm.markBlockedSince()
	return BlockReason{Blocked: true, ResumeAt: resumeAt, Axis: axis}
}

// markBlockedSince records when the current blocked streak began, the
// first time blockStatus() observes a block — a no-op on every subsequent
// call while still blocked, so the streak's start time doesn't keep
// resetting on each request.
func (gm *GatewayManager) markBlockedSince() {
	gm.blockedSinceMu.Lock()
	defer gm.blockedSinceMu.Unlock()
	if gm.blockedSince == nil {
		now := time.Now()
		gm.blockedSince = &now
	}
}

// clearBlockedSince resets the blocked-streak tracker once usage drops
// back under threshold.
func (gm *GatewayManager) clearBlockedSince() {
	gm.blockedSinceMu.Lock()
	defer gm.blockedSinceMu.Unlock()
	gm.blockedSince = nil
}

// getBlockedSince returns the current streak's start time, or nil if not
// currently blocked.
func (gm *GatewayManager) getBlockedSince() *time.Time {
	gm.blockedSinceMu.Lock()
	defer gm.blockedSinceMu.Unlock()
	return gm.blockedSince
}

// IsBlocked returns true if gateway should block requests: either the
// session or the weekly usage has crossed its configured threshold.
func (gm *GatewayManager) IsBlocked() bool {
	return gm.blockStatus().Blocked
}

// GetStatus returns current gateway status
func (gm *GatewayManager) GetStatus() *GatewayStatus {
	gm.usage.EnsureFresh()

	cfg, _ := gm.config.LoadConfig()
	eu := gm.resolveUsage(cfg)

	gm.state.UsageSource = eu.source

	// Surface OAuth errors to the frontend as a clear, actionable message
	// instead of silently using the estimate.
	//
	// OAuthReauthRequired separates the one failure the user can actually do
	// something about from the many they can't. Before credentials.go gained
	// token renewal, every live-usage failure rendered as "run claude auth
	// login" — advice that was wrong for the most common case by far (an
	// access token that had simply aged out while Claude Code was idle) and
	// alarming for transient ones like a 429. Renewal now handles the former
	// silently, so a bare error here means "degraded, using the estimate",
	// and only ErrReauthRequired means "you must log in again".
	//
	// Suppressed entirely while the statusline source is live: in that mode
	// the OAuth endpoint is not a data path we depend on, so surfacing "run
	// claude auth login" for a token that nothing is reading would be a
	// false alarm about a degradation the user cannot observe and does not
	// have. Only when we've actually fallen back does its health matter.
	_, oauthErr := gm.usage.OAuthUsage()
	if oauthErr != nil && eu.source != "statusline" {
		gm.state.OAuthError = oauthErr.Error()
		gm.state.OAuthReauthRequired = errors.Is(oauthErr, claudeusage.ErrReauthRequired)
	} else {
		gm.state.OAuthError = ""
		gm.state.OAuthReauthRequired = false
	}

	gm.state.SessionTokensUsed = gm.usage.Session().TotalTokens
	gm.state.SessionUsagePercent = eu.sessionPercent
	gm.state.SessionThresholdPercentage = cfg.SessionThresholdPercentage
	gm.state.SessionResumeAt = eu.sessionResumeAt
	gm.state.SessionNextExpiry = eu.sessionNextExpiry
	gm.state.WeeklyTokensUsed = gm.usage.Weekly().TotalTokens
	gm.state.WeeklyUsagePercent = eu.weeklyPercent
	gm.state.WeeklyThresholdPercentage = cfg.WeeklyThresholdPercentage
	gm.state.WeeklyResumeAt = eu.weeklyResumeAt
	gm.state.WeeklyNextExpiry = eu.weeklyNextExpiry
	gm.state.LastScan = gm.usage.LastScan()
	gm.state.IsBlocked = gm.IsBlocked()

	// Pace is computed only from authoritative sources. The local estimate
	// is calibrated against a user-supplied token limit, so its percentage
	// can move for reasons unrelated to actual consumption — deriving a burn
	// rate and a forecast from it would dress a guess up as a measurement.
	if eu.source != "estimated" {
		sessionPace, weeklyPace := gm.recordPace(eu, cfg, time.Now())
		gm.state.SessionPace, gm.state.WeeklyPace = sessionPace, weeklyPace
	} else {
		gm.state.SessionPace, gm.state.WeeklyPace = nil, nil
	}

	gm.state.QueuedRequestCount = 0
	if since := gm.getBlockedSince(); since != nil {
		if count, err := db.CountBlockedRequestsSince(*since); err == nil {
			gm.state.QueuedRequestCount = count
		}
	}

	return gm.state
}

// dailyUsageSnapshotInterval controls how often the day's row in
// daily_usage gets refreshed. An upsert keyed by date (see
// db.SaveDailyUsage), so this only affects how granular the "usage over
// the day" history is, not correctness — 5 minutes is frequent enough to
// see real trend shape without writing to SQLite constantly.
const dailyUsageSnapshotInterval = 5 * time.Minute

// runDailyUsageSnapshotter persists periodic GatewayStatus snapshots to
// daily_usage (queue item #17 — the table and its CRUD existed since an
// earlier session but nothing ever called them). Snapshots the resolved
// percentages GetStatus() already computes, not raw local tokens, so
// history matches whatever the tray/webui showed the user at that moment.
func runDailyUsageSnapshotter(ctx context.Context, gm *GatewayManager) {
	snapshot := func() {
		status := gm.GetStatus()
		today := time.Now().UTC().Format("2006-01-02")
		if err := db.SaveDailyUsage(today,
			status.SessionUsagePercent, status.SessionTokensUsed,
			status.WeeklyUsagePercent, status.WeeklyTokensUsed,
			0, // requests_count: not tracked per-request yet (see queue item #18)
		); err != nil {
			log.Printf("daily usage snapshot: failed to save: %v", err)
		}
	}

	snapshot() // one immediately, rather than waiting a full interval on startup

	ticker := time.NewTicker(dailyUsageSnapshotInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			snapshot()
		}
	}
}

// requestTraceRetentionDays bounds how long request_log rows are kept —
// this is a passive, always-on trace (see schema.sql's doc comment), so
// unlike opt-in features it needs its own cleanup rather than a config
// toggle to bound growth.
const requestTraceRetentionDays = 30

// requestTraceRetentionInterval is how often the purge runs — daily is
// plenty for a 30-day retention window; no need for finer granularity.
const requestTraceRetentionInterval = 24 * time.Hour

// runRequestTraceRetention periodically purges request_log rows older than
// requestTraceRetentionDays (G-B1). Mirrors runDailyUsageSnapshotter's
// ticker/select structure.
func runRequestTraceRetention(ctx context.Context) {
	purge := func() {
		cutoff := time.Now().Add(-requestTraceRetentionDays * 24 * time.Hour)
		if err := db.PurgeRequestTracesOlderThan(cutoff); err != nil {
			log.Printf("request trace retention: failed to purge: %v", err)
		}
	}

	purge()

	ticker := time.NewTicker(requestTraceRetentionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			purge()
		}
	}
}

// resumeAtPtr wraps localusage.EstimateResumeTime as a *time.Time for
// GatewayStatus's omitempty JSON fields — nil (omitted) rather than a
// zero-value time when there's nothing to estimate.
func resumeAtPtr(window localusage.WindowUsage, windowDuration time.Duration, limitTokens int64, thresholdPercent float64) *time.Time {
	t, ok := localusage.EstimateResumeTime(window, windowDuration, limitTokens, thresholdPercent)
	if !ok {
		return nil
	}
	return &t
}

// nextExpiryPtr wraps localusage.NextExpiry as a *time.Time, nil (omitted
// from JSON) when there's no usage yet to expire.
func nextExpiryPtr(window localusage.WindowUsage, windowDuration time.Duration) *time.Time {
	t, ok := localusage.NextExpiry(window, windowDuration)
	if !ok {
		return nil
	}
	return &t
}

// Start resumes accepting requests
func (gm *GatewayManager) Start() {
	gm.state.IsRunning = true
	log.Println("Gateway started")
}

// Stop pauses accepting requests
func (gm *GatewayManager) Stop() {
	gm.state.IsRunning = false
	log.Println("Gateway stopped")
}
