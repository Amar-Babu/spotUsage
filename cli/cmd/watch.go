package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var watchInterval time.Duration

// watchLineCount is fixed so the ANSI redraw logic never has to reconcile
// a varying number of previously-printed lines — both the success and
// error render paths always emit exactly this many lines (padding with
// blanks as needed).
const watchLineCount = 5

var watchCmd = &cobra.Command{
	Use:   "watch",
	Short: "Live-updating terminal view of session/weekly Claude usage",
	Long: `Polls the backend on an interval and redraws a live view of session
(5h) and weekly (7d) usage in place, like a tiny top(1) for your Claude quota.

Ctrl+C to exit.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		client := apiclient.New(APIURL())
		first := true

		redraw := func(lines []string) {
			if !first {
				fmt.Printf("\033[%dA", watchLineCount) // cursor up to the start of the last render
			}
			for _, l := range lines {
				fmt.Printf("\033[2K%s\n", l) // clear the line, then print
			}
			first = false
		}

		render := func() {
			var s apiclient.GatewayStatus
			if err := client.Get("/api/status", &s); err != nil {
				redraw(watchErrorLines(err))
				return
			}
			redraw(watchStatusLines(s))
		}

		fmt.Println("Watching SpotUsage — Ctrl+C to exit")
		render()

		ticker := time.NewTicker(watchInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				fmt.Println("\nStopped.")
				return nil
			case <-ticker.C:
				render()
			}
		}
	},
}

func watchStatusLines(s apiclient.GatewayStatus) []string {
	running := "🔴 STOPPED"
	if s.IsRunning {
		running = "🟢 RUNNING"
	}
	gateway := "🟢 OPEN"
	if s.IsBlocked {
		gateway = "🔴 BLOCKED"
	}

	return []string{
		fmt.Sprintf("Backend: %s   Gateway: %s", running, gateway),
		fmt.Sprintf("Session (5h)  %s  %s", watchBar(s.SessionUsagePercent), formatResumeAt(s.SessionResumeAt)),
		fmt.Sprintf("Weekly  (7d)  %s  %s", watchBar(s.WeeklyUsagePercent), formatResumeAt(s.WeeklyResumeAt)),
		"",
		fmt.Sprintf("Last scan: %s", s.LastScan.Format("15:04:05")),
	}
}

func watchErrorLines(err error) []string {
	lines := make([]string, watchLineCount)
	lines[0] = fmt.Sprintf("⚠ %v", err)
	for i := 1; i < watchLineCount; i++ {
		lines[i] = ""
	}
	return lines
}

// watchBar renders a 20-cell block bar. percent < 0 (no token limit
// configured) shows a flat, unfilled bar with "unknown" instead of a
// fabricated fill level.
func watchBar(percent float64) string {
	const width = 20
	if percent < 0 {
		return fmt.Sprintf("[%s] unknown%%", strings.Repeat("░", width))
	}
	p := percent
	if p > 100 {
		p = 100
	}
	filled := int(p / 100 * float64(width))
	return fmt.Sprintf("[%s%s] %5.1f%%",
		strings.Repeat("█", filled), strings.Repeat("░", width-filled), percent)
}

func init() {
	watchCmd.Flags().DurationVar(&watchInterval, "interval", 5*time.Second,
		"how often to refresh (e.g. 3s, 10s)")
	rootCmd.AddCommand(watchCmd)
}
