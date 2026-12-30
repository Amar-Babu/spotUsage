package db

import (
	"database/sql"
	"time"
)

// UpsertPausedSession records that sessionID just got blocked (or refreshes
// its resume time if it was already tracked). Unconditionally resets
// status to 'blocked' on conflict — the caller (spotusage hook check) only
// invokes this when actually blocking, so a fresh call always means a
// fresh block, even if the row was previously 'resumed' from an earlier
// cycle.
func UpsertPausedSession(sessionID, cwd string, resumeAt *time.Time, axis string) error {
	db := GetDB()
	_, err := db.Exec(
		`INSERT INTO paused_sessions (session_id, cwd, blocked_at, resume_at, axis, status)
		 VALUES (?, ?, CURRENT_TIMESTAMP, ?, ?, 'blocked')
		 ON CONFLICT(session_id) DO UPDATE SET
		   cwd = excluded.cwd,
		   blocked_at = CURRENT_TIMESTAMP,
		   resume_at = excluded.resume_at,
		   axis = excluded.axis,
		   status = 'blocked'`,
		sessionID, cwd, resumeAt, axis,
	)
	return err
}

// ListPausedSessions retrieves all tracked paused sessions, most recently
// blocked first. Used by `spotusage sessions status`.
func ListPausedSessions() ([]PausedSession, error) {
	db := GetDB()
	rows, err := db.Query(
		`SELECT session_id, cwd, blocked_at, resume_at, axis, status, resumed_at, error_message
		 FROM paused_sessions ORDER BY blocked_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []PausedSession
	for rows.Next() {
		s := PausedSession{}
		var cwd sql.NullString
		if err := rows.Scan(
			&s.SessionID, &cwd, &s.BlockedAt, &s.ResumeAt, &s.Axis, &s.Status, &s.ResumedAt, &s.ErrorMessage,
		); err != nil {
			return nil, err
		}
		s.Cwd = cwd.String
		sessions = append(sessions, s)
	}

	return sessions, rows.Err()
}

// ListDuePausedSessions retrieves blocked sessions whose resume_at has
// passed — used by the session watcher's poll loop. Same datetime()
// wrapping as ListDueSleepingCronTasks (backend/db/cron.go) for the same
// reason: resume_at is stored as TEXT with a timezone offset, and SQLite's
// "<=" on TEXT is lexicographic, not a real datetime compare — this exact
// bug was already hit and fixed once this session for cron_tasks; wrapping
// both sides in datetime() here from the start avoids reintroducing it.
//
// Excludes any session_id that's also the claude_session_id of a currently
// sleeping cron_task: that session is already /cron's to resume (with its
// job-aware resume prompt) — this watcher shouldn't race /cron's own
// watcher to spawn a second process against the same session.
func ListDuePausedSessions(now time.Time) ([]PausedSession, error) {
	db := GetDB()
	rows, err := db.Query(
		`SELECT session_id, cwd, blocked_at, resume_at, axis, status, resumed_at, error_message
		 FROM paused_sessions
		 WHERE status = 'blocked' AND resume_at IS NOT NULL AND datetime(resume_at) <= datetime(?)
		   AND session_id NOT IN (
		       SELECT claude_session_id FROM cron_tasks
		       WHERE status = 'sleeping' AND claude_session_id IS NOT NULL
		   )
		 ORDER BY resume_at ASC`,
		now,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []PausedSession
	for rows.Next() {
		s := PausedSession{}
		var cwd sql.NullString
		if err := rows.Scan(
			&s.SessionID, &cwd, &s.BlockedAt, &s.ResumeAt, &s.Axis, &s.Status, &s.ResumedAt, &s.ErrorMessage,
		); err != nil {
			return nil, err
		}
		s.Cwd = cwd.String
		sessions = append(sessions, s)
	}

	return sessions, rows.Err()
}

// MarkPausedSessionResumed marks a session as successfully resumed.
func MarkPausedSessionResumed(sessionID string) error {
	db := GetDB()
	_, err := db.Exec(
		`UPDATE paused_sessions SET status = 'resumed', resumed_at = CURRENT_TIMESTAMP WHERE session_id = ?`,
		sessionID,
	)
	return err
}

// MarkPausedSessionError marks a session's resume attempt as failed (e.g.
// the claude CLI process failed to spawn).
func MarkPausedSessionError(sessionID, errMsg string) error {
	db := GetDB()
	_, err := db.Exec(
		`UPDATE paused_sessions SET status = 'error', error_message = ? WHERE session_id = ?`,
		errMsg, sessionID,
	)
	return err
}
