package apiclient

import "time"

// Config mirrors backend.Config (backend/types.go) — the two must stay in
// sync since there's no shared import between the two `main` packages.
type Config struct {
	SessionThresholdPercentage     float64                   `json:"session_threshold_percentage"`
	SessionTokenLimit              int64                     `json:"session_token_limit"`
	WeeklyThresholdPercentage      float64                   `json:"weekly_threshold_percentage"`
	WeeklyTokenLimit               int64                     `json:"weekly_token_limit"`
	RefreshIntervalSeconds         int                       `json:"refresh_interval_seconds"`
	GatewayEnabled                 bool                      `json:"gateway_enabled"`
	GatewayPort                    int                       `json:"gateway_port"`
	APIPort                        int                       `json:"api_port"`
	ModelMappings                  map[string]string         `json:"model_mappings"`
	NotificationFreq               int                       `json:"notification_freq"`
	CronDurableResumeEnabled       bool                      `json:"cron_durable_resume_enabled"`
	GatewayAuthRequired            bool                      `json:"gateway_auth_required"`
	MaxActiveGatewayTokens         int                       `json:"max_active_gateway_tokens"`
	AutoResumeSessionsEnabled      bool                      `json:"auto_resume_sessions_enabled"`
	AutoDispatchEnabled            bool                      `json:"auto_dispatch_enabled"`
	AutoDispatchMinHeadroom        float64                   `json:"auto_dispatch_min_headroom"`
	SessionThresholdEnabled        bool                      `json:"session_threshold_enabled"`
	WeeklyThresholdEnabled         bool                      `json:"weekly_threshold_enabled"`
	Providers                      map[string]ProviderConfig `json:"providers"`
	ModelRoutes                    map[string]ModelRoute     `json:"model_routes"`
	GatewayMaxRetries              int                       `json:"gateway_max_retries"`
	CircuitBreakerFailureThreshold int                       `json:"circuit_breaker_failure_threshold"`
	CircuitBreakerCooldownSeconds  int                       `json:"circuit_breaker_cooldown_seconds"`
	CacheEnabled                   bool                      `json:"cache_enabled"`
	CacheTTLSeconds                int                       `json:"cache_ttl_seconds"`
	CacheSemanticEnabled           bool                      `json:"cache_semantic_enabled"`
	CacheSemanticThreshold         float64                   `json:"cache_semantic_threshold"`
	DailyBudgetUSD                 float64                   `json:"daily_budget_usd"`
	DailyBudgetEnforcement         string                    `json:"daily_budget_enforcement"`
	RateLimitPerProviderRPM        map[string]int            `json:"rate_limit_per_provider_rpm"`
	RateLimitPerModelRPM           map[string]int            `json:"rate_limit_per_model_rpm"`
	LastUpdated                    time.Time                 `json:"last_updated"`
}

// ProviderConfig mirrors backend.ProviderConfig (backend/providers.go).
type ProviderConfig struct {
	Type      string           `json:"type"`
	BaseURL   string           `json:"base_url,omitempty"`
	APIKeyEnv string           `json:"api_key_env,omitempty"`
	Pricing   *ProviderPricing `json:"pricing,omitempty"`
}

// ProviderPricing mirrors backend.ProviderPricing (backend/providers.go).
type ProviderPricing struct {
	InputPerMillionUSD  float64 `json:"input_per_million_usd"`
	OutputPerMillionUSD float64 `json:"output_per_million_usd"`
}

// ModelRoute mirrors backend.ModelRoute (backend/providers.go).
type ModelRoute struct {
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	FallbackProvider string `json:"fallback_provider,omitempty"`
}

// GatewayStatus mirrors backend.GatewayStatus. UsageSource is "live"
// (Anthropic's own server-reported percentage — same numbers Claude Code's
// /usage shows) or "estimated" (local token-limit approximation, used only
// when the live fetch fails). A *UsagePercent of -1 only occurs in
// "estimated" mode and means the corresponding token limit hasn't been
// configured — "unknown", not "0%". *ResumeAt is nil unless that axis is
// currently over threshold; in "live" mode it's Anthropic's own exact
// reset time, in "estimated" mode it's an optimistic guess (see
// backend/localusage.EstimateResumeTime) that assumes no further usage.
type GatewayStatus struct {
	IsRunning                  bool       `json:"is_running"`
	IsBlocked                  bool       `json:"is_blocked"`
	UsageSource                string     `json:"usage_source"`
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
	QueuedRequestCount         int        `json:"queued_request_count"`
}

