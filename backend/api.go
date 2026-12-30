package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/amarbabu/spotUsage/backend/db"
	"github.com/amarbabu/spotUsage/backend/webui"
	"github.com/gorilla/mux"
)

// APIServer handles REST API requests
type APIServer struct {
	port    int
	router  *mux.Router
	config  *ConfigManager
	usage   *UsageManager
	gateway *GatewayManager

	// forceRefreshMu/lastForceRefresh rate-limit handleForceUsageRefresh —
	// not to protect Anthropic's endpoint (UsageManager.ForceScan's own
	// oauthBackoff bookkeeping already does that for subsequent automatic
	// scans), just to stop a stuck spinner or accidental double-click from
	// queuing up repeat live fetches.
	forceRefreshMu   sync.Mutex
	lastForceRefresh time.Time
}

// NewAPIServer creates a new API server
func NewAPIServer(port int, config *ConfigManager, usage *UsageManager, gateway *GatewayManager) *APIServer {
	server := &APIServer{
		port:    port,
		router:  mux.NewRouter(),
		config:  config,
		usage:   usage,
		gateway: gateway,
	}
	server.setupRoutes()
	return server
}

// setupRoutes configures all API routes
func (as *APIServer) setupRoutes() {
	as.router.HandleFunc("/api/config", as.handleGetConfig).Methods("GET")
	as.router.HandleFunc("/api/config", as.handleUpdateConfig).Methods("POST")
	as.router.HandleFunc("/api/usage", as.handleGetUsage).Methods("GET")
	as.router.HandleFunc("/api/usage/history", as.handleGetUsageHistory).Methods("GET")
	as.router.HandleFunc("/api/usage/providers", as.handleGetProviderUsage).Methods("GET")
	as.router.HandleFunc("/api/usage/use-cases", as.handleGetUseCaseUsage).Methods("GET")
	as.router.HandleFunc("/api/requests", as.handleGetRequestLog).Methods("GET")
	as.router.HandleFunc("/metrics", as.handleMetrics).Methods("GET")
	as.router.HandleFunc("/api/gateway/start", as.handleGatewayStart).Methods("POST")
	as.router.HandleFunc("/api/gateway/stop", as.handleGatewayStop).Methods("POST")
	as.router.HandleFunc("/api/status", as.handleGetStatus).Methods("GET")
	as.router.HandleFunc("/api/usage/refresh", as.handleForceUsageRefresh).Methods("POST")
	as.router.HandleFunc("/api/health", as.handleHealth).Methods("GET")

	// Cron job scheduler endpoints
	as.router.HandleFunc("/api/cron/jobs", as.handleCreateCronJob).Methods("POST")
	as.router.HandleFunc("/api/cron/jobs", as.handleListCronJobs).Methods("GET")
	as.router.HandleFunc("/api/cron/jobs/{id}", as.handleGetCronJob).Methods("GET")
	as.router.HandleFunc("/api/cron/jobs/{id}/tasks", as.handleListCronTasks).Methods("GET")
	as.router.HandleFunc("/api/cron/jobs/{id}/tasks/history", as.handleListCronTaskHistory).Methods("GET")
	as.router.HandleFunc("/api/cron/jobs/{id}/tasks", as.handleCreateCronTask).Methods("POST")
	as.router.HandleFunc("/api/cron/jobs/{id}/priority", as.handleReorderCronJob).Methods("PATCH")
	as.router.HandleFunc("/api/cron/jobs/{id}", as.handleDeleteCronJob).Methods("DELETE")
	as.router.HandleFunc("/api/cron/tasks/{id}", as.handleUpdateCronTask).Methods("PATCH")

	// Automatic session resume (see backend/session_watcher.go): registered
	// by the UserPromptSubmit hook the moment it blocks a prompt.
	as.router.HandleFunc("/api/sessions/blocked", as.handleRegisterBlockedSession).Methods("POST")
	as.router.HandleFunc("/api/sessions/blocked", as.handleListBlockedSessions).Methods("GET")

	// Gateway auth: mints a short-lived token (see backend/auth.go) that the
	// gateway proxy demands via X-SpotUsage-Gateway-Token when
	// Config.GatewayAuthRequired is on. Minting itself needs no separate
	// auth — reaching this endpoint at all already requires being on the
	// loopback interface (backend/loopback.go), the same trust boundary
	// every other /api/* route relies on.
	as.router.HandleFunc("/api/auth/token", as.handleIssueGatewayToken).Methods("POST")
	as.router.HandleFunc("/api/auth/tokens", as.handleListGatewayTokens).Methods("GET")
	as.router.HandleFunc("/api/auth/tokens/{id}", as.handleRevokeGatewayToken).Methods("DELETE")

	// Web dashboard (static HTML/CSS/JS, embedded via backend/webui).
	// Registered last: gorilla/mux matches routes in registration order, and
	// this PathPrefix("/") catch-all would shadow every /api/* route above
	// if it came first.
	as.router.PathPrefix("/").Handler(webui.Handler())

	// CORS middleware
	as.router.Use(corsMiddleware)
}

