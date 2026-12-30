package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var statusJSON bool

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show SpotUsage gateway status and current Claude usage",
	RunE: func(cmd *cobra.Command, args []string) error {
		var s apiclient.GatewayStatus
		if err := apiclient.New(APIURL()).Get("/api/status", &s); err != nil {
			return err
		}
		if statusJSON {
			enc := json.NewEncoder(os.Stdout)
			return enc.Encode(s)
		}
		printGatewayStatus(s)
		return nil
	},
}

// printGatewayStatus is shared by `status` and `daemon status` so the two
// don't drift into slightly different output formats.
func printGatewayStatus(s apiclient.GatewayStatus) {
	running := "🔴 STOPPED"
	if s.IsRunning {
		running = "🟢 RUNNING"
	}
	gateway := "🟢 OPEN"
	if s.IsBlocked {
		gateway = "🔴 BLOCKED"
	}

	source := "⚠️  estimated (local approximation — see `spotusage status --json` for why)"
	if s.UsageSource == "live" {
		source = "✅ live (Anthropic's own reported usage)"
	}

	fmt.Printf("Backend:  %s\n", running)
	fmt.Printf("Gateway:  %s\n", gateway)
	fmt.Printf("Source:   %s\n", source)
	fmt.Println()
	fmt.Printf("Session (5h):  %s  [threshold %.0f%%]%s\n",
		formatUsage(s.SessionTokensUsed, s.SessionUsagePercent), s.SessionThresholdPercentage,
		formatResumeAt(s.SessionResumeAt))
	fmt.Printf("Weekly (7d):   %s  [threshold %.0f%%]%s\n",
		formatUsage(s.WeeklyTokensUsed, s.WeeklyUsagePercent), s.WeeklyThresholdPercentage,
		formatResumeAt(s.WeeklyResumeAt))
	if s.QueuedRequestCount > 0 {
		fmt.Printf("Queued:        %d request(s)\n", s.QueuedRequestCount)
	}
	fmt.Printf("Last scan:     %s\n", s.LastScan.Format("2006-01-02 15:04:05"))
}

// formatUsage shows a percentage only when a token limit is configured
// (percent >= 0); otherwise it's honest about not knowing the percentage
// rather than displaying a fabricated 0%.
func formatUsage(tokens int64, percent float64) string {
	if percent < 0 {
		return fmt.Sprintf("%d tokens (set a token limit to see %%)", tokens)
	}
	return fmt.Sprintf("%.1f%% (%d tokens)", percent, tokens)
}

// formatResumeAt renders an estimated resume time as a trailing annotation,
// or "" when there's nothing to show (not blocked, or can't be estimated).
// This is an optimistic estimate — see backend/localusage.EstimateResumeTime.
func formatResumeAt(resumeAt *time.Time) string {
	if resumeAt == nil {
		return ""
	}
	until := time.Until(*resumeAt)
	if until < 0 {
		return "  (resuming shortly)"
	}
	return fmt.Sprintf("  — resume ~%s (%s)", resumeAt.Local().Format("15:04 MST"), formatDuration(until))
}

// formatDuration renders a coarse "in Xh Ym" / "in Ym" string — precision
// finer than minutes isn't meaningful for an estimate that assumes zero
// further usage between now and then.
func formatDuration(d time.Duration) string {
	d = d.Round(time.Minute)
	h := d / time.Hour
	m := (d % time.Hour) / time.Minute
	if h > 0 {
		return fmt.Sprintf("in %dh %dm", h, m)
	}
	return fmt.Sprintf("in %dm", m)
}

func init() {
	statusCmd.Flags().BoolVar(&statusJSON, "json", false,
		"output raw GatewayStatus JSON instead of formatted text (e.g. for a statusline script)")
	rootCmd.AddCommand(statusCmd)
}
