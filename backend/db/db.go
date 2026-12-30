package db

import (
	"database/sql"
	_ "embed"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Embedded at build time so Init() doesn't depend on the binary being run
// from the repo root (a real bug: os.ReadFile("backend/db/schema.sql")
// broke the compiled binary the moment it was run from anywhere else —
// confirmed by actually running it from /tmp before this fix).
//
//go:embed schema.sql
var schemaSQL string

var dbInstance *sql.DB

// Init initializes the SQLite database
func Init(dbPath string) (*sql.DB, error) {
	if dbInstance != nil {
		return dbInstance, nil
	}

	// Ensure directory exists
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}

	// Open database
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, err
	}

	// Configure connection pool
	db.SetMaxOpenConns(1) // SQLite best practice for local files
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(5 * time.Minute)

	// Test connection
	if err := db.Ping(); err != nil {
		return nil, err
	}

	// Load schema (embedded at build time, see the schemaSQL var above)
	if _, err := db.Exec(schemaSQL); err != nil {
		return nil, err
	}

	if err := migrate(db); err != nil {
		return nil, err
	}

	dbInstance = db
	log.Printf("Database initialized: %s", dbPath)
	return db, nil
}

// migrate applies schema changes that CREATE TABLE IF NOT EXISTS can't:
// new columns on a table that already exists on disk. No migration
// framework for something this small (same minimal-deps call as everywhere
// else in this project) — just idempotent statements, each one tolerating
// "already applied." Safe to run on every startup.
func migrate(db *sql.DB) error {
	alters := []string{
		"ALTER TABLE daily_usage ADD COLUMN weekly_percentage_used REAL DEFAULT -1",
		"ALTER TABLE daily_usage ADD COLUMN weekly_tokens_used INTEGER DEFAULT 0",
		"ALTER TABLE cron_jobs ADD COLUMN priority INTEGER NOT NULL DEFAULT 0",
		// cwd records where a job's work lives, so auto-dispatch can spawn a
		// fresh `claude` in the right directory. Resuming never needed it
		// (claude --resume restores the session's own cwd), but starting a
		// queued job from cold has no session to restore. Empty for every job
		// created before this column existed; AutoDispatch skips those rather
		// than guessing a directory to run an agent in.
		"ALTER TABLE cron_jobs ADD COLUMN cwd TEXT NOT NULL DEFAULT ''",
		// use_case (G-B4): caller-supplied tag from the X-SpotUsage-Use-Case
		// request header, letting cost be broken down by feature/call-site
		// rather than just provider+model. Empty for any request that didn't
		// send the header — not every caller needs to tag itself.
		"ALTER TABLE provider_usage ADD COLUMN use_case TEXT NOT NULL DEFAULT ''",
	}
	for _, stmt := range alters {
		if _, err := db.Exec(stmt); err != nil {
			if strings.Contains(err.Error(), "duplicate column name") {
				continue // already applied in a prior run
			}
			return err
		}
	}

	// Backfill priority for jobs that existed before the column was added
	// (or any freshly-migrated row still at the ALTER's DEFAULT 0): rank by
	// created_at ascending, oldest job first. priority 0 is otherwise never
	// assigned (InsertCronJob always starts new jobs at 1+), so this is safe
	// to run on every startup — already-backfilled rows are untouched.
	if _, err := db.Exec(`
		UPDATE cron_jobs SET priority = (
			SELECT COUNT(*) FROM cron_jobs c2 WHERE c2.created_at <= cron_jobs.created_at
		) WHERE priority = 0`); err != nil {
		return err
	}

	// queued_requests (a literal replay-queue design) was replaced by
	// blocked_requests (an audit log — see schema.sql's comment on that
	// table for why the replay design was wrong) in queue item #18. DROP
	// IF EXISTS is naturally idempotent, no error-string check needed.
	if _, err := db.Exec("DROP TABLE IF EXISTS queued_requests"); err != nil {
		return err
	}

	return nil
}

// GetDB returns the database instance
func GetDB() *sql.DB {
	if dbInstance == nil {
		log.Fatal("Database not initialized")
	}
	return dbInstance
}

// Close closes the database connection
func Close() error {
	if dbInstance != nil {
		return dbInstance.Close()
	}
	return errors.New("database not initialized")
}