// Start starts the API server, bound to loopback only (both address
// families — see loopback.go). Now that this server also serves the web
// dashboard (backend/webui) alongside /api/*, a config-editing surface,
// binding beyond loopback would expose it to anyone on the same
// network/VPN — no auth exists on these routes, since "only reachable from
// this machine" was always the implicit trust boundary. See gateway.go's
// Start() for the same reasoning applied there.
func (as *APIServer) Start() {
	if err := listenLoopback(as.port, as.router, "API Server"); err != nil && err != http.ErrServerClosed {
		log.Fatalf("API Server error: %v", err)
	}
}

// handleGetConfig returns current configuration
func (as *APIServer) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	config, err := as.config.LoadConfig()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to load config")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(config)
}

// configUpdateRequest mirrors cli/internal/apiclient.ConfigUpdateRequest —
// every field is optional (zero value = "not provided, leave unchanged"),
// which is why validation below treats zero specially rather than just
// clamping: a threshold of exactly 0 is never a legitimate desired value
// (it would mean "block everything, always"), so it's safe to reuse as the
// absent-field sentinel. CronDurableResumeEnabled uses a *bool so nil means
// "not provided" and non-nil is explicit (true or false).
type configUpdateRequest struct {
	SessionThresholdPercentage     float64                   `json:"session_threshold_percentage"`
	SessionTokenLimit              int64                     `json:"session_token_limit"`
	WeeklyThresholdPercentage      float64                   `json:"weekly_threshold_percentage"`
	WeeklyTokenLimit               int64                     `json:"weekly_token_limit"`
	RefreshIntervalSeconds         int                       `json:"refresh_interval_seconds"`
	ModelMappings                  map[string]string         `json:"model_mappings"`
	CronDurableResumeEnabled       *bool                     `json:"cron_durable_resume_enabled"`
	GatewayAuthRequired            *bool                     `json:"gateway_auth_required"`
	MaxActiveGatewayTokens         int                       `json:"max_active_gateway_tokens"`
	AutoResumeSessionsEnabled      *bool                     `json:"auto_resume_sessions_enabled"`
	AutoDispatchEnabled            *bool                     `json:"auto_dispatch_enabled"`
	AutoDispatchMinHeadroom        *float64                  `json:"auto_dispatch_min_headroom"`
	SessionThresholdEnabled        *bool                     `json:"session_threshold_enabled"`
	WeeklyThresholdEnabled         *bool                     `json:"weekly_threshold_enabled"`
	Providers                      map[string]ProviderConfig `json:"providers"`
	ModelRoutes                    map[string]ModelRoute     `json:"model_routes"`
	GatewayMaxRetries              int                       `json:"gateway_max_retries"`
	CircuitBreakerFailureThreshold int                       `json:"circuit_breaker_failure_threshold"`
	CircuitBreakerCooldownSeconds  int                       `json:"circuit_breaker_cooldown_seconds"`
	CacheEnabled                   *bool                     `json:"cache_enabled"`
	CacheTTLSeconds                int                       `json:"cache_ttl_seconds"`
	CacheSemanticEnabled           *bool                     `json:"cache_semantic_enabled"`
	CacheSemanticThreshold         float64                   `json:"cache_semantic_threshold"`
	DailyBudgetUSD                 float64                   `json:"daily_budget_usd"`
	DailyBudgetEnforcement         string                    `json:"daily_budget_enforcement"`
	// RateLimitPerProviderRPM/RateLimitPerModelRPM deliberately have no
	// `omitempty`, same reasoning as Providers/ModelRoutes above.
	RateLimitPerProviderRPM map[string]int `json:"rate_limit_per_provider_rpm"`
	RateLimitPerModelRPM    map[string]int `json:"rate_limit_per_model_rpm"`
	MultiTenancyEnabled     *bool          `json:"multi_tenancy_enabled"`
}

