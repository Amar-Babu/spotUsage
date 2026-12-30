package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCheckHookInstalledMatchesRealSettingsShape guards against a real,
// live-confirmed bug hit TWICE this project: first this check read
// "~/.claude/hooks.json" — a file spotusage never creates and Claude Code
// never reads. That was fixed to parse settings.json, but with a flat
// {"type":"command","command":...} shape directly under
// hooks.UserPromptSubmit — still wrong. The real shape (confirmed by
// actually registering the hook live and cross-checking against this
// machine's other working hooks — SessionStart, PostToolUse, Notification,
// all of which indisputably fire) wraps each entry in an object with an
// optional "matcher" and a "hooks" array:
// hooks.UserPromptSubmit is []{matcher?, hooks: [{type, command, ...}]}.
// Both wrong shapes reported "not found" unconditionally, even on a
// correctly configured install.
func TestCheckHookInstalledMatchesRealSettingsShape(t *testing.T) {
	t.Run("finds a real-shaped hook entry (wrapped in hooks array, no matcher)", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("HOME", dir)
		t.Chdir(dir) // no project-level .claude/settings.json here, forces the user-level candidate

		claudeDir := filepath.Join(dir, ".claude")
		if err := os.MkdirAll(claudeDir, 0o755); err != nil {
			t.Fatal(err)
		}
		settings := `{
			"hooks": {
				"UserPromptSubmit": [
					{
						"hooks": [
							{"type": "command", "command": "/usr/local/bin/spotusage hook check", "timeout": 5}
						]
					}
				]
			}
		}`
		if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(settings), 0o644); err != nil {
			t.Fatal(err)
		}

		ok, details := checkHookInstalled()
		if !ok {
			t.Errorf("expected hook to be detected, got ok=false, details=%q", details)
		}
	})

	t.Run("does not find the old hooks.json shape (confirms the first-iteration bug is fixed)", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("HOME", dir)
		t.Chdir(dir)

		claudeDir := filepath.Join(dir, ".claude")
		if err := os.MkdirAll(claudeDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// The very first (wrong) shape this check used to look for, in the
		// very first (wrong) file. settings.json exists but has no "hooks"
		// key at all, which is what a real settings.json with only
		// unrelated hooks configured (PostToolUse, Notification, etc.)
		// looks like.
		if err := os.WriteFile(filepath.Join(claudeDir, "hooks.json"),
			[]byte(`{"UserPromptSubmit":{"commands":["spotusage hook check"]}}`), 0o644); err != nil {
			t.Fatal(err)
		}

		ok, _ := checkHookInstalled()
		if ok {
			t.Error("expected no hook found when only the old hooks.json shape exists, not settings.json")
		}
	})

	t.Run("does not find the flat (second-iteration wrong) shape either", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("HOME", dir)
		t.Chdir(dir)

		claudeDir := filepath.Join(dir, ".claude")
		if err := os.MkdirAll(claudeDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// The second (also wrong) shape: a flat {"type","command"} object
		// directly under UserPromptSubmit, missing the "hooks" array
		// wrapper real settings.json entries actually use.
		settings := `{
			"hooks": {
				"UserPromptSubmit": [
					{"type": "command", "command": "/usr/local/bin/spotusage hook check", "timeout": 5}
				]
			}
		}`
		if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(settings), 0o644); err != nil {
			t.Fatal(err)
		}

		ok, _ := checkHookInstalled()
		if ok {
			t.Error("expected no hook found for the flat (unwrapped) shape — real entries need the \"hooks\" array wrapper")
		}
	})

	t.Run("no settings file at all", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("HOME", dir)
		t.Chdir(dir)

		ok, details := checkHookInstalled()
		if ok {
			t.Error("expected ok=false with no settings.json present")
		}
		if details == "" {
			t.Error("expected a non-empty details message pointing at where to add the hook")
		}
	})
}

// TestCheckDaemonRunningUsesPIDFileNotJustReachability guards the other
// half of queue item #12: checkDaemonRunning used to be a byte-for-byte
// duplicate of checkBackendReachable (both just GET /api/status), so the
// two checks could only ever agree — no PID-file-vs-actually-alive
// verification like debug-bundle's collectPIDFile already did. This
// confirms checkDaemonRunning reports failure on a stale/dead PID even
// though it makes no claim about port reachability.
func TestCheckDaemonRunningUsesPIDFileNotJustReachability(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	// No backend.pid at all.
	ok, details := checkDaemonRunning()
	if ok {
		t.Errorf("expected ok=false with no PID file, got ok=true, details=%q", details)
	}

	// A stale PID file pointing at a PID that (almost certainly) isn't a
	// live process — PID 1 belongs to init/launchd, not us, but the check
	// only cares about *some* process existing at that PID for signal-0 to
	// succeed, so use a PID far outside any real process's range instead.
	if err := writePID(999999); err != nil {
		t.Fatalf("writePID failed: %v", err)
	}
	ok, details = checkDaemonRunning()
	if ok {
		t.Errorf("expected ok=false for a PID file pointing at a dead process, got ok=true, details=%q", details)
	}
}
