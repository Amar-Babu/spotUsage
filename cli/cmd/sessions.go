package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var sessionsCmd = &cobra.Command{
	Use:   "sessions",
	Short: "Diagnostics for automatic session resume (see 'config set --auto-resume-sessions')",
	Long: `Automatic session resume is designed to need zero day-to-day interaction —
once enabled, any Claude Code session blocked by usage thresholds gets
resumed on its own when quota resets, no /cron setup required. This
command is a diagnostic to see what's currently tracked, not something
you need to run routinely.`,
}

var sessionsStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "List sessions tracked for automatic resume",
	RunE: func(cmd *cobra.Command, args []string) error {
		jsonOutput, _ := cmd.Flags().GetBool("json")

		var sessions []apiclient.PausedSession
		if err := apiclient.New(APIURL()).Get("/api/sessions/blocked", &sessions); err != nil {
			return err
		}

		if jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(sessions)
		}

		if len(sessions) == 0 {
			fmt.Println("No blocked sessions tracked.")
			return nil
		}

		fmt.Println("Tracked sessions:")
		for _, s := range sessions {
			fmt.Printf("  [%s] %s\n", s.Status, s.SessionID)
			if s.Cwd != "" {
				fmt.Printf("    cwd: %s\n", s.Cwd)
			}
			if s.ResumeAt != nil {
				fmt.Printf("    Resume at: %s (axis: %s)\n", s.ResumeAt.Format(time.RFC3339), s.Axis)
			}
			if s.ErrorMessage != nil && *s.ErrorMessage != "" {
				fmt.Printf("    Error: %s\n", *s.ErrorMessage)
			}
		}
		return nil
	},
}

func init() {
	sessionsCmd.AddCommand(sessionsStatusCmd)
	sessionsStatusCmd.Flags().BoolP("json", "j", false, "Output as JSON")
	rootCmd.AddCommand(sessionsCmd)
}
