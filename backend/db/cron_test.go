package db

import (
	"path/filepath"
	"testing"
	"time"
)

// TestUpdateCronJobProgressPersistsTotalTasks guards against a real,
// live-confirmed bug: handleCreateCronTask (backend/api.go) computed
// job.TotalTasks = len(tasks)+1 on an in-memory struct but the SQL behind
// UpdateCronJobProgress only ever wrote completed_tasks/status — total_tasks
// was silently dropped on every call and stayed frozen at 0 from job
// creation forever, while completed_tasks kept incrementing normally. Seen
// live in the tray popover as "Task Progress 4/0", which makes no sense
// (4 tasks done out of a job that supposedly has zero tasks).
func TestUpdateCronJobProgressPersistsTotalTasks(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	job := &CronJob{
		ID:          GenerateCronID(),
		Description: "test job",
		Status:      "queued",
		CreatedAt:   time.Now().UTC(),
	}
	if err := InsertCronJob(job); err != nil {
		t.Fatalf("InsertCronJob failed: %v", err)
	}

	// Simulate three tasks being registered, the way handleCreateCronTask
	// does: total_tasks should track the live task count, not stay at the
	// job's creation-time value of 0.
	if err := UpdateCronJobProgress(job.ID, 3, 0, "running"); err != nil {
		t.Fatalf("UpdateCronJobProgress failed: %v", err)
	}

	got, err := GetCronJob(job.ID)
	if err != nil {
		t.Fatalf("GetCronJob failed: %v", err)
	}
	if got.TotalTasks != 3 {
		t.Errorf("TotalTasks = %d, want 3 — total_tasks was not persisted", got.TotalTasks)
	}
	if got.CompletedTasks != 0 {
		t.Errorf("CompletedTasks = %d, want 0", got.CompletedTasks)
	}

	// Now simulate a task completing: total_tasks must remain 3 (not reset
	// or dropped) while completed_tasks advances.
	if err := UpdateCronJobProgress(job.ID, 3, 1, "running"); err != nil {
		t.Fatalf("second UpdateCronJobProgress failed: %v", err)
	}

	got, err = GetCronJob(job.ID)
	if err != nil {
		t.Fatalf("GetCronJob failed: %v", err)
	}
	if got.TotalTasks != 3 {
		t.Errorf("after task completion, TotalTasks = %d, want 3", got.TotalTasks)
	}
	if got.CompletedTasks != 1 {
		t.Errorf("after task completion, CompletedTasks = %d, want 1", got.CompletedTasks)
	}
}

// TestDeleteCronJobRemovesTasksToo guards against orphaned rows:
// cron_tasks.job_id declares "ON DELETE CASCADE" in schema.sql, but this
// connection never sets "PRAGMA foreign_keys = ON" (SQLite defaults it
// off), so that constraint is declared but not actually enforced.
// DeleteCronJob must explicitly delete the job's tasks itself rather than
// relying on a cascade that doesn't fire.
func TestDeleteCronJobRemovesTasksToo(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	job := &CronJob{
		ID:          GenerateCronID(),
		Description: "test job",
		Status:      "queued",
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
		Status:         "queued",
		CreatedAt:      time.Now().UTC(),
	}
	if err := InsertCronTask(task); err != nil {
		t.Fatalf("InsertCronTask failed: %v", err)
	}

	if err := DeleteCronJob(job.ID); err != nil {
		t.Fatalf("DeleteCronJob failed: %v", err)
	}

	gotJob, err := GetCronJob(job.ID)
	if err != nil {
		t.Fatalf("GetCronJob failed: %v", err)
	}
	if gotJob != nil {
		t.Errorf("expected job to be deleted, but GetCronJob still returned it: %+v", gotJob)
	}

	tasks, err := ListCronTasksForJob(job.ID)
	if err != nil {
		t.Fatalf("ListCronTasksForJob failed: %v", err)
	}
	if len(tasks) != 0 {
		t.Errorf("expected 0 orphaned tasks after DeleteCronJob, got %d", len(tasks))
	}
}

// TestInsertCronJobAppendsToQueueEnd guards the priority-queue feature's
// core invariant: a new job with no explicit priority is appended to the
// end of the queue (one past the current max), never colliding with or
// leaving a gap after an existing job's priority.
func TestInsertCronJobAppendsToQueueEnd(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	var jobs []*CronJob
	for i := 0; i < 3; i++ {
		job := &CronJob{
			ID:          GenerateCronID(),
			Description: "test job",
			Status:      "queued",
			CreatedAt:   time.Now().UTC(),
		}
		if err := InsertCronJob(job); err != nil {
			t.Fatalf("InsertCronJob failed: %v", err)
		}
		jobs = append(jobs, job)
	}

	if jobs[0].Priority != 1 {
		t.Errorf("first job's Priority = %d, want 1", jobs[0].Priority)
	}
	if jobs[1].Priority != 2 {
		t.Errorf("second job's Priority = %d, want 2", jobs[1].Priority)
	}
	if jobs[2].Priority != 3 {
		t.Errorf("third job's Priority = %d, want 3", jobs[2].Priority)
	}

	// ListCronJobs must return them in that same priority order.
	listed, err := ListCronJobs()
	if err != nil {
		t.Fatalf("ListCronJobs failed: %v", err)
	}
	if len(listed) != 3 {
		t.Fatalf("ListCronJobs returned %d jobs, want 3", len(listed))
	}
	for i, j := range listed {
		if j.ID != jobs[i].ID {
			t.Errorf("ListCronJobs position %d = job %s, want %s (queue order should match insertion order here)", i, j.ID, jobs[i].ID)
		}
	}
}

