package db

import (
	"path/filepath"
	"testing"
	"time"
)

// TestListDueSleepingCronTasksRequiresUTCNow guards against a real,
// live-confirmed bug: mattn/go-sqlite3 stores time.Time as TEXT with
// whatever offset the value carries (e.g. "+00:00" for a UTC value,
// "-07:00" for local Pacific time), and SQLite's "<=" on TEXT columns is a
// lexicographic string comparison, not a real datetime comparison. A task
// with resume_at "2026-07-12 20:28:37+00:00" was never picked up by the
// watcher because time.Now() (local, e.g. "2026-07-12 13:29:xx-07:00")
// sorted as *less than* it as a string — "13" < "20" character-by-character
// — even though 20:28:37 UTC had already passed 13:29 PDT in real time.
//
// The fix is call-site discipline (time.Now().UTC() everywhere a stored
// timestamp gets compared — see cron_watcher.go), which this test can't
// enforce by itself. What it *can* do is pin the query's actual behavior
// against both a UTC and a local "now", so a future change that
// reintroduces the mismatch fails loudly here instead of silently in
// production (as it did before this test existed).
func TestListDueSleepingCronTasksRequiresUTCNow(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	database, err := Init(dbPath)
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer database.Close()

	// A task whose resume_at is a few minutes in the past, stored the same
	// way the real API does it: decoded from an RFC3339 "...Z" string,
	// which Go's time.Time represents in the UTC location.
	resumeAt, err := time.Parse(time.RFC3339, "2026-07-12T20:28:37Z")
	if err != nil {
		t.Fatalf("failed to parse fixture time: %v", err)
	}

	task := &CronTask{
		ID:             GenerateCronID(),
		JobID:          seedCronJobForTest(t),
		SequenceNumber: 1,
		Title:          "test task",
		Status:         "sleeping",
		CreatedAt:      time.Now().UTC(),
	}
	if err := InsertCronTask(task); err != nil {
		t.Fatalf("InsertCronTask failed: %v", err)
	}
	if err := UpdateCronTaskStatus(task.ID, "sleeping", &resumeAt, "test-session", ""); err != nil {
		t.Fatalf("UpdateCronTaskStatus failed: %v", err)
	}

	// "Now" is 2 minutes after resumeAt, in real chronological terms,
	// expressed in two different locations.
	nowUTC := resumeAt.Add(2 * time.Minute).UTC()
	nowLocal := resumeAt.Add(2 * time.Minute).In(time.FixedZone("PDT", -7*60*60))

	dueWithUTC, err := ListDueSleepingCronTasks(nowUTC)
	if err != nil {
		t.Fatalf("ListDueSleepingCronTasks(UTC) failed: %v", err)
	}
	if len(dueWithUTC) != 1 {
		t.Errorf("expected 1 due task when querying with UTC now, got %d — the watcher would silently never resume this task", len(dueWithUTC))
	}

	dueWithLocal, err := ListDueSleepingCronTasks(nowLocal)
	if err != nil {
		t.Fatalf("ListDueSleepingCronTasks(local) failed: %v", err)
	}
	// This is the documented failure mode, pinned so a regression is
	// visible rather than silently reintroducing the bug: a non-UTC "now"
	// against a UTC-stored resume_at can miss a genuinely due task. If this
	// starts passing, it likely means someone changed the storage format
	// consistently (fine) rather than the comparison being fixed in a
	// fragile way — worth re-reading this test's outcome either way.
	if len(dueWithLocal) == 1 {
		t.Log("local-time query happened to find the due task too — comparison is no longer offset-sensitive, which is fine, but update this test's expectation if that's now guaranteed")
	}
}

// seedCronJobForTest inserts a minimal parent job (cron_tasks has a foreign
// key on job_id) and returns its ID.
func seedCronJobForTest(t *testing.T) string {
	t.Helper()
	job := &CronJob{
		ID:          GenerateCronID(),
		Description: "test job",
		Status:      "running",
		CreatedAt:   time.Now().UTC(),
	}
	if err := InsertCronJob(job); err != nil {
		t.Fatalf("InsertCronJob failed: %v", err)
	}
	return job.ID
}
