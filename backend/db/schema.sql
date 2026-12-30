-- Configuration table: stores threshold, enabled state, model mappings, etc.
CREATE TABLE IF NOT EXISTS config (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

-- Daily usage tracking. percentage_used/tokens_used are the SESSION (5h)
-- axis (original column names, kept for compatibility with any existing
-- rows); weekly_* were added later — see db.go's Init() migration for how
-- an existing table on disk picks these up without losing data.
CREATE TABLE IF NOT EXISTS daily_usage (
    date TEXT PRIMARY KEY,
    percentage_used REAL NOT NULL,
    tokens_used INTEGER DEFAULT 0,
    requests_count INTEGER DEFAULT 0,
    weekly_percentage_used REAL DEFAULT -1,
    weekly_tokens_used INTEGER DEFAULT 0,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

-- Threshold events log: when thresholds are crossed
CREATE TABLE IF NOT EXISTS threshold_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    threshold_percentage INTEGER NOT NULL,
    triggered_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    gateway_paused BOOLEAN DEFAULT 0
);

-- Blocked-request audit log (queue item #18). Not a literal replay queue —
-- by the time a request is rejected with 429, its original HTTP connection
-- is already closed, so there's nothing to "drain" and replay later. This
-- is an audit trail instead: how many requests got turned away, on which
-- axis, and when — useful for the user to see, useless to try to resume.
-- No request body stored: it isn't needed for an audit count and could
-- contain prompt content, the same "don't let sensitive content ride along
-- with routine bookkeeping" instinct behind the debug-bundle redaction fix.
CREATE TABLE IF NOT EXISTS blocked_requests (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    blocked_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    axis TEXT NOT NULL CHECK(axis IN ('session', 'weekly', 'both')),
    method TEXT NOT NULL,
    path TEXT NOT NULL
);

-- Credentials store (for reference, actual storage in Keychain)
CREATE TABLE IF NOT EXISTS credentials (
    key TEXT PRIMARY KEY,
    encrypted_value TEXT NOT NULL,
    validated_at TIMESTAMP
);

-- Create indexes for faster queries
CREATE INDEX IF NOT EXISTS idx_daily_usage_date ON daily_usage(date);
CREATE INDEX IF NOT EXISTS idx_threshold_events_date ON threshold_events(triggered_at);
CREATE INDEX IF NOT EXISTS idx_blocked_requests_blocked_at ON blocked_requests(blocked_at);

-- Autonomous work scheduler: job tracking
CREATE TABLE IF NOT EXISTS cron_jobs (
    id TEXT PRIMARY KEY,
    description TEXT NOT NULL,
    status TEXT NOT NULL CHECK(status IN ('queued','running','sleeping','waiting_permission','waiting_input','completed','error')),
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    started_at TIMESTAMP,
    completed_at TIMESTAMP,
    total_tasks INTEGER DEFAULT 0,
    completed_tasks INTEGER DEFAULT 0,
    error_message TEXT,
    -- Queue position: lower = higher priority (1 = top of queue). Set by
    -- InsertCronJob (backend/db/cron.go) to one past the current max, never
    -- left to the caller, so there's never a gap or collision. Reordered via
    -- SwapCronJobPriority (PATCH /api/cron/jobs/{id}/priority).
    priority INTEGER NOT NULL DEFAULT 0
);

-- Autonomous work scheduler: task queue within a job
CREATE TABLE IF NOT EXISTS cron_tasks (
    id TEXT PRIMARY KEY,
    job_id TEXT NOT NULL REFERENCES cron_jobs(id) ON DELETE CASCADE,
    sequence_number INTEGER NOT NULL,
    title TEXT NOT NULL,
    status TEXT NOT NULL CHECK(status IN ('queued','running','sleeping','waiting_permission','waiting_input','done','error')),
    claude_session_id TEXT,
    resume_at TIMESTAMP,
    attention_needed BOOLEAN DEFAULT 0,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    started_at TIMESTAMP,
    completed_at TIMESTAMP,
    error_message TEXT
);

-- Indexes for cron tables
CREATE INDEX IF NOT EXISTS idx_cron_jobs_status ON cron_jobs(status);
CREATE INDEX IF NOT EXISTS idx_cron_jobs_priority ON cron_jobs(priority);
CREATE INDEX IF NOT EXISTS idx_cron_tasks_job_id ON cron_tasks(job_id);
CREATE INDEX IF NOT EXISTS idx_cron_tasks_resume_at ON cron_tasks(resume_at) WHERE status = 'sleeping';

-- Automatic session resume (gated behind Config.AutoResumeSessionsEnabled,
-- default false): registered by the UserPromptSubmit hook the moment it
-- blocks a prompt (spotusage hook check, cli/cmd/hook.go), resumed by
-- backend/session_watcher.go once resume_at passes. Deliberately separate
-- from cron_tasks — this tracks ANY blocked session, not just ones
-- explicitly registered through the /cron skill, so it carries none of
-- cron_tasks' job/task semantics (sequence_number, job_id FK,
-- attention_needed). session_id as the primary key means a session that
-- gets resumed and later blocks again just upserts the same row rather
-- than accumulating history — that's all this feature needs.
CREATE TABLE IF NOT EXISTS paused_sessions (
    session_id TEXT PRIMARY KEY,
    cwd TEXT,
    blocked_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    resume_at TIMESTAMP,
    axis TEXT,
    status TEXT NOT NULL CHECK(status IN ('blocked','resumed','error')) DEFAULT 'blocked',
    resumed_at TIMESTAMP,
    error_message TEXT
);
CREATE INDEX IF NOT EXISTS idx_paused_sessions_resume_at ON paused_sessions(resume_at) WHERE status = 'blocked';

-- Gateway auth tokens: server-side record of every JWT minted by
-- POST /api/auth/token (see backend/auth.go), keyed by the "jti" claim
-- embedded in the signed token. The JWT's signature+expiry alone would be
-- enough to *authenticate* a request, but gives no way to revoke a single
-- token early, cap how many are concurrently active, or show "registered
-- connections" on the portal — this table is what makes those possible,
-- the same way any real API gateway (Kong, Tyk, LiteLLM) tracks issued
-- keys server-side even when the key itself is self-contained.
CREATE TABLE IF NOT EXISTS gateway_tokens (
    id TEXT PRIMARY KEY,           -- the JWT's "jti" claim
    label TEXT NOT NULL DEFAULT '',
    issued_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at TIMESTAMP NOT NULL,
    revoked BOOLEAN NOT NULL DEFAULT 0,
    last_used_at TIMESTAMP,
    request_count INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_gateway_tokens_expires_at ON gateway_tokens(expires_at);

-- Per-provider usage/cost log (G-A4, SpotGateway roadmap). One row per
-- non-streaming, successful (2xx) proxied request whose provider reported
-- token usage in its response body (see backend/cost.go's
-- extractUsageTokens — each provider shapes this field differently, so
-- extraction is best-effort: streaming responses and providers with no
-- recognized usage shape simply aren't recorded, rather than blocking the
-- response or guessing). cost_usd is computed from Config.Providers'
-- optional Pricing at record time (0 if pricing wasn't configured for that
-- provider) — pricing changes over time and per-plan, so this snapshots
-- the rate actually used rather than recomputing historical rows if
-- pricing config changes later.
CREATE TABLE IF NOT EXISTS provider_usage (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    provider_id TEXT NOT NULL,
    model TEXT NOT NULL,
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    cost_usd REAL NOT NULL DEFAULT 0,
    recorded_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    -- use_case (G-B4): caller-supplied tag from the X-SpotUsage-Use-Case
    -- request header, for cost breakdown by feature/call-site rather than
    -- just provider+model. Empty for untagged requests.
    use_case TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_provider_usage_recorded_at ON provider_usage(recorded_at);
CREATE INDEX IF NOT EXISTS idx_provider_usage_provider_id ON provider_usage(provider_id);

-- Per-request trace log (G-B1, SpotGateway roadmap). One row per gateway
-- proxy request, covering every outcome (blocked, auth-rejected, cache hit,
-- proxied success/failure) — not just the successful-and-recorded-for-cost
-- subset provider_usage covers (that table only has token/cost data for
-- non-streaming 2xx responses; this one is the full "what happened to
-- every request" trail, no request/response bodies stored — see
-- blocked_requests' schema comment for the same "audit trail, not a body
-- dump" reasoning, doubly true here since prompt content could be
-- sensitive). Always recorded (no enable/disable toggle), same as
-- blocked_requests — this is passive observability with no behavioral
-- side effect, unlike caching/retries which change response semantics and
-- so stayed opt-in.
CREATE TABLE IF NOT EXISTS request_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    requested_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    provider_id TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    method TEXT NOT NULL,
    path TEXT NOT NULL,
    status_code INTEGER NOT NULL,
    outcome TEXT NOT NULL, -- 'proxied', 'cache_hit', 'blocked', 'auth_rejected', 'invalid_request', 'service_unavailable'
    cache_hit BOOLEAN NOT NULL DEFAULT 0,
    latency_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_request_log_requested_at ON request_log(requested_at);

-- Multi-tenancy foundation (G-C1, SpotGateway roadmap Tier C). Dormant by
-- default — see Config.MultiTenancyEnabled — spotUsage remains a
-- single-user local gateway with loopback-only trust until this is
-- explicitly turned on; no existing endpoint reads these tables yet. This
-- is the schema/DB-layer increment only: org -> team -> user hierarchy and
-- membership, laying the ground for RBAC/auth middleware/workspace
-- isolation to build on in later Tier C work, without committing to their
-- design prematurely.
CREATE TABLE IF NOT EXISTS orgs (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS teams (
    id TEXT PRIMARY KEY,
    org_id TEXT NOT NULL REFERENCES orgs(id),
    name TEXT NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_teams_org_id ON teams(org_id);

CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    org_id TEXT NOT NULL REFERENCES orgs(id),
    email TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_users_org_id ON users(org_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_org_email ON users(org_id, email);

-- role is a plain string, not an enum/FK, deliberately: RBAC's actual role
-- set (OrgAdmin/TeamManager/TeamMember/TeamViewer per the roadmap) is a
-- separate Tier C item (G-C2) that hasn't landed yet — this table just
-- records membership, not permissions, so it doesn't need to guess at a
-- role vocabulary the enforcement layer hasn't defined.
CREATE TABLE IF NOT EXISTS team_memberships (
    team_id TEXT NOT NULL REFERENCES teams(id),
    user_id TEXT NOT NULL REFERENCES users(id),
    role TEXT NOT NULL DEFAULT 'member',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (team_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_team_memberships_user_id ON team_memberships(user_id);
