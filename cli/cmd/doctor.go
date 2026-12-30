package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Run diagnostic checks on SpotUsage installation",
	Long:  `Verify that SpotUsage is properly configured: backend reachable, credentials available, hooks installed, daemon running.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runDoctor()
	},
}

func init() {
	rootCmd.AddCommand(doctorCmd)
}

type diagnostic struct {
	name    string
	ok      bool
	details string
}

// collectDiagnostics runs every health check and returns the results,
// without printing — shared by `doctor` (human-readable output, see
// runDoctor) and `debug-bundle` (queue item #12: the two used to duplicate
// and diverge on what "healthy" means; a debug bundle carried raw
// status/config JSON but none of doctor's actual verdicts, so a shared
// bundle never told you whether doctor would have flagged anything).
func collectDiagnostics() []diagnostic {
	checks := []diagnostic{}

	backendOk, backendDetails := checkBackendReachable()
	checks = append(checks, diagnostic{
		name:    "Backend reachable",
		ok:      backendOk,
		details: backendDetails,
	})

	credentialsOk, credentialsDetails := checkCredentialsLive()
	checks = append(checks, diagnostic{
		name:    "Credentials live",
		ok:      credentialsOk,
		details: credentialsDetails,
	})

	hookOk, hookDetails := checkHookInstalled()
	checks = append(checks, diagnostic{
		name:    "UserPromptSubmit hook installed",
		ok:      hookOk,
		details: hookDetails,
	})

	daemonOk, daemonDetails := checkDaemonRunning()
	checks = append(checks, diagnostic{
		name:    "Daemon running",
		ok:      daemonOk,
		details: daemonDetails,
	})

	return checks
}

func runDoctor() error {
	fmt.Println("🏥 SpotUsage Health Check")
	fmt.Println()

	checks := collectDiagnostics()

	allOk := true
	for _, check := range checks {
		icon := "✅"
		if !check.ok {
			icon = "❌"
			allOk = false
		}
		fmt.Printf("%s %s\n", icon, check.name)
		if check.details != "" {
			fmt.Printf("   %s\n", check.details)
		}
	}

	fmt.Println()
	if allOk {
		fmt.Println("✅ All systems healthy!")
		return nil
	}
	fmt.Println("⚠️  Some issues found. See details above.")
	return nil
}

func checkBackendReachable() (bool, string) {
	client := apiclient.New(APIURL())
	var status struct{}
	err := client.Get("/api/status", &status)
	if err != nil {
		return false, fmt.Sprintf("Could not reach backend at %s: %v", APIURL(), err)
	}
	return true, fmt.Sprintf("Backend at %s responding", APIURL())
}

func checkCredentialsLive() (bool, string) {
	client := apiclient.New(APIURL())
	var status struct {
		UsageSource string `json:"usage_source"`
	}
	err := client.Get("/api/status", &status)
	if err != nil {
		return false, "Could not check credentials (backend unreachable)"
	}

	if status.UsageSource == "" {
		return false, "Usage source not available (credentials may be missing or invalid)"
	}

	switch status.UsageSource {
	case "live":
		return true, "OAuth credentials active (live usage from Claude)"
	case "estimated":
		return true, "Using local token-limit estimate (no OAuth credentials, but local tracking available)"
	default:
		return false, fmt.Sprintf("Unknown usage source: %s", status.UsageSource)
	}
}

// claudeSettingsCandidates returns the files Claude Code actually reads
// hooks from, in the order `spotusage hook print-config` documents
// ("project or user-level"): project-level `.claude/settings.json` in the
// current directory, then the user-level `~/.claude/settings.json`. There
// is no separate "hooks.json" — hooks live under the top-level "hooks" key
// of one of these two files.
func claudeSettingsCandidates() []string {
	var paths []string
	if cwd, err := os.Getwd(); err == nil {
		paths = append(paths, filepath.Join(cwd, ".claude", "settings.json"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".claude", "settings.json"))
	}
	return paths
}

// checkHookInstalled looks for spotusage's UserPromptSubmit hook in Claude
// Code's real settings.json shape — previously (through two iterations)
// this checked a "~/.claude/hooks.json" file that never existed, then a
// flat {"type":"command","command":...} shape directly under
// hooks.UserPromptSubmit with no matcher/hooks wrapper. Both were wrong.
// The real shape (confirmed against this machine's actual working
// SessionStart/PostToolUse/Notification hooks in ~/.claude/settings.json,
// which indisputably fire) wraps each entry in an object with an optional
// "matcher" and a "hooks" array: hooks.UserPromptSubmit is
// []{matcher?, hooks: [{type, command, ...}]}, not []{type, command}
// directly. Matches on the substring "hook check" rather than an exact
// command, since print-config emits the resolved absolute executable path
// (e.g. "/usr/local/bin/spotusage hook check"), not the literal string
// "spotusage hook check".
func checkHookInstalled() (bool, string) {
	for _, path := range claudeSettingsCandidates() {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}

		var settings struct {
			Hooks struct {
				UserPromptSubmit []struct {
					Hooks []struct {
						Command string `json:"command"`
					} `json:"hooks"`
				} `json:"UserPromptSubmit"`
			} `json:"hooks"`
		}
		if err := json.Unmarshal(data, &settings); err != nil {
			continue
		}

		for _, entry := range settings.Hooks.UserPromptSubmit {
			for _, h := range entry.Hooks {
				if strings.Contains(h.Command, "hook check") {
					return true, fmt.Sprintf("UserPromptSubmit hook configured in %s", path)
				}
			}
		}
	}

	return false, fmt.Sprintf("No spotusage UserPromptSubmit hook found in %s — run 'spotusage hook print-config' for the snippet to add",
		strings.Join(claudeSettingsCandidates(), " or "))
}

// checkDaemonRunning verifies the backend process is actually alive via its
// PID file (the same os.FindProcess/signal-0 check debug-bundle's
// collectPIDFile already performs), rather than re-running the API request
// checkBackendReachable already made — the two used to be identical checks
// that could only ever agree, giving a false impression of two independent
// verifications when a PID-file-dead-but-port-still-answering (or vice
// versa) case would tell you something real.
func checkDaemonRunning() (bool, string) {
	pid, err := readPID()
	if err != nil {
		return false, "No backend.pid file found — daemon not started via 'spotusage daemon start'"
	}
	if !isProcessAlive(pid) {
		return false, fmt.Sprintf("backend.pid points at PID %d, but that process is not running (stale PID file?)", pid)
	}
	return true, fmt.Sprintf("Backend process alive (PID %d)", pid)
}