// ConfigUpdateRequest mirrors the anonymous struct handleUpdateConfig
// decodes in backend/api.go. Every field is optional (zero value = "leave
// unchanged" on the backend side).
//
// ModelMappings deliberately has no `omitempty`: unlike the scalar fields,
// "leave unchanged" and "set to empty" are both real states a caller needs
// to express (removing the last mapping legitimately produces a non-nil,
// zero-length map). `omitempty` treats a zero-length map the same as nil
// and drops it from the JSON body, which would silently fail to clear it —
// the backend's own nil-check (backend/api.go handleUpdateConfig) is what
// distinguishes "field absent" (nil after decode) from "explicitly empty"
// ({} after decode), so the wire format has to actually carry that
// distinction rather than optimizing it away.
//
// Boolean fields (e.g. CronDurableResumeEnabled) are only updated when
// explicitly provided by the caller — the CLI sets them as part of the
// request only when the flag is passed.
type ConfigUpdateRequest struct {
	SessionThresholdPercentage float64           `json:"session_threshold_percentage,omitempty"`
	SessionTokenLimit          int64             `json:"session_token_limit,omitempty"`
	WeeklyThresholdPercentage  float64           `json:"weekly_threshold_percentage,omitempty"`
	WeeklyTokenLimit           int64             `json:"weekly_token_limit,omitempty"`
	RefreshIntervalSeconds     int               `json:"refresh_interval_seconds,omitempty"`
	ModelMappings              map[string]string `json:"model_mappings"`
	CronDurableResumeEnabled   *bool             `json:"cron_durable_resume_enabled,omitempty"`
	GatewayAuthRequired        *bool             `json:"gateway_auth_required,omitempty"`
	MaxActiveGatewayTokens     int               `json:"max_active_gateway_tokens,omitempty"`
	AutoResumeSessionsEnabled  *bool             `json:"auto_resume_sessions_enabled,omitempty"`
	AutoDispatchEnabled        *bool             `json:"auto_dispatch_enabled,omitempty"`
	AutoDispatchMinHeadroom    *float64          `json:"auto_dispatch_min_headroom,omitempty"`
	SessionThresholdEnabled    *bool             `json:"session_threshold_enabled,omitempty"`
	WeeklyThresholdEnabled     *bool             `json:"weekly_threshold_enabled,omitempty"`
	// Providers/ModelRoutes deliberately have no `omitempty`, same reasoning
	// as ModelMappings above: removing the last provider/route legitimately
	// produces a non-nil, zero-length map that must still round-trip to the
	// backend to actually clear it there.
	Providers                      map[string]ProviderConfig `json:"providers"`
	ModelRoutes                    map[string]ModelRoute     `json:"model_routes"`
	GatewayMaxRetries              int                       `json:"gateway_max_retries,omitempty"`
	CircuitBreakerFailureThreshold int                       `json:"circuit_breaker_failure_threshold,omitempty"`
	CircuitBreakerCooldownSeconds  int                       `json:"circuit_breaker_cooldown_seconds,omitempty"`
	CacheEnabled                   *bool                     `json:"cache_enabled,omitempty"`
	CacheTTLSeconds                int                       `json:"cache_ttl_seconds,omitempty"`
	CacheSemanticEnabled           *bool                     `json:"cache_semantic_enabled,omitempty"`
	CacheSemanticThreshold         float64                   `json:"cache_semantic_threshold,omitempty"`
	DailyBudgetUSD                 float64                   `json:"daily_budget_usd,omitempty"`
	DailyBudgetEnforcement         string                    `json:"daily_budget_enforcement,omitempty"`
	RateLimitPerProviderRPM        map[string]int            `json:"rate_limit_per_provider_rpm"`
	RateLimitPerModelRPM           map[string]int            `json:"rate_limit_per_model_rpm"`
}

