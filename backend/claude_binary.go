package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
)

// claudeBinaryPath resolves the absolute path to the `claude` executable,
// caching the result. exec.Command("claude", ...) alone is not reliable
// here: it relies on the *daemon process's* $PATH, and when the backend
// runs as a real background service (launchd, or any non-interactive
// start) that PATH is minimal — confirmed live as
// "/usr/bin:/bin:/usr/sbin:/sbin", missing ~/.local/bin entirely. Every
// resume attempt from backend/session_watcher.go and
// backend/cron_watcher.go was silently failing with "executable file not
// found in $PATH" for exactly this reason: it worked when tested from an
// interactive shell (which inherits a full PATH) and failed for real
// background-service runs, which is what actually resumes a user's
// session hours later. Checked in this order: $PATH (exec.LookPath, in
// case it's already resolvable), then the common install locations Claude
// Code actually uses.
var (
	claudeBinaryPathOnce sync.Once
	claudeBinaryPathVal  string
)

func claudeBinaryPath() string {
	claudeBinaryPathOnce.Do(func() {
		if p, err := exec.LookPath("claude"); err == nil {
			claudeBinaryPathVal = p
			return
		}

		home, err := os.UserHomeDir()
		candidates := []string{
			"/usr/local/bin/claude",
			"/opt/homebrew/bin/claude",
		}
		if err == nil {
			candidates = append([]string{filepath.Join(home, ".local", "bin", "claude")}, candidates...)
		}

		for _, c := range candidates {
			if info, statErr := os.Stat(c); statErr == nil && !info.IsDir() {
				claudeBinaryPathVal = c
				return
			}
		}

		// Nothing found — fall back to the bare name so the resulting
		// exec.Command error at least clearly names what's missing,
		// same failure mode as before this fix, just no longer the
		// common case.
		claudeBinaryPathVal = "claude"
	})
	return claudeBinaryPathVal
}