// writeJSONError writes a structured error response, matching the shape
// gateway.go's proxy handlers already use ({"error": {"type", "message"}})
// — api.go's handlers used to return plain-text via http.Error, which was
// inconsistent and harder for the CLI/webui to parse programmatically.
func writeJSONError(w http.ResponseWriter, status int, errType, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"error": map[string]string{
			"type":    errType,
			"message": message,
		},
	})
}

// validateConfigUpdate rejects out-of-range values instead of silently
// dropping them. Before this, POSTing session_threshold_percentage: 150
// (or any invalid value) just did nothing — no error, no effect, no
// indication anything was wrong — which is worse than rejecting it: the
// caller has no way to tell "ignored" from "applied."
func validateConfigUpdate(req configUpdateRequest) error {
	if req.SessionThresholdPercentage != 0 && (req.SessionThresholdPercentage < 0 || req.SessionThresholdPercentage > 100) {
		return fmt.Errorf("session_threshold_percentage must be between 0 and 100, got %v", req.SessionThresholdPercentage)
	}
	if req.SessionTokenLimit < 0 {
		return fmt.Errorf("session_token_limit must not be negative, got %d", req.SessionTokenLimit)
	}
	if req.WeeklyThresholdPercentage != 0 && (req.WeeklyThresholdPercentage < 0 || req.WeeklyThresholdPercentage > 100) {
		return fmt.Errorf("weekly_threshold_percentage must be between 0 and 100, got %v", req.WeeklyThresholdPercentage)
	}
	if req.WeeklyTokenLimit < 0 {
		return fmt.Errorf("weekly_token_limit must not be negative, got %d", req.WeeklyTokenLimit)
	}
	if req.RefreshIntervalSeconds < 0 {
		return fmt.Errorf("refresh_interval_seconds must not be negative, got %d", req.RefreshIntervalSeconds)
	}
	if req.MaxActiveGatewayTokens < 0 {
		return fmt.Errorf("max_active_gateway_tokens must not be negative, got %d", req.MaxActiveGatewayTokens)
	}
	if req.DailyBudgetUSD < 0 {
		return fmt.Errorf("daily_budget_usd must not be negative, got %v", req.DailyBudgetUSD)
	}
	if req.DailyBudgetEnforcement != "" && req.DailyBudgetEnforcement != "warn" && req.DailyBudgetEnforcement != "block" {
		return fmt.Errorf("daily_budget_enforcement must be \"warn\" or \"block\", got %q", req.DailyBudgetEnforcement)
	}
	return nil
}

