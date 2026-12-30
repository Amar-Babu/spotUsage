package main

import (
	"testing"

	"github.com/amarbabu/spotUsage/backend/db"
)

// selectDispatchable is the gate on unattended agent spawning, so each of
// these cases is a "must not start an agent" rule rather than a preference.

func TestSelectDispatchablePicksHighestPriorityQueued(t *testing.T) {
	// ListCronJobs returns priority-ascending, so position implies priority.
	jobs := []db.CronJob{
		{ID: "a", Status: "completed", CWD: "/repo/a"},
		{ID: "b", Status: "queued", CWD: "/repo/b"},
		{ID: "c", Status: "queued", CWD: "/repo/c"},
	}
	got := selectDispatchable(jobs)
	if got == nil || got.ID != "b" {
		t.Fatalf("got %v, want job b", got)
	}
}

// TestSelectDispatchableYieldsToActiveJob: two agents in the same tree would
// edit each other's files, so ANY active job blocks dispatch — including one
// sitting later in the queue than an eligible candidate.
func TestSelectDispatchableYieldsToActiveJob(t *testing.T) {
	for _, active := range []string{"running", "sleeping", "waiting_permission", "waiting_input"} {
		t.Run(active, func(t *testing.T) {
			jobs := []db.CronJob{
				{ID: "queued-first", Status: "queued", CWD: "/repo/q"},
				{ID: "busy", Status: active, CWD: "/repo/b"},
			}
			if got := selectDispatchable(jobs); got != nil {
				t.Fatalf("started %q while %q job present", got.ID, active)
			}
		})
	}
}

// TestSelectDispatchableSkipsJobsWithoutCWD: a job with no recorded directory
// predates the cwd column. Dispatching it would mean choosing a directory to
// give an agent write access to, which is not ours to guess.
func TestSelectDispatchableSkipsJobsWithoutCWD(t *testing.T) {
	jobs := []db.CronJob{
		{ID: "legacy", Status: "queued", CWD: ""},
		{ID: "modern", Status: "queued", CWD: "/repo/m"},
	}
	got := selectDispatchable(jobs)
	if got == nil || got.ID != "modern" {
		t.Fatalf("got %v, want the job that has a cwd", got)
	}

	only := []db.CronJob{{ID: "legacy", Status: "queued", CWD: ""}}
	if got := selectDispatchable(only); got != nil {
		t.Fatalf("started %q with no cwd", got.ID)
	}
}

func TestSelectDispatchableIgnoresTerminalJobs(t *testing.T) {
	jobs := []db.CronJob{
		{ID: "done", Status: "completed", CWD: "/repo/d"},
		{ID: "failed", Status: "error", CWD: "/repo/f"},
	}
	if got := selectDispatchable(jobs); got != nil {
		t.Fatalf("started terminal job %q", got.ID)
	}
}

func TestSelectDispatchableEmpty(t *testing.T) {
	if got := selectDispatchable(nil); got != nil {
		t.Fatalf("got %v, want nil for empty queue", got)
	}
}