// CronJob mirrors backend.CronJob (backend/types.go)
type CronJob struct {
	ID             string     `json:"id"`
	Description    string     `json:"description"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
	TotalTasks     int        `json:"total_tasks"`
	CompletedTasks int        `json:"completed_tasks"`
	ErrorMessage   string     `json:"error_message,omitempty"`
	Priority       int        `json:"priority"`
}

// CronTask mirrors backend.CronTask (backend/types.go)
type CronTask struct {
	ID              string     `json:"id"`
	JobID           string     `json:"job_id"`
	SequenceNumber  int        `json:"sequence_number"`
	Title           string     `json:"title"`
	Status          string     `json:"status"`
	ClaudeSessionID string     `json:"claude_session_id,omitempty"`
	ResumeAt        *time.Time `json:"resume_at,omitempty"`
	AttentionNeeded bool       `json:"attention_needed"`
	CreatedAt       time.Time  `json:"created_at"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	CompletedAt     *time.Time `json:"completed_at,omitempty"`
	ErrorMessage    string     `json:"error_message,omitempty"`
}

// PausedSession mirrors db.PausedSession (backend/db/db.go) — a session
// blocked by the UserPromptSubmit hook, tracked for automatic resume by
// backend/session_watcher.go. Powers `spotusage sessions status`.
type PausedSession struct {
	SessionID    string     `json:"session_id"`
	Cwd          string     `json:"cwd,omitempty"`
	BlockedAt    time.Time  `json:"blocked_at"`
	ResumeAt     *time.Time `json:"resume_at,omitempty"`
	Axis         string     `json:"axis,omitempty"`
	Status       string     `json:"status"`
	ResumedAt    *time.Time `json:"resumed_at,omitempty"`
	ErrorMessage *string    `json:"error_message,omitempty"`
}

// GatewayToken mirrors db.GatewayToken (backend/db/gateway_tokens.go) — one
// row per token minted via POST /api/auth/token, whether or not it's
// currently in use. Powers `spotusage auth list` and the portal's
// connections view.
type GatewayToken struct {
	ID           string     `json:"id"`
	Label        string     `json:"label"`
	IssuedAt     time.Time  `json:"issued_at"`
	ExpiresAt    time.Time  `json:"expires_at"`
	Revoked      bool       `json:"revoked"`
	LastUsedAt   *time.Time `json:"last_used_at,omitempty"`
	RequestCount int        `json:"request_count"`
}

// IssueGatewayTokenResponse mirrors handleIssueGatewayToken's response body.
type IssueGatewayTokenResponse struct {
	Token     string    `json:"token"`
	ID        string    `json:"id"`
	ExpiresAt time.Time `json:"expires_at"`
	Header    string    `json:"header"`
}

// RequestTrace mirrors db.RequestTrace (backend/db/db.go) — one row from
// GET /api/requests. Powers `spotusage requests`.
type RequestTrace struct {
	ID          int       `json:"id"`
	RequestedAt time.Time `json:"requested_at"`
	ProviderID  string    `json:"provider_id"`
	Model       string    `json:"model"`
	Method      string    `json:"method"`
	Path        string    `json:"path"`
	StatusCode  int       `json:"status_code"`
	Outcome     string    `json:"outcome"`
	CacheHit    bool      `json:"cache_hit"`
	LatencyMs   int64     `json:"latency_ms"`
}

// UseCaseCostSummary mirrors db.UseCaseCostSummary (backend/db/db.go) —
// one aggregated use_case row from GET /api/usage/use-cases. Powers
// `spotusage costs --by-use-case`.
type UseCaseCostSummary struct {
	UseCase      string  `json:"use_case"`
	RequestCount int     `json:"request_count"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}

// ProviderUsageSummary mirrors db.ProviderUsageSummary (backend/db/db.go) —
// one aggregated (provider, model) row from GET /api/usage/providers.
// Powers `spotusage costs`.
type ProviderUsageSummary struct {
	ProviderID   string  `json:"provider_id"`
	Model        string  `json:"model"`
	RequestCount int     `json:"request_count"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}