// handleUpdateConfig updates configuration. Every field is optional —
// only fields present with a non-zero value are applied, so
// `spotusage config set --threshold 80` doesn't clobber the weekly settings.
func (as *APIServer) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	var req configUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request_error", "malformed JSON body: "+err.Error())
		return
	}

	if err := validateConfigUpdate(req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	config, err := as.config.LoadConfig()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to load config")
		return
	}

	if req.SessionThresholdPercentage != 0 {
		config.SessionThresholdPercentage = req.SessionThresholdPercentage
	}
	if req.SessionTokenLimit != 0 {
		config.SessionTokenLimit = req.SessionTokenLimit
	}
	if req.WeeklyThresholdPercentage != 0 {
		config.WeeklyThresholdPercentage = req.WeeklyThresholdPercentage
	}
	if req.WeeklyTokenLimit != 0 {
		config.WeeklyTokenLimit = req.WeeklyTokenLimit
	}
	if req.RefreshIntervalSeconds != 0 {
		config.RefreshIntervalSeconds = req.RefreshIntervalSeconds
	}
	if req.ModelMappings != nil {
		config.ModelMappings = req.ModelMappings
	}
	if req.CronDurableResumeEnabled != nil {
		config.CronDurableResumeEnabled = *req.CronDurableResumeEnabled
	}
	if req.GatewayAuthRequired != nil {
		config.GatewayAuthRequired = *req.GatewayAuthRequired
	}
	if req.MaxActiveGatewayTokens != 0 {
		config.MaxActiveGatewayTokens = req.MaxActiveGatewayTokens
	}
	if req.AutoDispatchEnabled != nil {
		config.AutoDispatchEnabled = *req.AutoDispatchEnabled
	}
	if req.AutoDispatchMinHeadroom != nil {
		config.AutoDispatchMinHeadroom = *req.AutoDispatchMinHeadroom
	}
	if req.AutoResumeSessionsEnabled != nil {
		config.AutoResumeSessionsEnabled = *req.AutoResumeSessionsEnabled
	}
	if req.SessionThresholdEnabled != nil {
		config.SessionThresholdEnabled = *req.SessionThresholdEnabled
	}
	if req.WeeklyThresholdEnabled != nil {
		config.WeeklyThresholdEnabled = *req.WeeklyThresholdEnabled
	}
	if req.Providers != nil {
		config.Providers = req.Providers
	}
	if req.ModelRoutes != nil {
		config.ModelRoutes = req.ModelRoutes
	}
	if req.GatewayMaxRetries != 0 {
		config.GatewayMaxRetries = req.GatewayMaxRetries
	}
	if req.CircuitBreakerFailureThreshold != 0 {
		config.CircuitBreakerFailureThreshold = req.CircuitBreakerFailureThreshold
	}
	if req.CircuitBreakerCooldownSeconds != 0 {
		config.CircuitBreakerCooldownSeconds = req.CircuitBreakerCooldownSeconds
	}
	if req.CacheEnabled != nil {
		config.CacheEnabled = *req.CacheEnabled
	}
	if req.CacheTTLSeconds != 0 {
		config.CacheTTLSeconds = req.CacheTTLSeconds
	}
	if req.CacheSemanticEnabled != nil {
		config.CacheSemanticEnabled = *req.CacheSemanticEnabled
	}
	if req.CacheSemanticThreshold != 0 {
		config.CacheSemanticThreshold = req.CacheSemanticThreshold
	}
	if req.DailyBudgetUSD != 0 {
		config.DailyBudgetUSD = req.DailyBudgetUSD
	}
	if req.DailyBudgetEnforcement != "" {
		config.DailyBudgetEnforcement = req.DailyBudgetEnforcement
	}
	if req.RateLimitPerProviderRPM != nil {
		config.RateLimitPerProviderRPM = req.RateLimitPerProviderRPM
	}
	if req.RateLimitPerModelRPM != nil {
		config.RateLimitPerModelRPM = req.RateLimitPerModelRPM
	}
	if req.MultiTenancyEnabled != nil {
		config.MultiTenancyEnabled = *req.MultiTenancyEnabled
	}

	if err := as.config.SaveConfig(config); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to save config")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "updated"})
}

// handleGetUsage returns current raw usage information (lighter-weight
// than /api/status — no threshold/config data, just the scanned totals).
func (as *APIServer) handleGetUsage(w http.ResponseWriter, r *http.Request) {
	// EnsureFresh (and read IsBlocked, which also triggers it) before
	// reading Session()/Weekly() below — otherwise this handler would
	// return a stale snapshot from before the refresh, defeating the point.
	isBlocked := as.gateway.IsBlocked()
	session := as.usage.Session()
	weekly := as.usage.Weekly()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"session_tokens_used":   session.TotalTokens,
		"session_last_activity": session.LastActivity,
		"weekly_tokens_used":    weekly.TotalTokens,
		"weekly_last_activity":  weekly.LastActivity,
		"last_scan":             as.usage.LastScan(),
		"is_blocked":            isBlocked,
	})
}

// handleGetUsageHistory returns periodic daily_usage snapshots (see
// runDailyUsageSnapshotter in main.go), for a simple trend view — "how has
// my usage looked over the last N days" — that /api/status and /api/usage
// (both single-point-in-time) can't answer. ?days=N, default 7.
func (as *APIServer) handleGetUsageHistory(w http.ResponseWriter, r *http.Request) {
	days := 7
	if d := r.URL.Query().Get("days"); d != "" {
		parsed, err := strconv.Atoi(d)
		if err != nil || parsed <= 0 {
			writeJSONError(w, http.StatusBadRequest, "invalid_request_error", "days must be a positive integer")
			return
		}
		days = parsed
	}

	history, err := db.GetRecentUsage(days)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to load usage history: "+err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(history)
}

