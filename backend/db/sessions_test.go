package db

import (
	"path/filepath"
	"testing"
	"time"
)

// TestUpsertPausedSessionIsIdempotent guards the core invariant that makes
// session_id a safe primary key: registering the same session twice
// (e.g. it hits the hook on consecutive blocked prompts before quota
// resets) updates the one row rather than erroring or duplicating.
func TestUpsertPausedSessionIsIdempotent(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	resumeAt1 := time.Now().UTC().Add(1 * time.Hour)
	if err := UpsertPausedSession("session-abc", "/Users/x/repo", &resumeAt1, "session"); err != nil {
		t.Fatalf("first UpsertPausedSession failed: %v", err)
	}

	resumeAt2 := time.Now().UTC().Add(2 * time.Hour)
	if err := UpsertPausedSession("session-abc", "/Users/x/repo", &resumeAt2, "weekly"); err != nil {
		t.Fatalf("second UpsertPausedSession failed: %v", err)
	}

	sessions, err := ListPausedSessions()
	if err != nil {
		t.Fatalf("ListPausedSessions failed: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 row after upserting the same session_id twice, got %d", len(sessions))
	}
	if sessions[0].Axis != "weekly" {
		t.Errorf("expected the second upsert's axis (%q) to win, got %q", "weekly", sessions[0].Axis)
	}
}

// TestUpsertPausedSessionResetsResumedToBlocked guards a specific case: a
// session that was already resumed (status='resumed') and later blocks
// again must flip back to 'blocked' — the hook only calls this endpoint
// when it's actually blocking, so a fresh call always means a fresh
// block, never a stale leftover 'resumed' status.
func TestUpsertPausedSessionResetsResumedToBlocked(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	resumeAt := time.Now().UTC().Add(-1 * time.Minute)
	if err := UpsertPausedSession("session-xyz", "", &resumeAt, "session"); err != nil {
		t.Fatalf("UpsertPausedSession failed: %v", err)
	}
	if err := MarkPausedSessionResumed("session-xyz"); err != nil {
		t.Fatalf("MarkPausedSessionResumed failed: %v", err)
	}

	// Same session hits the block again, later.
	newResumeAt := time.Now().UTC().Add(1 * time.Hour)
	if err := UpsertPausedSession("session-xyz", "", &newResumeAt, "session"); err != nil {
		t.Fatalf("second UpsertPausedSession failed: %v", err)
	}

	sessions, err := ListPausedSessions()
	if err != nil {
		t.Fatalf("ListPausedSessions failed: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 row, got %d", len(sessions))
	}
	if sessions[0].Status != "blocked" {
		t.Errorf("expected status 'blocked' after a fresh block event, got %q", sessions[0].Status)
	}
}

// TestListDuePausedSessionsDatetimeComparison guards against reintroducing
// the exact bug ListDueSleepingCronTasks already hit and fixed this
// session (see cron_watcher_timezone_test.go): resume_at is stored as TEXT
// with a timezone offset, and SQLite's raw "<=" on TEXT is lexicographic,
// not a real datetime comparison. Pins that ListDuePausedSessions finds a
// session whose resume_at has genuinely passed.
func TestListDuePausedSessionsDatetimeComparison(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	resumeAt := time.Now().UTC().Add(-1 * time.Minute)
	if err := UpsertPausedSession("session-due", "", &resumeAt, "session"); err != nil {
		t.Fatalf("UpsertPausedSession failed: %v", err)
	}

	due, err := ListDuePausedSessions(time.Now().UTC())
	if err != nil {
		t.Fatalf("ListDuePausedSessions failed: %v", err)
	}

	found := false
	for _, s := range due {
		if s.SessionID == "session-due" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected session-due (resume_at 1 min ago) to be found, but ListDuePausedSessions returned %d sessions", len(due))
	}
}

// TestListDuePausedSessionsExcludesCronOwnedSessions guards the dedup
// rule: a session_id that's also the claude_session_id of a currently
// sleeping cron_task belongs to /cron's own watcher (which uses a
// job-aware resume prompt) — the session watcher must not also try to
// resume it, or two processes would race against the same session.
func TestListDuePausedSessionsExcludesCronOwnedSessions(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	sharedSessionID := "session-shared"

	// Register it as a paused session (as if the hook had fired for it).
	resumeAt := time.Now().UTC().Add(-1 * time.Minute)
	if err := UpsertPausedSession(sharedSessionID, "", &resumeAt, "session"); err != nil {
		t.Fatalf("UpsertPausedSession failed: %v", err)
	}

	// Also register it as a sleeping cron_task's session — this is the
	// case that should take priority and exclude it from this watcher.
	job := &CronJob{
		ID:          GenerateCronID(),
		Description: "test job",
		Status:      "running",
		CreatedAt:   time.Now().UTC(),
	}
	if err := InsertCronJob(job); err != nil {
		t.Fatalf("InsertCronJob failed: %v", err)
	}
	task := &CronTask{
		ID:             GenerateCronID(),
		JobID:          job.ID,
		SequenceNumber: 1,
		Title:          "test task",
		Status:         "sleeping",
		CreatedAt:      time.Now().UTC(),
	}
	if err := InsertCronTask(task); err != nil {
		t.Fatalf("InsertCronTask failed: %v", err)
	}
	if err := UpdateCronTaskStatus(task.ID, "sleeping", &resumeAt, sharedSessionID, ""); err != nil {
		t.Fatalf("UpdateCronTaskStatus failed: %v", err)
	}

	due, err := ListDuePausedSessions(time.Now().UTC())
	if err != nil {
		t.Fatalf("ListDuePausedSessions failed: %v", err)
	}
	for _, s := range due {
		if s.SessionID == sharedSessionID {
			t.Errorf("expected %s to be excluded (owned by a sleeping cron_task), but it was in the due list", sharedSessionID)
		}
	}
}