// SaveDailyUsage inserts or updates the daily usage snapshot for today —
// called periodically by main.go's runDailyUsageSnapshotter, so this is an
// upsert keyed by date rather than a once-a-day operation: repeated calls
// within the same day just overwrite the row with the latest resolved
// numbers, which is exactly "today's snapshot so far."
func SaveDailyUsage(date string, sessionPercent float64, sessionTokens int64, weeklyPercent float64, weeklyTokens int64, requestCount int) error {
	db := GetDB()
	_, err := db.Exec(
		`INSERT OR REPLACE INTO daily_usage
         (date, percentage_used, tokens_used, weekly_percentage_used, weekly_tokens_used, requests_count, updated_at)
         VALUES (?, ?, ?, ?, ?, ?, ?)`,
		date, sessionPercent, sessionTokens, weeklyPercent, weeklyTokens, requestCount, time.Now(),
	)
	return err
}

// GetDailyUsage retrieves usage for a specific date
func GetDailyUsage(date string) (*DailyUsage, error) {
	db := GetDB()
	usage := &DailyUsage{}
	err := db.QueryRow(
		`SELECT date, percentage_used, tokens_used, weekly_percentage_used, weekly_tokens_used, requests_count, updated_at
		 FROM daily_usage WHERE date = ?`,
		date,
	).Scan(&usage.Date, &usage.SessionPercentageUsed, &usage.SessionTokensUsed,
		&usage.WeeklyPercentageUsed, &usage.WeeklyTokensUsed, &usage.RequestCount, &usage.UpdatedAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	return usage, err
}

// GetRecentUsage retrieves usage records for the last N days
func GetRecentUsage(days int) ([]DailyUsage, error) {
	db := GetDB()
	query := `
        SELECT date, percentage_used, tokens_used, weekly_percentage_used, weekly_tokens_used, requests_count, updated_at
        FROM daily_usage
        WHERE date >= DATE('now', '-' || ? || ' days')
        ORDER BY date DESC
    `
	rows, err := db.Query(query, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var usages []DailyUsage
	for rows.Next() {
		usage := DailyUsage{}
		if err := rows.Scan(&usage.Date, &usage.SessionPercentageUsed, &usage.SessionTokensUsed,
			&usage.WeeklyPercentageUsed, &usage.WeeklyTokensUsed, &usage.RequestCount, &usage.UpdatedAt); err != nil {
			return nil, err
		}
		usages = append(usages, usage)
	}

	return usages, rows.Err()
}

// LogThresholdEvent records when a threshold is crossed
func LogThresholdEvent(thresholdPercentage int, gatewayPaused bool) error {
	db := GetDB()
	_, err := db.Exec(
		"INSERT INTO threshold_events (threshold_percentage, triggered_at, gateway_paused) VALUES (?, ?, ?)",
		thresholdPercentage, time.Now(), gatewayPaused,
	)
	return err
}

// GetThresholdEvents retrieves recent threshold events
func GetThresholdEvents(limit int) ([]ThresholdEvent, error) {
	db := GetDB()
	query := `
        SELECT id, threshold_percentage, triggered_at, gateway_paused
        FROM threshold_events
        ORDER BY triggered_at DESC
        LIMIT ?
    `
	rows, err := db.Query(query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []ThresholdEvent
	for rows.Next() {
		event := ThresholdEvent{}
		if err := rows.Scan(&event.ID, &event.ThresholdPercentage, &event.TriggeredAt, &event.GatewayPaused); err != nil {
			return nil, err
		}
		events = append(events, event)
	}

	return events, rows.Err()
}

// LogBlockedRequest records one gateway-proxy request rejected for being
// over threshold (queue item #18's audit-log design — see schema.sql's
// comment on blocked_requests for why this replaced a literal replay
// queue). axis should be "session", "weekly", or "both".
func LogBlockedRequest(axis, method, path string) error {
	db := GetDB()
	_, err := db.Exec(
		"INSERT INTO blocked_requests (blocked_at, axis, method, path) VALUES (?, ?, ?, ?)",
		time.Now(), axis, method, path,
	)
	return err
}

// CountBlockedRequestsSince returns how many requests have been blocked
// since the given time — used to populate GatewayStatus.QueuedRequestCount
// with "how many attempts were turned away during the current blocked
// streak" (see GatewayManager.blockedSince in main.go).
func CountBlockedRequestsSince(since time.Time) (int, error) {
	db := GetDB()
	var count int
	err := db.QueryRow(
		"SELECT COUNT(*) FROM blocked_requests WHERE blocked_at >= ?",
		since,
	).Scan(&count)
	return count, err
}

// RecordProviderUsage logs one successful, non-streaming proxied request's
// token usage and cost against a provider (see schema.sql's provider_usage
// comment for why streaming/unrecognized-shape responses never call this).
func RecordProviderUsage(providerID, model string, inputTokens, outputTokens int64, costUSD float64, useCase string) error {
	db := GetDB()
	_, err := db.Exec(
		"INSERT INTO provider_usage (provider_id, model, input_tokens, output_tokens, cost_usd, recorded_at, use_case) VALUES (?, ?, ?, ?, ?, ?, ?)",
		providerID, model, inputTokens, outputTokens, costUSD, time.Now(), useCase,
	)
	return err
}

// ProviderUsageSummary is one aggregated (provider_id, model) row — powers
// the dashboard's cost-breakdown view and `spotusage usage providers`.
type ProviderUsageSummary struct {
	ProviderID   string  `json:"provider_id"`
	Model        string  `json:"model"`
	RequestCount int     `json:"request_count"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}

// GetProviderUsageSummary aggregates provider_usage rows recorded since the
// given time, grouped by (provider_id, model), ordered by highest cost
// first — the breakdown a user actually wants to see ("what's costing me
// the most"), not insertion or alphabetical order.
func GetProviderUsageSummary(since time.Time) ([]ProviderUsageSummary, error) {
	db := GetDB()
	rows, err := db.Query(
		`SELECT provider_id, model, COUNT(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), COALESCE(SUM(cost_usd),0)
		 FROM provider_usage
		 WHERE recorded_at >= ?
		 GROUP BY provider_id, model
		 ORDER BY SUM(cost_usd) DESC`,
		since,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var summaries []ProviderUsageSummary
	for rows.Next() {
		var s ProviderUsageSummary
		if err := rows.Scan(&s.ProviderID, &s.Model, &s.RequestCount, &s.InputTokens, &s.OutputTokens, &s.CostUSD); err != nil {
			return nil, err
		}
		summaries = append(summaries, s)
	}
	return summaries, rows.Err()
}

// RequestTrace is one row of request_log — see schema.sql's comment for
// why this exists alongside (not instead of) blocked_requests/provider_usage.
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

// RecordRequestTrace logs one gateway proxy request's outcome. Called
// asynchronously (see backend/tracing.go) so a DB hiccup never adds
// latency to the actual proxied response.
func RecordRequestTrace(t RequestTrace) error {
	db := GetDB()
	_, err := db.Exec(
		`INSERT INTO request_log (requested_at, provider_id, model, method, path, status_code, outcome, cache_hit, latency_ms)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		time.Now(), t.ProviderID, t.Model, t.Method, t.Path, t.StatusCode, t.Outcome, t.CacheHit, t.LatencyMs,
	)
	return err
}

// ListRequestTraces returns the most recent request_log rows (newest
// first), capped at limit — powers the dashboard/CLI request log viewer.
func ListRequestTraces(limit int) ([]RequestTrace, error) {
	if limit <= 0 {
		limit = 100
	}
	db := GetDB()
	rows, err := db.Query(
		`SELECT id, requested_at, provider_id, model, method, path, status_code, outcome, cache_hit, latency_ms
		 FROM request_log ORDER BY requested_at DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var traces []RequestTrace
	for rows.Next() {
		var t RequestTrace
		if err := rows.Scan(&t.ID, &t.RequestedAt, &t.ProviderID, &t.Model, &t.Method, &t.Path, &t.StatusCode, &t.Outcome, &t.CacheHit, &t.LatencyMs); err != nil {
			return nil, err
		}
		traces = append(traces, t)
	}
	return traces, rows.Err()
}

// PurgeRequestTracesOlderThan deletes request_log rows older than the
// given time — retention cleanup, called periodically (see main.go).
func PurgeRequestTracesOlderThan(cutoff time.Time) error {
	db := GetDB()
	_, err := db.Exec("DELETE FROM request_log WHERE requested_at < ?", cutoff)
	return err
}

// RequestOutcomeCount is one (provider, outcome) aggregate — request
// count and average latency — over some time window. Powers G-B2's
// /metrics endpoint.
type RequestOutcomeCount struct {
	ProviderID    string
	Outcome       string
	Count         int
	AvgLatencyMs  float64
	CacheHitCount int
}

// GetRequestOutcomeCounts aggregates request_log rows recorded since the
// given time, grouped by (provider_id, outcome).
func GetRequestOutcomeCounts(since time.Time) ([]RequestOutcomeCount, error) {
	db := GetDB()
	rows, err := db.Query(
		`SELECT provider_id, outcome, COUNT(*), COALESCE(AVG(latency_ms),0), SUM(CASE WHEN cache_hit THEN 1 ELSE 0 END)
		 FROM request_log
		 WHERE requested_at >= ?
		 GROUP BY provider_id, outcome`,
		since,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var counts []RequestOutcomeCount
	for rows.Next() {
		var c RequestOutcomeCount
		if err := rows.Scan(&c.ProviderID, &c.Outcome, &c.Count, &c.AvgLatencyMs, &c.CacheHitCount); err != nil {
			return nil, err
		}
		counts = append(counts, c)
	}
	return counts, rows.Err()
}

// UseCaseCostSummary is one aggregated use_case row — request count,
// tokens, and cost, regardless of which provider/model served it. Powers
// GET /api/usage/use-cases and `spotusage costs --by-use-case`.
type UseCaseCostSummary struct {
	UseCase      string  `json:"use_case"`
	RequestCount int     `json:"request_count"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}

// GetUseCaseCostSummary aggregates provider_usage rows recorded since the
// given time, grouped by use_case (empty string groups every untagged
// request together), ordered by highest cost first.
func GetUseCaseCostSummary(since time.Time) ([]UseCaseCostSummary, error) {
	db := GetDB()
	rows, err := db.Query(
		`SELECT use_case, COUNT(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), COALESCE(SUM(cost_usd),0)
		 FROM provider_usage
		 WHERE recorded_at >= ?
		 GROUP BY use_case
		 ORDER BY SUM(cost_usd) DESC`,
		since,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var summaries []UseCaseCostSummary
	for rows.Next() {
		var s UseCaseCostSummary
		if err := rows.Scan(&s.UseCase, &s.RequestCount, &s.InputTokens, &s.OutputTokens, &s.CostUSD); err != nil {
			return nil, err
		}
		summaries = append(summaries, s)
	}
	return summaries, rows.Err()
}

// GetTotalCostSince sums cost_usd across all provider_usage rows recorded
// since the given time — the aggregate a budget check needs, cheaper than
// pulling the full per-(provider,model) breakdown just to sum it client-side.
func GetTotalCostSince(since time.Time) (float64, error) {
	db := GetDB()
	var total float64
	err := db.QueryRow("SELECT COALESCE(SUM(cost_usd),0) FROM provider_usage WHERE recorded_at >= ?", since).Scan(&total)
	return total, err
}

// Data structures
type DailyUsage struct {
	Date                  string    `json:"date"`
	SessionPercentageUsed float64   `json:"session_percentage_used"`
	SessionTokensUsed     int64     `json:"session_tokens_used"`
	WeeklyPercentageUsed  float64   `json:"weekly_percentage_used"`
	WeeklyTokensUsed      int64     `json:"weekly_tokens_used"`
	RequestCount          int       `json:"request_count"`
	UpdatedAt             time.Time `json:"updated_at"`
}

type ThresholdEvent struct {
	ID                  int
	ThresholdPercentage int
	TriggeredAt         time.Time
	GatewayPaused       bool
}

type APIRequest struct {
	ID       int
	Body     string
	QueuedAt time.Time
	Status   string
}

// CronJob represents an autonomous work job (Tier 0 item 0.8)
type CronJob struct {
	ID             string     `json:"id"`
	Description    string     `json:"description"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
	TotalTasks     int        `json:"total_tasks"`
	CompletedTasks int        `json:"completed_tasks"`
	ErrorMessage   *string    `json:"error_message,omitempty"`
	// Priority orders the active-job queue: lower = higher priority (1 =
	// top). Set by InsertCronJob, reordered via SwapCronJobPriority.
	Priority int `json:"priority"`
	// CWD is the working directory the job's work belongs to. Only needed by
	// auto-dispatch, which starts a queued job from cold and therefore has no
	// session whose directory it could restore. Empty on jobs created before
	// the column existed, and on any client that doesn't send it.
	CWD string `json:"cwd,omitempty"`
}

// CronTask represents a single task within a cron job
type CronTask struct {
	ID              string     `json:"id"`
	JobID           string     `json:"job_id"`
	SequenceNumber  int        `json:"sequence_number"`
	Title           string     `json:"title"`
	Status          string     `json:"status"`
	ClaudeSessionID *string    `json:"claude_session_id,omitempty"`
	ResumeAt        *time.Time `json:"resume_at,omitempty"`
	AttentionNeeded bool       `json:"attention_needed"`
	CreatedAt       time.Time  `json:"created_at"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	CompletedAt     *time.Time `json:"completed_at,omitempty"`
	ErrorMessage    *string    `json:"error_message,omitempty"`
}

// PausedSession represents a Claude Code session that got blocked by the
// UserPromptSubmit hook (spotusage hook check, cli/cmd/hook.go) and is
// waiting to be automatically resumed by backend/session_watcher.go once
// resume_at passes — see paused_sessions in schema.sql for the full
// design rationale (why this exists separately from cron_tasks).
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
