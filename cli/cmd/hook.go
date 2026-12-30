package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var hookCmd = &cobra.Command{
	Use:   "hook",
	Short: "Commands designed to be invoked by Claude Code hooks, not run directly",
}

var hookCheckCmd = &cobra.Command{
	Use:   "check",
	Short: "Check usage thresholds; exit 2 (blocking) if exceeded",
	Long: `Intended for Claude Code's UserPromptSubmit hook: run before every
prompt is sent to Claude, so a session/weekly threshold breach stops the
prompt before it reaches the API instead of after.

Contract (see https://code.claude.com/docs/en/hooks.md):
  - under threshold:  exit 0, silent — prompt proceeds normally
  - over threshold:   exit 2, message on stderr — Claude Code blocks the
                       prompt and shows the stderr message to the user
  - backend down:     exit 0, silent — fails open, since a monitoring tool
                       being unreachable shouldn't block the user's actual work

See 'spotusage hook print-config' for the settings.json snippet to register this.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		// Read stdin unconditionally, before anything else: Claude Code
		// pipes the hook's JSON payload (session_id, cwd, ...) exactly
		// once, and it's only useful on the blocked path below — but stdin
		// can't be re-read after this call, so it has to happen regardless
		// of which path this run takes.
		payload := readHookPayload()

		var s apiclient.GatewayStatus
		if err := apiclient.New(APIURL()).Get("/api/status", &s); err != nil {
			return nil // fail open — see Long description above
		}
		if !s.IsBlocked {
			return nil
		}

		// Best-effort: register this session for automatic resume (see
		// backend/session_watcher.go, gated behind
		// Config.AutoResumeSessionsEnabled). A failure here must never be
		// the reason the actual block message doesn't show — same
		// fail-open philosophy as the backend-unreachable case above.
		if payload.SessionID != "" {
			resumeAt, axis := blockResumeInfo(s)
			_ = apiclient.New(APIURL()).Post("/api/sessions/blocked", map[string]interface{}{
				"session_id": payload.SessionID,
				"cwd":        payload.Cwd,
				"resume_at":  resumeAt,
				"axis":       axis,
			}, nil)
		}

		fmt.Fprint(os.Stderr, blockedMessage(s))
		os.Exit(2)
		return nil // unreachable, os.Exit already happened
	},
}

// hookPayload is the subset of Claude Code's UserPromptSubmit hook stdin
// JSON this command cares about. Decode is tolerant by design (unknown
// fields ignored, malformed/absent JSON yields a zero-value struct rather
// than an error) — automatic session registration is a nice-to-have on top
// of the actual block check, never a reason for the hook itself to fail.
type hookPayload struct {
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
}

// readHookPayload reads and tolerantly decodes stdin. Returns a zero-value
// hookPayload on any error (no stdin piped, malformed JSON, etc.) — this
// is best-effort enrichment, not a required input.
func readHookPayload() hookPayload {
	return readHookPayloadFrom(os.Stdin)
}

// readHookPayloadFrom does the actual decode work, taking an io.Reader
// instead of reading os.Stdin directly — kept separate so it's testable
// without faking process stdin, same reasoning blockedMessage is kept
// separate from RunE for.
func readHookPayloadFrom(r io.Reader) hookPayload {
	var p hookPayload
	data, err := io.ReadAll(r)
	if err != nil || len(data) == 0 {
		return p
	}
	_ = json.Unmarshal(data, &p) // ignore errors — p stays zero-value
	return p
}

// blockResumeInfo returns the later of SessionResumeAt/WeeklyResumeAt among
// whichever axis(es) are actually over threshold, plus a label — reusing
// blockedMessage's own over-threshold comparison rather than duplicating
// separate logic that could drift from what's actually shown to the user.
func blockResumeInfo(s apiclient.GatewayStatus) (*time.Time, string) {
	sessionOver := s.SessionUsagePercent >= s.SessionThresholdPercentage && s.SessionThresholdPercentage > 0
	weeklyOver := s.WeeklyUsagePercent >= s.WeeklyThresholdPercentage && s.WeeklyThresholdPercentage > 0

	var resumeAt *time.Time
	axis := ""
	if sessionOver {
		axis = "session"
		resumeAt = s.SessionResumeAt
	}
	if weeklyOver {
		if axis == "session" {
			axis = "both"
		} else {
			axis = "weekly"
		}
		if resumeAt == nil || (s.WeeklyResumeAt != nil && s.WeeklyResumeAt.After(*resumeAt)) {
			resumeAt = s.WeeklyResumeAt
		}
	}
	return resumeAt, axis
}

// blockedMessage is the exact text shown to the Claude Code user when a
// prompt is blocked — kept separate from RunE so it's testable without
// forking a process to observe os.Exit(2).
func blockedMessage(s apiclient.GatewayStatus) string {
	msg := "SpotUsage: usage threshold reached — prompt blocked.\n"
	if s.SessionUsagePercent >= s.SessionThresholdPercentage && s.SessionThresholdPercentage > 0 {
		msg += fmt.Sprintf("  Session (5h): %.1f%% >= %.0f%% threshold%s\n",
			s.SessionUsagePercent, s.SessionThresholdPercentage, formatResumeAt(s.SessionResumeAt))
	}
	if s.WeeklyUsagePercent >= s.WeeklyThresholdPercentage && s.WeeklyThresholdPercentage > 0 {
		msg += fmt.Sprintf("  Weekly (7d):  %.1f%% >= %.0f%% threshold%s\n",
			s.WeeklyUsagePercent, s.WeeklyThresholdPercentage, formatResumeAt(s.WeeklyResumeAt))
	}
	msg += "Run `spotusage status` for details, or `spotusage config set` to adjust thresholds.\n"
	return msg
}

// readActiveTaskID reads the active /cron task ID from ~/.spotUsage/active_task_id,
// written by the skill when it starts working on a task. Returns empty string if file
// doesn't exist or can't be read — fail open, since a missing file shouldn't block.
func readActiveTaskID() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", nil
	}
	path := filepath.Join(home, ".spotUsage", "active_task_id")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil // fail open if file doesn't exist
	}
	return strings.TrimSpace(string(data)), nil
}

var hookNotificationCmd = &cobra.Command{
	Use:   "notification <permission|idle>",
	Short: "Registered as Claude Code's Notification hook; marks the active /cron task as needing attention",
	Long: `Invoked by Claude Code's Notification hook when a session requires permission
(e.g., UserPromptSubmit, ThreadInputRequest) or is idle. For /cron jobs, this
marks the active task as waiting_permission or waiting_input so the tray can
signal that the user's attention is needed (e.g., by changing the icon emoji).

If no /cron task is currently active, this fails open silently (exit 0).

See 'spotusage hook print-config' for the settings.json snippet to register this.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		taskID, _ := readActiveTaskID()
		if taskID == "" {
			return nil // no active task — nothing to mark, fail open
		}

		status := "waiting_input"
		if args[0] == "permission" {
			status = "waiting_permission"
		}

		// Fire-and-forget: we don't care if this fails, just best-effort
		_ = apiclient.New(APIURL()).Patch(
			"/api/cron/tasks/"+taskID,
			map[string]string{"status": status},
			nil,
		)
		return nil
	},
}

