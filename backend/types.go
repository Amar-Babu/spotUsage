package main

import (
	"time"

	"github.com/amarbabu/spotUsage/backend/pace"
)

// Config represents the application configuration.
//
// Session and weekly are tracked separately because that's how Claude's own
// subscription limits work: a rolling 5-hour session window and a rolling
// 7-day weekly window, each with its own cap. Token limits are left at 0
// (unconfigured) by default because Anthropic doesn't publish exact
// per-plan limits — the user sets them from what they observe in Claude
// Code's own /status, and until they do, percentages report as unknown
// rather than a fabricated number.
type Config struct {
	SessionThresholdPercentage float64           `json:"session_threshold_percentage"`
	SessionTokenLimit          int64             `json:"session_token_limit"`
	WeeklyThresholdPercentage  float64           `json:"weekly_threshold_percentage"`
	WeeklyTokenLimit           int64             `json:"weekly_token_limit"`
	RefreshIntervalSeconds     int               `json:"refresh_interval_seconds"`
	GatewayEnabled             bool              `json:"gateway_enabled"`
	GatewayPort                int               `json:"gateway_port"`
	APIPort                    int               `json:"api_port"`
	ModelMappings              map[string]string `json:"model_mappings"`
	NotificationFreq           int               `json:"notification_freq"` // in percentage
	CronDurableResumeEnabled   bool              `json:"cron_durable_resume_enabled"`
	// GatewayAuthRequired gates whether the gateway proxy (backend/gateway.go)
	// demands a valid X-SpotUsage-Gateway-Token JWT (see backend/auth.go)
	// before forwarding a request. Defaults false: loopback-only binding
	// (backend/loopback.go) is the baseline trust boundary, and Claude Code
	// CLI's ANTHROPIC_API_BASE_URL mechanism has no documented way to inject
	// a custom header, so turning this on unconditionally would silently
	// break the primary "point any agent at the gateway" flow this whole
	// project exists for. Opt-in via `spotusage config set
	// --gateway-auth-required=true` for anyone who wants the extra layer
	// and controls tooling (curl, custom SDK) that can send the header.
	GatewayAuthRequired bool `json:"gateway_auth_required"`
	// MaxActiveGatewayTokens caps how many non-revoked, non-expired gateway
	// tokens (db.GatewayToken) can exist at once. 0 = unconfigured/unlimited
	// — same "0 means don't enforce" convention SessionTokenLimit/
	// WeeklyTokenLimit already use (see this struct's doc comment). Only
	// meaningful once GatewayAuthRequired is on; minting is unrestricted
	// while auth itself is off.
	MaxActiveGatewayTokens int `json:"max_active_gateway_tokens"`
	// AutoResumeSessionsEnabled gates backend/session_watcher.go: when true,
	// ANY Claude Code session blocked by the UserPromptSubmit hook (not just
	// ones explicitly registered via /cron) gets automatically resumed once
	// its usage threshold resets — no manual `/cron` setup, no user typing
	// anything to continue. Defaults false, same safety-conscious default as
	// CronDurableResumeEnabled, and deliberately a SEPARATE flag from it:
	// this has a meaningfully bigger blast radius (arbitrary unattended tool
	// execution in whatever any session was mid-task on, not just sessions a
	// user deliberately registered) — a user should be able to want one
	// without the other. Opt in via
	// `spotusage config set --auto-resume-sessions=true`.
	AutoResumeSessionsEnabled bool `json:"auto_resume_sessions_enabled"`

	// AutoDispatchEnabled gates backend/dispatcher.go: when true, a queued
	// cron job is started automatically as soon as there is quota headroom
	// to run it.
	//
	// Default false, and deliberately so. Auto-*resuming* continues work the
	// user explicitly started; auto-*starting* spawns an agent that spends
	// quota and edits a working tree with nobody present. That is a larger
	// grant of autonomy than the rest of this app assumes, so it is opt-in
	// rather than something a user discovers after the fact.
	AutoDispatchEnabled bool `json:"auto_dispatch_enabled"`

	// AutoDispatchMinHeadroom is how many percentage points must remain below
	// BOTH thresholds before auto-dispatch will start a job. Prevents kicking
	// off work that would immediately trip the gateway and strand a job
	// mid-edit — a job that can't finish is worse than one that never began.
	AutoDispatchMinHeadroom float64 `json:"auto_dispatch_min_headroom"`
	// SessionThresholdEnabled / WeeklyThresholdEnabled gate whether
	// blockStatus() (backend/main.go) enforces that axis's threshold at
	// all. Default true (existing behavior unchanged). Added because a
	// threshold set to 100% is still a real ceiling the instant usage
	// reports exactly 100 — live-observed that Claude Code itself
	// sometimes keeps responding past that point, so a hard block at
	// precisely 100% can be wrong. Turning an axis off here means it can
	// never block or contribute to a resume estimate, independent of
	// whatever percentage is configured.
	SessionThresholdEnabled bool `json:"session_threshold_enabled"`
	WeeklyThresholdEnabled  bool `json:"weekly_threshold_enabled"`

	// Providers configures additional upstream LLM providers the gateway can
	// route to, keyed by a short provider ID (e.g. "openai-prod"). An
	// implicit "anthropic" provider always exists even when this map is
	// empty — see ProviderRouter. Persisted as JSON, same pattern as
	// ModelMappings.
	Providers map[string]ProviderConfig `json:"providers"`
	// ModelRoutes maps an exposed model name to a specific provider + that
	// provider's own model identifier. Takes precedence over the legacy
	// ModelMappings (which implicitly routes to "anthropic") — see
	// ProviderRouter.Route's three-tier fallback.
	ModelRoutes map[string]ModelRoute `json:"model_routes"`

	// GatewayMaxRetries is how many additional attempts a proxied request
	// gets against the same provider after a transient failure (network
	// error or 5xx) before giving up or falling over to a route's
	// FallbackProvider (see ModelRoute). 0 disables retrying. See
	// backend/loadbalancer.go's resilientRoundTripper.
	GatewayMaxRetries int `json:"gateway_max_retries"`
	// CircuitBreakerFailureThreshold is how many consecutive failures
	// against a provider open its circuit breaker (fail-fast, no further
	// upstream calls until CircuitBreakerCooldownSeconds elapses).
	CircuitBreakerFailureThreshold int `json:"circuit_breaker_failure_threshold"`
	// CircuitBreakerCooldownSeconds is how long an open circuit stays open
	// before allowing one trial ("half-open") request.
	CircuitBreakerCooldownSeconds int `json:"circuit_breaker_cooldown_seconds"`

	// CacheEnabled gates backend/cache.go: when true, identical (or, with
	// CacheSemanticEnabled, sufficiently similar) requests are served from
	// an in-memory cache instead of hitting the upstream provider again.
	// Default false — caching changes response freshness semantics (a
	// cached response wasn't actually generated for this exact request),
	// which should be an explicit opt-in, not a surprise.
	CacheEnabled bool `json:"cache_enabled"`
	// CacheTTLSeconds is how long a cached response stays eligible to be
	// served before it's purged.
	CacheTTLSeconds int `json:"cache_ttl_seconds"`
	// CacheSemanticEnabled additionally enables similarity-based cache
	// hits (see backend/cache.go's hashingVector) beyond byte-exact
	// matches. Off by default even when CacheEnabled is on: a false-
	// positive semantic match returns a response to a *different* prompt,
	// which is a much bigger correctness risk than exact-match caching.
	CacheSemanticEnabled bool `json:"cache_semantic_enabled"`
	// CacheSemanticThreshold is the minimum cosine similarity (0-1) for a
	// semantic cache hit.
	CacheSemanticThreshold float64 `json:"cache_semantic_threshold"`

	// DailyBudgetUSD caps how much provider spend (see provider_usage,
	// G-A4 — only providers with Pricing configured contribute a nonzero
	// cost) is allowed within a rolling 24h window. 0 = unconfigured/no
	// budget, same "0 means don't enforce" convention as
	// SessionTokenLimit/MaxActiveGatewayTokens. Checked in
	// blockStatus()-adjacent logic in gateway.go, not blockStatus() itself
	// — a budget overrun is a cost concern, not a subscription-quota
	// concern, and the two should be able to be configured/reasoned about
	// independently.
	DailyBudgetUSD float64 `json:"daily_budget_usd"`
	// DailyBudgetEnforcement is "warn" (default, log only) or "block"
	// (reject new requests with 402 once the budget is exceeded, same
	// spirit as the 429 threshold block but for $ spend instead of
	// subscription quota). Defaults to "warn" — turning a config mistake
	// (e.g. a decimal-point typo in DailyBudgetUSD) into an outage would be
	// a worse failure mode than the alert it's meant to prevent.
	DailyBudgetEnforcement string `json:"daily_budget_enforcement"`

	// RateLimitPerProviderRPM / RateLimitPerModelRPM cap requests per
	// minute, keyed by provider ID / exposed model name respectively. A
	// key absent from the map (or a value <= 0) means unlimited —
	// unconfigured by default, same convention as every other numeric
	// "0/absent means don't enforce" field in this struct. Checked via
	// backend/ratelimit.go's RateLimiter, independent of (and in addition
	// to) the subscription-quota threshold blocking blockStatus() already
	// does and the failure-driven circuit breakers in loadbalancer.go —
	// this caps request *rate*, not spend or subscription usage.
	RateLimitPerProviderRPM map[string]int `json:"rate_limit_per_provider_rpm"`
	RateLimitPerModelRPM    map[string]int `json:"rate_limit_per_model_rpm"`

	// MultiTenancyEnabled is a foundation-only flag (G-C1): the
	// org/team/user schema and DB layer exist (see backend/db/tenancy.go),
	// but no endpoint enforces org/team scoping or requires auth yet — that
	// arrives with RBAC (G-C2) and auth middleware, later Tier C work. This
	// flag exists now so those follow-ups have a documented gate to check
	// rather than needing to invent one retroactively; it currently has no
	// effect. Default false.
	MultiTenancyEnabled bool `json:"multi_tenancy_enabled"`

	LastUpdated time.Time `json:"last_updated"`
}

