package main

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TestClaudeBinaryPathFindsCommonInstallLocation guards against a real,
// live-confirmed bug: every automatic resume attempt (session_watcher.go
// and cron_watcher.go) was silently failing in production with
// "executable file not found in $PATH". exec.Command("claude", ...) alone
// depends on the *backend daemon's* $PATH, and when it runs as a real
// background service that PATH is minimal
// ("/usr/bin:/bin:/usr/sbin:/sbin") — it never included ~/.local/bin,
// where `claude` actually lives on this machine. The bug was invisible
// during manual testing because that always ran the daemon from an
// interactive shell with a full PATH.
//
// This test can't safely mutate the real $PATH (parallel test pollution),
// so it verifies the fallback-candidate logic directly: with a HOME whose
// ~/.local/bin/claude exists but is not on $PATH, resolution must still
// find it.
func TestClaudeBinaryPathFindsCommonInstallLocation(t *testing.T) {
	dir := t.TempDir()
	localBin := filepath.Join(dir, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeClaudePath := filepath.Join(localBin, "claude")
	if err := os.WriteFile(fakeClaudePath, []byte("#!/bin/sh\necho fake\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", dir)
	// Minimal PATH, same shape as the real background-daemon failure —
	// deliberately excludes localBin so a bare exec.LookPath("claude")
	// would fail, forcing the candidate-search fallback to do the work.
	t.Setenv("PATH", "/usr/bin:/bin")

	// Reset the sync.Once so this test can exercise resolution fresh
	// rather than reusing whatever the process resolved on first use.
	claudeBinaryPathOnce = sync.Once{}
	got := claudeBinaryPath()

	if got != fakeClaudePath {
		t.Errorf("claudeBinaryPath() = %q, want %q (the ~/.local/bin/claude fallback candidate)", got, fakeClaudePath)
	}
}