var hookPrintConfigCmd = &cobra.Command{
	Use:   "print-config",
	Short: "Print the settings.json snippet that registers SpotUsage hooks",
	Run: func(cmd *cobra.Command, args []string) {
		exe, err := os.Executable()
		if err != nil {
			exe = "spotusage" // fall back to relying on PATH
		}
		fmt.Printf(`Add this to your Claude Code settings.json (project or user-level)
under the top-level "hooks" key. If you already have a "hooks" object or array,
merge these entries in rather than overwriting them.

{
  "hooks": {
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": %q,
            "timeout": 5
          }
        ]
      }
    ],
    "Notification": [
      {
        "matcher": "permission_prompt",
        "hooks": [{"type":"command","command":%q}]
      },
      {
        "matcher": "idle_prompt",
        "hooks": [{"type":"command","command":%q}]
      }
    ]
  }
}

UserPromptSubmit: Runs '%s hook check' before every prompt. Exits silently (0)
when usage is under threshold; blocks the prompt with explanation (2) when it
isn't. If the backend isn't running, fails open.

Notification (permission_prompt, idle_prompt): Runs '%s hook notification
<type>' when a session needs permission or is idle. For /cron jobs, marks the
active task as waiting for attention, so the tray can show visual feedback
(e.g., emoji change). Fails open if no active /cron task exists.
`, exe+" hook check", exe+" hook notification permission", exe+" hook notification idle", exe, exe)
	},
}

func init() {
	hookCmd.AddCommand(hookCheckCmd)
	hookCmd.AddCommand(hookNotificationCmd)
	hookCmd.AddCommand(hookPrintConfigCmd)
	rootCmd.AddCommand(hookCmd)
}