// handleGetProviderUsage returns per-(provider, model) usage/cost totals
// (G-A4) recorded since ?days=N ago (default 7) — the dashboard's cost-
// breakdown view and `spotusage usage providers`. Only reflects requests
// the gateway could extract a recognized usage shape from (see
// backend/cost.go's extractUsageTokens) — streaming requests and responses
// with no recognized usage field simply aren't counted, so this is a
// lower bound, not a guarantee of completeness.
func (as *APIServer) handleGetProviderUsage(w http.ResponseWriter, r *http.Request) {
	days := 7
	if d := r.URL.Query().Get("days"); d != "" {
		parsed, err := strconv.Atoi(d)
		if err != nil || parsed <= 0 {
			writeJSONError(w, http.StatusBadRequest, "invalid_request_error", "days must be a positive integer")
			return
		}
		days = parsed
	}

	since := time.Now().AddDate(0, 0, -days)
	summary, err := db.GetProviderUsageSummary(since)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to load provider usage: "+err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(summary)
}

// handleGetUseCaseUsage returns per-use-case usage/cost totals (G-B4)
// recorded since ?days=N ago (default 7), grouped regardless of which
// provider/model served each request. Empty use_case ("") groups every
// request that didn't send the X-SpotUsage-Use-Case header.
func (as *APIServer) handleGetUseCaseUsage(w http.ResponseWriter, r *http.Request) {
	days := 7
	if d := r.URL.Query().Get("days"); d != "" {
		parsed, err := strconv.Atoi(d)
		if err != nil || parsed <= 0 {
			writeJSONError(w, http.StatusBadRequest, "invalid_request_error", "days must be a positive integer")
			return
		}
		days = parsed
	}

	since := time.Now().AddDate(0, 0, -days)
	summary, err := db.GetUseCaseCostSummary(since)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to load use-case usage: "+err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(summary)
}

// handleGetRequestLog returns the most recent request_log rows (G-B1),
// newest first. ?limit=N, default 100.
func (as *APIServer) handleGetRequestLog(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if l := r.URL.Query().Get("limit"); l != "" {
		parsed, err := strconv.Atoi(l)
		if err != nil || parsed <= 0 {
			writeJSONError(w, http.StatusBadRequest, "invalid_request_error", "limit must be a positive integer")
			return
		}
		limit = parsed
	}

	traces, err := db.ListRequestTraces(limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to load request log: "+err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(traces)
}

// handleMetrics serves a Prometheus-compatible scrape endpoint (G-B2) —
// see backend/metrics.go's renderMetrics for what's exposed. Registered at
// the conventional unprefixed /metrics path (not /api/metrics) since
// that's what a Prometheus scrape_config expects by default, and this port
// is loopback-only same as every other route here (see APIServer.Start's
// doc comment) — no auth needed to match.
func (as *APIServer) handleMetrics(w http.ResponseWriter, r *http.Request) {
	body, err := renderMetrics(as.gateway)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to render metrics: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Write([]byte(body))
}

// handleGatewayStart resumes the gateway
func (as *APIServer) handleGatewayStart(w http.ResponseWriter, r *http.Request) {
	as.gateway.Start()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "started"})
}

// handleGatewayStop pauses the gateway
func (as *APIServer) handleGatewayStop(w http.ResponseWriter, r *http.Request) {
	as.gateway.Stop()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "stopped"})
}

// handleGetStatus returns full gateway status
func (as *APIServer) handleGetStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(as.gateway.GetStatus())
}

// forceUsageRefreshFloor is the minimum gap enforced between manual
// "refresh usage now" requests — see forceRefreshMu's doc comment.
const forceUsageRefreshFloor = 10 * time.Second

// handleForceUsageRefresh bypasses UsageManager's normal 300s OAuth
// throttle/backoff for one immediate live check, then returns status in
// the same shape as GET /api/status so the frontend can swap it in
// directly. Exists because an early/unexpected Anthropic-side quota reset
// otherwise sits undetected until the next scheduled background fetch —
// up to 30 minutes out during a backoff streak.
func (as *APIServer) handleForceUsageRefresh(w http.ResponseWriter, r *http.Request) {
	as.forceRefreshMu.Lock()
	sinceLast := time.Since(as.lastForceRefresh)
	if sinceLast < forceUsageRefreshFloor {
		as.forceRefreshMu.Unlock()
		writeJSONError(w, http.StatusTooManyRequests, "rate_limited",
			fmt.Sprintf("refresh again in %s", (forceUsageRefreshFloor-sinceLast).Round(time.Second)))
		return
	}
	as.lastForceRefresh = time.Now()
	as.forceRefreshMu.Unlock()

	as.usage.ForceScan()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(as.gateway.GetStatus())
}

