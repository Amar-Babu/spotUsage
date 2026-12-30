package main

import (
	"log"
	"os/exec"
	"syscall"
	"time"

	"github.com/amarbabu/spotUsage/backend/db"
)

// RunSessionWatcher polls for blocked sessions whose resume_at time has
// arrived and resumes them automatically — gated behind
// Config.AutoResumeSessionsEnabled (default false, see backend/types.go's
// doc comment on that field for why it's opt-in and kept separate from
// CronDurableResumeEnabled). Mirrors RunCronWatcher's loop/detach pattern
// exactly (backend/cron_watcher.go) — same 30s cadence, same idempotency
// guard (mark resumed before the next poll can double-fire), same
// Setsid-detached spawn so a resume survives the backend's own restart.
func RunSessionWatcher(ctx chan struct{}) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	log.Println("Session watcher started (polling every 30s)")

	for {
		select {
		case <-ctx:
			log.Println("Session watcher stopping")
			return
		case <-ticker.C:
			// .UTC() for the same reason ListDueSleepingCronTasks needs it
			// — see that function's doc comment (backend/db/cron.go) for
			// the exact bug this avoids.
			due, err := db.ListDuePausedSessions(time.Now().UTC())
			if err != nil {
				log.Printf("session watcher: failed to list due sessions: %v", err)
				continue
			}

			for _, s := range due {
				resumePausedSession(s)
			}
		}
	}
}

// resumePausedSession spawns a detached claude --resume process for the
// session. Detachment (Setsid) ensures the process survives backend
// restart — same pattern as resumeCronTask (backend/cron_watcher.go).
func resumePausedSession(s db.PausedSession) {
	// Defense in depth: handleRegisterBlockedSession (backend/api.go) is
	// the only intended entry point and already validates this, but
	// session_id ends up directly in argv below (argument-injection risk
	// flagged by security review) — re-checking here means a row that
	// somehow bypassed that validation (a manual DB edit, a future code
	// path that forgets to call the validated endpoint) still can't reach
	// exec.Command with an attacker-controlled flag-shaped value.
	if !validSessionID.MatchString(s.SessionID) {
		log.Printf("session watcher: refusing to resume session with invalid ID %q", s.SessionID)
		_ = db.MarkPausedSessionError(s.SessionID, "invalid session_id format, refused to spawn")
		return
	}

	cmd := exec.Command(claudeBinaryPath(), "-p", "-r", s.SessionID,
		"--session-id", s.SessionID,
		"continue where you left off")

	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err != nil {
		log.Printf("session watcher: failed to spawn resume for session %s: %v", s.SessionID, err)
		_ = db.MarkPausedSessionError(s.SessionID, "failed to resume: "+err.Error())
		return
	}

	// Mark resumed immediately — idempotency guard against double-firing
	// on the next tick, same reasoning as resumeCronTask.
	if err := db.MarkPausedSessionResumed(s.SessionID); err != nil {
		log.Printf("session watcher: failed to mark session %s as resumed: %v", s.SessionID, err)
	} else {
		log.Printf("session watcher: resumed session %s", s.SessionID)
	}
}
