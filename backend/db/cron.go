package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"
)

// GenerateCronID returns a 16-byte crypto/rand hex string for job/task IDs.
// No UUID dependency exists in go.mod today (minimal-deps ethos), so we use
// raw crypto/rand instead.
func GenerateCronID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString(b[:8]) // fallback to 8 bytes on error
	}
	return hex.EncodeToString(b)
}

// activeCronJobStatuses are the statuses that count toward the 5-job queue
// limit and appear in "active" job lists — matching exactly the set
// frontend/src/App.tsx's activeJobsCount and Jobs.tsx's `active` filter
// already use, so "active" means the same thing everywhere in this codebase.
var activeCronJobStatuses = []string{"queued", "running", "sleeping", "waiting_permission", "waiting_input"}

// MaxActiveCronJobs caps how many jobs can be active (queued or in progress)
// at once — the queue depth requested for the priority-queue feature.
const MaxActiveCronJobs = 5

// InsertCronJob adds a new cron job to the database. If job.Priority is
// unset (0), it's assigned one past the current max priority — i.e.
// appended to the end of the queue — so the caller never has to compute
// this itself and there's never a gap or collision.
func InsertCronJob(job *CronJob) error {
	db := GetDB()
	if job.Priority == 0 {
		var maxPriority sql.NullInt64
		if err := db.QueryRow(`SELECT MAX(priority) FROM cron_jobs`).Scan(&maxPriority); err != nil {
			return err
		}
		job.Priority = int(maxPriority.Int64) + 1
	}
	_, err := db.Exec(
		`INSERT INTO cron_jobs (id, description, status, created_at, total_tasks, completed_tasks, priority, cwd)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		job.ID, job.Description, job.Status, job.CreatedAt, job.TotalTasks, job.CompletedTasks, job.Priority, job.CWD,
	)
	return err
}

// DeleteCronJob removes a job and all its tasks. Explicitly deletes
// cron_tasks first rather than relying on the schema's
// "ON DELETE CASCADE" — this connection never sets
// "PRAGMA foreign_keys = ON" (SQLite defaults it off), so that constraint
// is declared but not actually enforced; deleting only the parent row
// would silently leave orphaned task rows behind.
func DeleteCronJob(id string) error {
	db := GetDB()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM cron_tasks WHERE job_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM cron_jobs WHERE id = ?`, id); err != nil {
		return err
	}

	return tx.Commit()
}

// GetCronJob retrieves a cron job by ID. Returns nil, nil if not found.
func GetCronJob(id string) (*CronJob, error) {
	db := GetDB()
	job := &CronJob{}
	err := db.QueryRow(
		`SELECT id, description, status, created_at, started_at, completed_at,
		        total_tasks, completed_tasks, error_message, priority, cwd
		 FROM cron_jobs WHERE id = ?`,
		id,
	).Scan(
		&job.ID, &job.Description, &job.Status, &job.CreatedAt, &job.StartedAt, &job.CompletedAt,
		&job.TotalTasks, &job.CompletedTasks, &job.ErrorMessage, &job.Priority, &job.CWD,
	)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	return job, err
}