// handleHealth returns server health
func (as *APIServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "healthy"})
}

// handleIssueGatewayToken mints a new short-lived gateway auth token (see
// backend/auth.go), persists its server-side record (db.GatewayToken —
// what makes revocation, metering, and the portal's connection list
// possible), and enforces Config.MaxActiveGatewayTokens. Works regardless
// of whether GatewayAuthRequired is currently on — minting ahead of
// enabling it lets a client have a valid token ready the moment
// enforcement turns on.
func (as *APIServer) handleIssueGatewayToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label string `json:"label"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req) // body is optional; label defaults to ""

	cfg, err := as.config.LoadConfig()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to load config")
		return
	}

	if cfg.MaxActiveGatewayTokens > 0 {
		// .UTC() — see cron_watcher.go's fix for why a local/UTC mismatch
		// breaks SQLite's TEXT-based timestamp comparison.
		active, err := db.CountActiveGatewayTokens(time.Now().UTC())
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to count active tokens: "+err.Error())
			return
		}
		if active >= cfg.MaxActiveGatewayTokens {
			writeJSONError(w, http.StatusTooManyRequests, "connection_limit_error",
				fmt.Sprintf("max_active_gateway_tokens (%d) reached — revoke an existing token first", cfg.MaxActiveGatewayTokens))
			return
		}
	}

	secret, err := loadOrCreateJWTSecret()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to load signing key: "+err.Error())
		return
	}

	token, jti, expiresAt, err := signGatewayToken(secret)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to sign token: "+err.Error())
		return
	}

	record := &db.GatewayToken{
		ID:        jti,
		Label:     req.Label,
		IssuedAt:  time.Now().UTC(),
		ExpiresAt: expiresAt,
	}
	if err := db.InsertGatewayToken(record); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to record token: "+err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"token":      token,
		"id":         jti,
		"expires_at": expiresAt,
		"header":     gatewayTokenHeader,
	})
}

// handleListGatewayTokens returns every registered gateway connection —
// powers the portal's "connections" view (issued/expiry time, duration
// connected, request count, revoked status).
func (as *APIServer) handleListGatewayTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := db.ListGatewayTokens()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to list tokens: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(tokens)
}

// handleRevokeGatewayToken revokes a single token immediately — the next
// proxy request carrying it is rejected regardless of remaining JWT validity.
func (as *APIServer) handleRevokeGatewayToken(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	existing, err := db.GetGatewayToken(id)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to look up token: "+err.Error())
		return
	}
	if existing == nil {
		writeJSONError(w, http.StatusNotFound, "not_found_error", "no gateway token with that id")
		return
	}
	if err := db.RevokeGatewayToken(id); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to revoke token: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "revoked"})
}

// handleCreateCronJob creates a new cron job. Returns 409 if one is already active.
func (as *APIServer) handleCreateCronJob(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Description string `json:"description"`
		// CWD is where the job's work lives. Optional: only auto-dispatch
		// needs it (to start a job from cold), and a job without one is
		// simply never auto-started. Must be absolute — a relative path
		// would resolve against the backend's working directory, which is
		// not where the user's code is.
		CWD string `json:"cwd"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request_error", "malformed JSON body: "+err.Error())
		return
	}
	if req.CWD != "" && !filepath.IsAbs(req.CWD) {
		writeJSONError(w, http.StatusBadRequest, "invalid_request_error", "cwd must be an absolute path")
		return
	}

	// Queue-depth guard: refuse once MaxActiveCronJobs jobs are active. Jobs
	// coexist as a priority queue rather than one-at-a-time — see
	// db.SwapCronJobPriority for reordering.
	activeCount, err := db.CountActiveCronJobs()
	if err != nil {
		log.Printf("CountActiveCronJobs error: %v", err)
		writeJSONError(w, http.StatusInternalServerError, "internal_error", fmt.Sprintf("failed to check active jobs: %v", err))
		return
	}
	if activeCount >= db.MaxActiveCronJobs {
		writeJSONError(w, http.StatusConflict, "conflict",
			fmt.Sprintf("queue is full (%d active jobs max)", db.MaxActiveCronJobs))
		return
	}

	job := &db.CronJob{
		ID:          db.GenerateCronID(),
		Description: req.Description,
		Status:      "queued",
		CreatedAt:   time.Now(),
		CWD:         req.CWD,
	}

	if err := db.InsertCronJob(job); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to create job")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(job)
}

