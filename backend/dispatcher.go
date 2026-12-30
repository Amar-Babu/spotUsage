package main

import (
	"fmt"
	"log"
	"os/exec"
	"syscall"
	"time"

	"github.com/amarbabu/spotUsage/backend/db"
)

// dispatchTick is how often the dispatcher looks for a queued job to start.
// Slower than the cron watcher's 30s because starting cold work is far less
// time-critical than resuming work already in flight: a job that waits an
// extra minute for headroom loses nothing.
const dispatchTick = 60 * time.Second

// activeJobStatuses are the statuses that mean a job still occupies the
// runner. Auto-dispatch starts a new job only when none of these are present,
// so at most one auto-started job is ever in flight — concurrent agents in the
// same working tree would edit each other's files.
var activeJobStatuses = map[string]bool{
	"running":            true,
	"sleeping":           true,
	"waiting_permission": true,
	"waiting_input":      true,
}

// RunDispatcher starts queued cron jobs when there is quota headroom to finish
// them, closing the loop between "usage monitoring" and "work scheduling".
//
// Gated behind Config.AutoDispatchEnabled (default false) because this is the
// one place the app acts entirely on its own: it spawns a Claude session that
// spends quota and edits a working tree with nobody watching. Everything else
// here either observes, or continues work the user explicitly began.
func RunDispatcher(stop chan struct{}, gm *GatewayManager) {
	ticker := time.NewTicker(dispatchTick)
	defer ticker.Stop()

	// "ready" rather than "started": the goroutine always runs, but it does
	// nothing until AutoDispatchEnabled is set, which it re-reads every tick.
	log.Printf("Auto-dispatcher ready (polling every %s, gated on auto_dispatch_enabled)", dispatchTick)

	for {
		select {
		case <-stop:
			log.Println("Auto-dispatcher stopping")
			return
		case <-ticker.C:
			if err := dispatchOnce(gm); err != nil {
				log.Printf("auto-dispatch: %v", err)
			}
		}
	}
}

// dispatchOnce runs one dispatch evaluation. Split out from the loop so it can
// be tested without a ticker.
func dispatchOnce(gm *GatewayManager) error {
	cfg, err := gm.config.LoadConfig()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if !cfg.AutoDispatchEnabled {
		return nil
	}

	// The gateway blocking is the same signal a human would act on: if
	// requests are being refused right now, starting new work just produces a
	// job that immediately stalls.
	if gm.IsBlocked() {
		return nil
	}

	jobs, err := db.ListCronJobs()
	if err != nil {
		return fmt.Errorf("list jobs: %w", err)
	}

	next := selectDispatchable(jobs)
	if next == nil {
		return nil
	}

	if reason, ok := headroomAllows(gm, cfg); !ok {
		log.Printf("auto-dispatch: holding job %s — %s", next.ID, reason)
		return nil
	}

	return startJob(*next)
}

// selectDispatchable returns the highest-priority queued job that can be
// started, or nil if none can. Returns nil the moment any job is already
// active — see activeJobStatuses.
//
// jobs must be in queue order (ListCronJobs guarantees priority ascending), so
// the first eligible entry is by definition the highest priority one.
func selectDispatchable(jobs []db.CronJob) *db.CronJob {
	for i := range jobs {
		if activeJobStatuses[jobs[i].Status] {
			return nil
		}
	}
	for i := range jobs {
		j := jobs[i]
		if j.Status != "queued" {
			continue
		}
		// A job with no recorded working directory predates the cwd column
		// (or came from a client that didn't send one). Refusing is the only
		// safe move: guessing a directory means running an agent with write
		// access somewhere the user never nominated.
		if j.CWD == "" {
			continue
		}
		return &j
	}
	return nil
}

// headroomAllows reports whether both axes have enough remaining quota to be
// worth starting a job, and if not, a human-readable reason for the log.
func headroomAllows(gm *GatewayManager, cfg *Config) (string, bool) {
	status := gm.GetStatus()

	// Pace is nil when usage came from the local estimate, or before enough
	// samples exist. Both mean "we don't actually know the headroom", and
	// starting unattended work on an unknown is exactly the wrong default.
	if status.SessionPace == nil || status.WeeklyPace == nil {
		return "usage headroom is not yet known", false
	}

	if h := status.SessionPace.Headroom; h < cfg.AutoDispatchMinHeadroom {
		return fmt.Sprintf("session headroom %.0f < %.0f required", h, cfg.AutoDispatchMinHeadroom), false
	}
	if h := status.WeeklyPace.Headroom; h < cfg.AutoDispatchMinHeadroom {
		return fmt.Sprintf("weekly headroom %.0f < %.0f required", h, cfg.AutoDispatchMinHeadroom), false
	}
	return "", true
}

// startJob spawns a detached Claude session to work the job, in the job's own
// recorded directory.
//
// Marks the job running BEFORE the process can report anything back, for the
// same reason resumeCronTask does: the next tick must not see this job as
// still queued and start a second agent on it.
func startJob(job db.CronJob) error {
	cmd := exec.Command(claudeBinaryPath(), "-p",
		fmt.Sprintf("resume /cron job %s", job.ID))
	cmd.Dir = job.CWD
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // survive backend restart

	if err := cmd.Start(); err != nil {
		_ = db.UpdateCronJobStatus(job.ID, "error", "auto-dispatch failed to start: "+err.Error())
		return fmt.Errorf("start job %s: %w", job.ID, err)
	}

	if err := db.UpdateCronJobStatus(job.ID, "running", ""); err != nil {
		return fmt.Errorf("mark job %s running: %w", job.ID, err)
	}

	log.Printf("auto-dispatch: started job %s in %s", job.ID, job.CWD)
	return nil
}