// ListCronJobs retrieves all cron jobs in queue order: priority ascending
// (1 = top of queue), then created_at ascending to break ties.
func ListCronJobs() ([]CronJob, error) {
	db := GetDB()
	rows, err := db.Query(
		`SELECT id, description, status, created_at, started_at, completed_at,
		        total_tasks, completed_tasks, error_message, priority, cwd
		 FROM cron_jobs ORDER BY priority ASC, created_at ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []CronJob
	for rows.Next() {
		job := CronJob{}
		if err := rows.Scan(
			&job.ID, &job.Description, &job.Status, &job.CreatedAt, &job.StartedAt, &job.CompletedAt,
			&job.TotalTasks, &job.CompletedTasks, &job.ErrorMessage, &job.Priority, &job.CWD,
		); err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}

	return jobs, rows.Err()
}

// CountActiveCronJobs returns how many jobs are currently in an active
// status (see activeCronJobStatuses) — used to enforce MaxActiveCronJobs.
func CountActiveCronJobs() (int, error) {
	db := GetDB()
	placeholders := make([]interface{}, len(activeCronJobStatuses))
	query := `SELECT COUNT(*) FROM cron_jobs WHERE status IN (`
	for i, s := range activeCronJobStatuses {
		if i > 0 {
			query += ","
		}
		query += "?"
		placeholders[i] = s
	}
	query += ")"

	var count int
	err := db.QueryRow(query, placeholders...).Scan(&count)
	return count, err
}

// SwapCronJobPriority moves a job up or down one position in the active
// queue by swapping its priority with its immediate neighbor's. Only
// considers active jobs (see activeCronJobStatuses) as neighbors — a
// completed/errored job's stale priority value shouldn't block reordering
// jobs that are still actually queued. Returns an error if the job has no
// neighbor in that direction (already at the top/bottom of the queue).
func SwapCronJobPriority(jobID, direction string) error {
	if direction != "up" && direction != "down" {
		return fmt.Errorf("invalid direction %q, want \"up\" or \"down\"", direction)
	}

	// Read the current queue BEFORE opening a transaction: this connection
	// pool is capped at 1 (SetMaxOpenConns(1), db.go — SQLite best practice
	// for a local file), so a transaction started via db.Begin() holds the
	// only connection. Calling ListCronJobs() (which needs its own
	// connection from the same pool) while that transaction is open would
	// block forever waiting for a connection that will never free up.
	jobs, err := ListCronJobs()
	if err != nil {
		return err
	}

	var active []CronJob
	for _, j := range jobs {
		for _, s := range activeCronJobStatuses {
			if j.Status == s {
				active = append(active, j)
				break
			}
		}
	}

	idx := -1
	for i, j := range active {
		if j.ID == jobID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("job %s is not in the active queue (already completed/errored, or doesn't exist)", jobID)
	}

	var neighborIdx int
	if direction == "up" {
		if idx == 0 {
			return fmt.Errorf("job %s is already at the top of the queue", jobID)
		}
		neighborIdx = idx - 1
	} else {
		if idx == len(active)-1 {
			return fmt.Errorf("job %s is already at the bottom of the queue", jobID)
		}
		neighborIdx = idx + 1
	}

	job, neighbor := active[idx], active[neighborIdx]

	db := GetDB()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE cron_jobs SET priority = ? WHERE id = ?`, neighbor.Priority, job.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE cron_jobs SET priority = ? WHERE id = ?`, job.Priority, neighbor.ID); err != nil {
		return err
	}

	return tx.Commit()
}

// UpdateCronJobProgress updates the total_tasks/completed_tasks counts and
// status of a job. totalTasks should be the live count of the job's task
// rows (e.g. len(tasks) from ListCronTasksForJob) so this column never
// drifts from what actually exists — previously only completed_tasks/status
// were persisted here while total_tasks was set on an in-memory struct and
// silently dropped, leaving it stuck at 0 forever after job creation (seen
// live as "4/0" task progress in the tray).
func UpdateCronJobProgress(id string, totalTasks, completedTasks int, status string) error {
	db := GetDB()
	_, err := db.Exec(
		`UPDATE cron_jobs SET total_tasks = ?, completed_tasks = ?, status = ? WHERE id = ?`,
		totalTasks, completedTasks, status, id,
	)
	return err
}

// UpdateCronJobStatus sets a job's status without touching its task counts,
// for callers that change only lifecycle state (auto-dispatch starting a job,
// or recording why starting it failed).
//
// started_at is stamped on the first transition into "running" and never
// overwritten afterwards, so a job resumed several times still reports when it
// originally began rather than when it last woke up. errMsg is written only
// when non-empty, so clearing status doesn't erase a previously recorded
// failure reason.
func UpdateCronJobStatus(id, status, errMsg string) error {
	db := GetDB()
	_, err := db.Exec(
		`UPDATE cron_jobs
		    SET status = ?,
		        started_at = CASE
		            WHEN ? = 'running' AND started_at IS NULL THEN ?
		            ELSE started_at END,
		        error_message = CASE
		            WHEN ? != '' THEN ?
		            ELSE error_message END
		  WHERE id = ?`,
		status, status, time.Now().UTC(), errMsg, errMsg, id,
	)
	return err
}

// InsertCronTask adds a new cron task to the database.
func InsertCronTask(task *CronTask) error {
	db := GetDB()
	_, err := db.Exec(
		`INSERT INTO cron_tasks
		 (id, job_id, sequence_number, title, status, created_at, attention_needed)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		task.ID, task.JobID, task.SequenceNumber, task.Title, task.Status,
		task.CreatedAt, task.AttentionNeeded,
	)
	return err
}

// GetCronTask retrieves a cron task by ID. Returns nil, nil if not found.
func GetCronTask(id string) (*CronTask, error) {
	db := GetDB()
	task := &CronTask{}
	err := db.QueryRow(
		`SELECT id, job_id, sequence_number, title, status, claude_session_id,
		        resume_at, attention_needed, created_at, started_at, completed_at, error_message
		 FROM cron_tasks WHERE id = ?`,
		id,
	).Scan(
		&task.ID, &task.JobID, &task.SequenceNumber, &task.Title, &task.Status,
		&task.ClaudeSessionID, &task.ResumeAt, &task.AttentionNeeded,
		&task.CreatedAt, &task.StartedAt, &task.CompletedAt, &task.ErrorMessage,
	)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	return task, err
}

// ListActiveCronTasksForJob retrieves only in-progress tasks for a job —
// 'done' and 'error' are excluded entirely (use ListCronTaskHistoryForJob
// for those). Ordered active-group first (running, queued), then
// paused-group (sleeping, waiting_permission, waiting_input), then
// sequence_number within each group — so the task the user actually cares
// about right now is always at the top, regardless of when it was created.
// This is what the task list UI/CLI shows by default; keeping completed
// tasks out of this view (not just visually collapsed) is the point —
// a long-running job accumulates dozens of 'done' rows that are pure
// clutter for "what's happening right now."
func ListActiveCronTasksForJob(jobID string) ([]CronTask, error) {
	db := GetDB()
	rows, err := db.Query(
		`SELECT id, job_id, sequence_number, title, status, claude_session_id,
		        resume_at, attention_needed, created_at, started_at, completed_at, error_message
		 FROM cron_tasks
		 WHERE job_id = ? AND status NOT IN ('done', 'error')
		 ORDER BY
		   CASE status
		     WHEN 'running' THEN 0
		     WHEN 'queued' THEN 0
		     WHEN 'sleeping' THEN 1
		     WHEN 'waiting_permission' THEN 1
		     WHEN 'waiting_input' THEN 1
		     ELSE 2
		   END,
		   sequence_number`,
		jobID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tasks []CronTask
	for rows.Next() {
		task := CronTask{}
		if err := rows.Scan(
			&task.ID, &task.JobID, &task.SequenceNumber, &task.Title, &task.Status,
			&task.ClaudeSessionID, &task.ResumeAt, &task.AttentionNeeded,
			&task.CreatedAt, &task.StartedAt, &task.CompletedAt, &task.ErrorMessage,
		); err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}

	return tasks, rows.Err()
}

// ListCronTaskHistoryForJob retrieves completed ('done' or 'error') tasks
// for a job, most recently completed first — the counterpart to
// ListActiveCronTasksForJob, for a separate "history" view rather than
// cluttering the active task list.
func ListCronTaskHistoryForJob(jobID string) ([]CronTask, error) {
	db := GetDB()
	rows, err := db.Query(
		`SELECT id, job_id, sequence_number, title, status, claude_session_id,
		        resume_at, attention_needed, created_at, started_at, completed_at, error_message
		 FROM cron_tasks
		 WHERE job_id = ? AND status IN ('done', 'error')
		 ORDER BY completed_at DESC, sequence_number DESC`,
		jobID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tasks []CronTask
	for rows.Next() {
		task := CronTask{}
		if err := rows.Scan(
			&task.ID, &task.JobID, &task.SequenceNumber, &task.Title, &task.Status,
			&task.ClaudeSessionID, &task.ResumeAt, &task.AttentionNeeded,
			&task.CreatedAt, &task.StartedAt, &task.CompletedAt, &task.ErrorMessage,
		); err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}

	return tasks, rows.Err()
}

// ListCronTasksForJob retrieves ALL tasks for a job (including completed
// ones), ordered by sequence_number. Used internally where the full,
// gap-free sequence matters — e.g. handleCreateCronTask computing the next
// sequence number. For display purposes (task list UI/CLI), use
// ListActiveCronTasksForJob / ListCronTaskHistoryForJob instead, which
// split out completed tasks rather than mixing them into one long list.
func ListCronTasksForJob(jobID string) ([]CronTask, error) {
	db := GetDB()
	rows, err := db.Query(
		`SELECT id, job_id, sequence_number, title, status, claude_session_id,
		        resume_at, attention_needed, created_at, started_at, completed_at, error_message
		 FROM cron_tasks WHERE job_id = ? ORDER BY sequence_number`,
		jobID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tasks []CronTask
	for rows.Next() {
		task := CronTask{}
		if err := rows.Scan(
			&task.ID, &task.JobID, &task.SequenceNumber, &task.Title, &task.Status,
			&task.ClaudeSessionID, &task.ResumeAt, &task.AttentionNeeded,
			&task.CreatedAt, &task.StartedAt, &task.CompletedAt, &task.ErrorMessage,
		); err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}

	return tasks, rows.Err()
}

// UpdateCronTaskStatus updates a task's status, resume_at time, session ID, and error message.
// Uses COALESCE on session_id to preserve existing values when empty string is passed.
func UpdateCronTaskStatus(id, status string, resumeAt *time.Time, sessionID, errMsg string) error {
	db := GetDB()
	_, err := db.Exec(
		`UPDATE cron_tasks
		 SET status = ?, resume_at = ?, claude_session_id = COALESCE(NULLIF(?, ''), claude_session_id),
		     error_message = ?
		 WHERE id = ?`,
		status, resumeAt, sessionID, errMsg, id,
	)
	return err
}

// SetCronTaskAttention marks a task as needing (or not needing) user attention.
func SetCronTaskAttention(id string, needed bool) error {
	db := GetDB()
	_, err := db.Exec(
		`UPDATE cron_tasks SET attention_needed = ? WHERE id = ?`,
		needed, id,
	)
	return err
}

// ListDueSleepingCronTasks retrieves all sleeping tasks whose resume_at time has passed.
// Used by the watcher (Milestone B) to poll for tasks ready to resume.
// CRITICAL: resume_at is stored as TEXT with timezone offset (e.g. "2026-07-17
// 04:00:00+00:00"). SQLite does lexicographic string comparison by default, not
// datetime comparison. Wrapping both in datetime() forces proper datetime
// comparison. Without this, a stored "04:00:00+00:00" (UTC) never matches "02:57
// local" even though 02:57 PDT = 09:57 UTC, which is after 04:00 UTC. This bug
// prevented the watcher from ever waking sleeping tasks. Confirmed live: a task
// with resume_at 2026-07-17T04:00:00Z never woke when current time passed it.
func ListDueSleepingCronTasks(now time.Time) ([]CronTask, error) {
	db := GetDB()
	rows, err := db.Query(
		`SELECT id, job_id, sequence_number, title, status, claude_session_id,
		        resume_at, attention_needed, created_at, started_at, completed_at, error_message
		 FROM cron_tasks
		 WHERE status = 'sleeping' AND resume_at IS NOT NULL AND datetime(resume_at) <= datetime(?)
		 ORDER BY resume_at ASC`,
		now,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tasks []CronTask
	for rows.Next() {
		task := CronTask{}
		if err := rows.Scan(
			&task.ID, &task.JobID, &task.SequenceNumber, &task.Title, &task.Status,
			&task.ClaudeSessionID, &task.ResumeAt, &task.AttentionNeeded,
			&task.CreatedAt, &task.StartedAt, &task.CompletedAt, &task.ErrorMessage,
		); err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}

	return tasks, rows.Err()
}