// TestCountActiveCronJobsMatchesActiveStatusSet guards CountActiveCronJobs
// against drifting from the active-status set used elsewhere in this
// codebase (frontend App.tsx's activeJobsCount, Jobs.tsx's active filter) —
// completed/errored jobs must not count toward the 5-job queue limit.
func TestCountActiveCronJobsMatchesActiveStatusSet(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	statuses := []string{"queued", "running", "sleeping", "waiting_permission", "waiting_input", "completed", "error"}
	for _, s := range statuses {
		job := &CronJob{
			ID:          GenerateCronID(),
			Description: "test job " + s,
			Status:      s,
			CreatedAt:   time.Now().UTC(),
		}
		if err := InsertCronJob(job); err != nil {
			t.Fatalf("InsertCronJob failed: %v", err)
		}
	}

	count, err := CountActiveCronJobs()
	if err != nil {
		t.Fatalf("CountActiveCronJobs failed: %v", err)
	}
	// 5 active statuses out of the 7 inserted (completed and error excluded).
	if count != 5 {
		t.Errorf("CountActiveCronJobs = %d, want 5 (completed/error jobs must not count)", count)
	}
}

// TestSwapCronJobPriorityMovesUpAndDown guards the reorder feature end to
// end: swapping up/down actually changes queue order, and moving past the
// top/bottom of the queue is rejected with a clear error rather than
// silently doing nothing or corrupting priority values.
func TestSwapCronJobPriorityMovesUpAndDown(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	var jobs []*CronJob
	for i := 0; i < 3; i++ {
		job := &CronJob{
			ID:          GenerateCronID(),
			Description: "test job",
			Status:      "queued",
			CreatedAt:   time.Now().UTC(),
		}
		if err := InsertCronJob(job); err != nil {
			t.Fatalf("InsertCronJob failed: %v", err)
		}
		jobs = append(jobs, job)
	}
	// jobs[0], jobs[1], jobs[2] are now in queue order 1, 2, 3.

	// Move jobs[2] (bottom) up one position: order should become
	// jobs[0], jobs[2], jobs[1].
	if err := SwapCronJobPriority(jobs[2].ID, "up"); err != nil {
		t.Fatalf("SwapCronJobPriority(up) failed: %v", err)
	}
	listed, err := ListCronJobs()
	if err != nil {
		t.Fatalf("ListCronJobs failed: %v", err)
	}
	wantOrder := []string{jobs[0].ID, jobs[2].ID, jobs[1].ID}
	for i, want := range wantOrder {
		if listed[i].ID != want {
			t.Errorf("after moving jobs[2] up, position %d = %s, want %s", i, listed[i].ID, want)
		}
	}

	// jobs[0] is now at the top — moving it up again must fail.
	if err := SwapCronJobPriority(jobs[0].ID, "up"); err == nil {
		t.Error("expected error moving the top job further up, got nil")
	}

	// jobs[1] is now at the bottom (order is jobs[0], jobs[2], jobs[1]) —
	// moving it down again must fail.
	if err := SwapCronJobPriority(jobs[1].ID, "down"); err == nil {
		t.Error("expected error moving the bottom job further down, got nil")
	}
}

// TestListActiveCronTasksExcludesDoneAndOrdersActiveFirst guards the
// task-list-cleanup feature: a job's active task list must never include
// 'done'/'error' tasks (those belong in history — a long-running job
// would otherwise accumulate an ever-growing, mostly-irrelevant list),
// and must show active-group tasks (running/queued) ahead of
// paused-group tasks (sleeping/waiting_permission/waiting_input),
// regardless of insertion order.
func TestListActiveCronTasksExcludesDoneAndOrdersActiveFirst(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	jobID := seedCronJobForTest(t)

	statuses := []string{"sleeping", "done", "running", "error", "waiting_input"}
	for i, status := range statuses {
		task := &CronTask{
			ID:             GenerateCronID(),
			JobID:          jobID,
			SequenceNumber: i + 1,
			Title:          "task " + status,
			Status:         status,
			CreatedAt:      time.Now().UTC(),
		}
		if err := InsertCronTask(task); err != nil {
			t.Fatalf("InsertCronTask(%s) failed: %v", status, err)
		}
	}

	active, err := ListActiveCronTasksForJob(jobID)
	if err != nil {
		t.Fatalf("ListActiveCronTasksForJob failed: %v", err)
	}
	if len(active) != 3 {
		t.Fatalf("expected 3 active tasks (sleeping, running, waiting_input), got %d: %+v", len(active), active)
	}
	// 'running' is the only active-group task — must be first.
	if active[0].Status != "running" {
		t.Errorf("expected 'running' task first (active-group before paused-group), got %q", active[0].Status)
	}
	for _, task := range active {
		if task.Status == "done" || task.Status == "error" {
			t.Errorf("ListActiveCronTasksForJob returned a completed task: %+v", task)
		}
	}

	history, err := ListCronTaskHistoryForJob(jobID)
	if err != nil {
		t.Fatalf("ListCronTaskHistoryForJob failed: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("expected 2 history tasks (done, error), got %d: %+v", len(history), history)
	}
	for _, task := range history {
		if task.Status != "done" && task.Status != "error" {
			t.Errorf("ListCronTaskHistoryForJob returned a non-completed task: %+v", task)
		}
	}
}