// handleListCronJobs lists all cron jobs.
func (as *APIServer) handleListCronJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := db.ListCronJobs()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to list jobs")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if jobs == nil {
		jobs = []db.CronJob{} // Return empty array instead of null
	}
	json.NewEncoder(w).Encode(jobs)
}

// handleReorderCronJob moves a job up or down one position in the priority
// queue (see db.SwapCronJobPriority), then returns the full re-ordered job
// list so the caller (dashboard UI) can refresh in one round-trip.
func (as *APIServer) handleReorderCronJob(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]

	var req struct {
		Direction string `json:"direction"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request_error", "malformed JSON body: "+err.Error())
		return
	}

	if err := db.SwapCronJobPriority(id, req.Direction); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	jobs, err := db.ListCronJobs()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to list jobs")
		return
	}
	if jobs == nil {
		jobs = []db.CronJob{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(jobs)
}

// handleGetCronJob retrieves a specific cron job by ID.
func (as *APIServer) handleGetCronJob(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]

	job, err := db.GetCronJob(id)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to get job")
		return
	}
	if job == nil {
		writeJSONError(w, http.StatusNotFound, "not_found", "job not found")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(job)
}

// handleDeleteCronJob removes a job and its tasks entirely — for cleaning
// up test/placeholder jobs, not for cancelling real in-progress work (use
// `cron set-status ... error` for that, which preserves history).
func (as *APIServer) handleDeleteCronJob(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]

	job, err := db.GetCronJob(id)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to get job")
		return
	}
	if job == nil {
		writeJSONError(w, http.StatusNotFound, "not_found", "job not found")
		return
	}

	if err := db.DeleteCronJob(id); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to delete job: "+err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "deleted"})
}

// handleListCronTasks lists active (non-completed) tasks for a job —
// 'done'/'error' tasks are excluded, keeping the list to what's actually
// active or paused right now rather than accumulating every completed
// task a long-running job has ever had. See ListActiveCronTasksForJob's
// doc comment. Completed tasks are available via
// GET /api/cron/jobs/{id}/tasks/history.
func (as *APIServer) handleListCronTasks(w http.ResponseWriter, r *http.Request) {
	jobID := mux.Vars(r)["id"]

	tasks, err := db.ListActiveCronTasksForJob(jobID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to list tasks")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if tasks == nil {
		tasks = []db.CronTask{} // Return empty array instead of null
	}
	json.NewEncoder(w).Encode(tasks)
}

// handleListCronTaskHistory lists completed ('done'/'error') tasks for a
// job, most recently completed first — the counterpart to
// handleListCronTasks, which excludes these.
func (as *APIServer) handleListCronTaskHistory(w http.ResponseWriter, r *http.Request) {
	jobID := mux.Vars(r)["id"]

	tasks, err := db.ListCronTaskHistoryForJob(jobID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to list task history")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if tasks == nil {
		tasks = []db.CronTask{} // Return empty array instead of null
	}
	json.NewEncoder(w).Encode(tasks)
}

// handleCreateCronTask adds a new task to a job.
func (as *APIServer) handleCreateCronTask(w http.ResponseWriter, r *http.Request) {
	jobID := mux.Vars(r)["id"]

	var req struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request_error", "malformed JSON body: "+err.Error())
		return
	}

	// Verify job exists
	job, err := db.GetCronJob(jobID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to verify job")
		return
	}
	if job == nil {
		writeJSONError(w, http.StatusNotFound, "not_found", "job not found")
		return
	}

	// Get next sequence number
	tasks, err := db.ListCronTasksForJob(jobID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to list tasks")
		return
	}

	nextSeq := 1
	if len(tasks) > 0 {
		nextSeq = tasks[len(tasks)-1].SequenceNumber + 1
	}

	task := &db.CronTask{
		ID:             db.GenerateCronID(),
		JobID:          jobID,
		SequenceNumber: nextSeq,
		Title:          req.Title,
		Status:         "queued",
		CreatedAt:      time.Now(),
	}

	if err := db.InsertCronTask(task); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to create task")
		return
	}

	// Update job's total_tasks count
	job.TotalTasks = len(tasks) + 1
	if err := db.UpdateCronJobProgress(jobID, job.TotalTasks, job.CompletedTasks, job.Status); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to update job")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(task)
}

// handleUpdateCronTask updates a task's status and recomputes parent job progress.
func (as *APIServer) handleUpdateCronTask(w http.ResponseWriter, r *http.Request) {
	taskID := mux.Vars(r)["id"]

	var req struct {
		Status    string     `json:"status"`
		ResumeAt  *time.Time `json:"resume_at"`
		SessionID string     `json:"session_id"`
		Error     string     `json:"error_message"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request_error", "malformed JSON body: "+err.Error())
		return
	}
	// Same argument-injection exposure as handleRegisterBlockedSession
	// (see validSessionID's doc comment): this session_id ends up in an
	// exec.Command argv in backend/cron_watcher.go's resumeCronTask.
	if req.SessionID != "" && !validSessionID.MatchString(req.SessionID) {
		writeJSONError(w, http.StatusBadRequest, "invalid_request_error",
			"session_id must be 8-64 characters, alphanumeric/dot/underscore/hyphen, and not start with '-'")
		return
	}

	// Get the task
	task, err := db.GetCronTask(taskID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to get task")
		return
	}
	if task == nil {
		writeJSONError(w, http.StatusNotFound, "not_found", "task not found")
		return
	}

	// Update task status
	if err := db.UpdateCronTaskStatus(taskID, req.Status, req.ResumeAt, req.SessionID, req.Error); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to update task")
		return
	}

	// Recompute parent job progress
	tasks, err := db.ListCronTasksForJob(task.JobID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to list tasks")
		return
	}

	completedCount := 0
	jobStatus := "running"
	for _, t := range tasks {
		if t.Status == "done" {
			completedCount++
		} else if t.Status == "error" {
			jobStatus = "error"
			break
		}
	}

	// Job is completed only if all tasks are done and none errored
	if completedCount == len(tasks) && jobStatus != "error" {
		jobStatus = "completed"
	}

	if err := db.UpdateCronJobProgress(task.JobID, len(tasks), completedCount, jobStatus); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to update job")
		return
	}

	// Return updated task
	updated, err := db.GetCronTask(taskID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to fetch updated task")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(updated)
}

