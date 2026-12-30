package main

import (
	"fmt"
	"log"
	"os/exec"
	"syscall"
	"time"

	"github.com/amarbabu/spotUsage/backend/db"
)

// resumeMargin is how long after a task's resume_at the watcher waits before
// actually resuming it. See the call site in RunCronWatcher for why.
const resumeMargin = 60 * time.Second

// RunCronWatcher polls for sleeping cron tasks and resumes them when their
// resume_at time arrives. This is Milestone B (durable path): work survives
// backend restart/reboot because the watcher invokes claude --resume independently.
// Milestone A (fast-path in-session ScheduleWakeup) handles same-session wake-ups.
// Both paths write to same database so whichever fires first wins.
func RunCronWatcher(ctx chan struct{}) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	log.Println("Cron watcher started (polling every 30s)")

	for {
		select {
		case <-ctx:
			log.Println("Cron watcher stopping")
			return
		case <-ticker.C:
			// .UTC() matters: resume_at is stored in UTC (it's decoded from
			// an RFC3339 "...Z" string via the API — see handleUpdateCronTask
			// in api.go), but time.Now() without it returns local time. The
			// sqlite3 driver formats time.Time as TEXT with its offset
			// (e.g. "-07:00" vs "+00:00"), and SQLite's "<=" on TEXT is a
			// lexicographic string comparison, not a real datetime compare —
			// confirmed live: a task with resume_at "20:28:37+00:00" was
			// never picked up because time.Now() (local, "13:29:xx-07:00")
			// sorted as *less than* it as a string, even though 20:28:37 UTC
			// had already passed 13:29 PDT. Every comparison against a
			// stored timestamp in this codebase needs both sides in the same
			// timezone representation — UTC, consistently.
			// resumeMargin is subtracted from "now" so a task only fires
			// once its resume_at is that much in the past. resume_at is
			// Anthropic's own resets_at, and quota is not always spendable
			// the instant that timestamp passes — clock skew between this
			// machine and Anthropic, plus server-side rounding, can leave a
			// resume racing the reset and immediately re-blocking, which
			// burns the task's retry budget on a failure that was purely a
			// timing artifact. github.com/cheapestinference/claude-auto-retry
			// hit the same edge and defaults to a 60s margin for it.
			due, err := db.ListDueSleepingCronTasks(time.Now().UTC().Add(-resumeMargin))
			if err != nil {
				log.Printf("cron watcher: failed to list due tasks: %v", err)
				continue
			}

			for _, t := range due {
				resumeCronTask(t)
			}
		}
	}
}

// resumeCronTask spawns a detached claude --resume process for the task.
// Detachment (Setsid) ensures the process survives backend restart.
func resumeCronTask(t db.CronTask) {
	if t.ClaudeSessionID == nil || *t.ClaudeSessionID == "" {
		log.Printf("cron watcher: task %s has no session ID, cannot resume", t.ID)
		_ = db.UpdateCronTaskStatus(t.ID, "error", nil, "", "no session ID recorded for resume")
		return
	}
	// Defense in depth: handleUpdateCronTask (backend/api.go) already
	// validates this, but *t.ClaudeSessionID ends up directly in argv
	// below (argument-injection risk flagged by security review) —
	// re-checking here means a row that somehow bypassed that validation
	// (a manual DB edit, an older row from before this check existed)
	// still can't reach exec.Command with an attacker-controlled
	// flag-shaped value.
	if !validSessionID.MatchString(*t.ClaudeSessionID) {
		log.Printf("cron watcher: refusing to resume task %s with invalid session ID %q", t.ID, *t.ClaudeSessionID)
		_ = db.UpdateCronTaskStatus(t.ID, "error", nil, "", "invalid session_id format, refused to spawn")
		return
	}

	cmd := exec.Command(claudeBinaryPath(), "-p", "-r", *t.ClaudeSessionID,
		"--session-id", *t.ClaudeSessionID,
		fmt.Sprintf("resume /cron job %s", t.JobID))

	// Detach: survives backend restart
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err != nil {
		log.Printf("cron watcher: failed to spawn resume for task %s: %v", t.ID, err)
		_ = db.UpdateCronTaskStatus(t.ID, "error", nil, "", "failed to resume: "+err.Error())
		return
	}

	// Mark running immediately — idempotency guard against double-firing on next tick,
	// and against racing the skill's own ScheduleWakeup path. The resumed session will
	// check the database to see what's actually left to do (never assume).
	sessionIDStr := ""
	if t.ClaudeSessionID != nil {
		sessionIDStr = *t.ClaudeSessionID
	}
	if err := db.UpdateCronTaskStatus(t.ID, "running", nil, sessionIDStr, ""); err != nil {
		log.Printf("cron watcher: failed to mark task %s as running: %v", t.ID, err)
	} else {
		log.Printf("cron watcher: resumed task %s (session %s)", t.ID, sessionIDStr)
	}
}