// UsageData represents daily usage information
type UsageData struct {
	Date           string    `json:"date"`
	PercentageUsed float64   `json:"percentage_used"`
	TokensUsed     int64     `json:"tokens_used"`
	RequestCount   int       `json:"request_count"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// ThresholdEvent represents a threshold crossing event
type ThresholdEvent struct {
	ID                  int       `json:"id"`
	ThresholdPercentage int       `json:"threshold_percentage"`
	TriggeredAt         time.Time `json:"triggered_at"`
	GatewayPaused       bool      `json:"gateway_paused"`
}

// GatewayStatus represents the current state of the gateway.
//
// SessionUsagePercent / WeeklyUsagePercent come from one of two sources,
// reported in UsageSource ("live" or "estimated"):
//   - "live": Anthropic's own server-reported percentage (backend/claudeusage) —
//     the same number Claude Code's own /usage shows. Used whenever available.
//   - "estimated": local token-limit-based approximation (backend/localusage),
//     used only when the live fetch fails. -1 in this mode means the
//     corresponding token limit hasn't been configured (Config) — "unknown",
//     not "0%".
//
// SessionResumeAt / WeeklyResumeAt are nil unless that axis is currently
// over threshold. In "live" mode these are Anthropic's own resets_at,
// exact. In "estimated" mode they're localusage.EstimateResumeTime's
// optimistic guess (assumes zero further usage). SessionNextExpiry /
// WeeklyNextExpiry are the same values independent of whether currently
// blocked — "when does this window's usage next change."
type GatewayStatus struct {
	IsRunning   bool   `json:"is_running"`
	IsBlocked   bool   `json:"is_blocked"`
	UsageSource string `json:"usage_source"`
	// OAuthError is set to a non-empty string when the live usage fetch fails
	// (e.g., 401 Unauthorized due to invalid/expired credentials). The frontend
	// should display this as a clear, actionable error message rather than
	// silently falling back to the estimate. Empty string means no error.
	OAuthError string `json:"oauth_error,omitempty"`
	// OAuthReauthRequired distinguishes "the user must log in again" from
	// the far more common "live usage is temporarily unavailable, the local
	// estimate is in use". Only the former warrants telling them to re-auth.
	OAuthReauthRequired        bool       `json:"oauth_reauth_required,omitempty"`
	SessionTokensUsed          int64      `json:"session_tokens_used"`
	SessionUsagePercent        float64    `json:"session_usage_percent"`
	SessionThresholdPercentage float64    `json:"session_threshold_percentage"`
	SessionResumeAt            *time.Time `json:"session_resume_at,omitempty"`
	SessionNextExpiry          *time.Time `json:"session_next_expiry,omitempty"`
	WeeklyTokensUsed           int64      `json:"weekly_tokens_used"`
	WeeklyUsagePercent         float64    `json:"weekly_usage_percent"`
	WeeklyThresholdPercentage  float64    `json:"weekly_threshold_percentage"`
	WeeklyResumeAt             *time.Time `json:"weekly_resume_at,omitempty"`
	WeeklyNextExpiry           *time.Time `json:"weekly_next_expiry,omitempty"`
	LastScan                   time.Time  `json:"last_scan"`
	// QueuedRequestCount counts requests the gateway has rejected (429)
	// during the *current* blocked streak — not a literal queue (a
	// rejected request's HTTP connection is already closed, there's
	// nothing to resume). 0 whenever IsBlocked is false. See
	// GatewayManager.blockedSince and db.CountBlockedRequestsSince.
	QueuedRequestCount int `json:"queued_request_count"`
	// SessionPace / WeeklyPace carry burn rate, depletion forecast, and
	// under-use guidance for each axis (see backend/pace). Nil until enough
	// same-window samples have accumulated to say anything — deliberately
	// omitted rather than zero-valued, so the UI can't render a fabricated
	// "0 points/hour" as if it were measured.
	SessionPace *pace.Pace `json:"session_pace,omitempty"`
	WeeklyPace  *pace.Pace `json:"weekly_pace,omitempty"`
}

// CredentialsStore represents stored credentials (for local Keychain integration)
type CredentialsStore struct {
	APIKey        string
	AccountID     string
	LastValidated time.Time
}

// Note: CronJob and CronTask are defined in backend/db/db.go with JSON tags.
// They're used by both the database layer and API handlers.