// validSessionID matches Claude Code's actual session ID format (a UUID,
// e.g. "8b3000fb-f718-4756-b802-2e53baaad486") with some slack for
// possible future formats, but is strict about the character set and,
// critically, cannot match anything starting with "-". session_id flows
// from here straight into an exec.Command argv in
// backend/session_watcher.go's resumePausedSession — without this check a
// value like "--upgrade" or "-r" stored as a "session_id" would be
// interpreted as a claude CLI flag rather than an argument, an argument-
// injection risk flagged by security review. Validated here (the only
// place session_id enters the system) rather than at spawn time so a bad
// value never reaches the database at all.
var validSessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{7,63}$`)

// handleRegisterBlockedSession is called by `spotusage hook check`
// (cli/cmd/hook.go) the moment it blocks a prompt, carrying the session ID
// Claude Code passed to the hook on stdin. Upserts into paused_sessions so
// backend/session_watcher.go can resume it automatically once resume_at
// passes — see paused_sessions in schema.sql for the full design.
func (as *APIServer) handleRegisterBlockedSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string     `json:"session_id"`
		Cwd       string     `json:"cwd"`
		ResumeAt  *time.Time `json:"resume_at"`
		Axis      string     `json:"axis"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request_error", "malformed JSON body: "+err.Error())
		return
	}
	if req.SessionID == "" {
		writeJSONError(w, http.StatusBadRequest, "invalid_request_error", "session_id is required")
		return
	}
	if !validSessionID.MatchString(req.SessionID) {
		writeJSONError(w, http.StatusBadRequest, "invalid_request_error",
			"session_id must be 8-64 characters, alphanumeric/dot/underscore/hyphen, and not start with '-'")
		return
	}

	if err := db.UpsertPausedSession(req.SessionID, req.Cwd, req.ResumeAt, req.Axis); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to register blocked session: "+err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "registered"})
}

// handleListBlockedSessions lists tracked paused sessions — powers
// `spotusage sessions status`.
func (as *APIServer) handleListBlockedSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := db.ListPausedSessions()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to list paused sessions")
		return
	}
	if sessions == nil {
		sessions = []db.PausedSession{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sessions)
}

// corsMiddleware adds CORS headers
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}
