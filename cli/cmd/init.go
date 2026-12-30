package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Interactive first-run wizard to configure SpotUsage",
	Long: `Sets up SpotUsage for the first time with sensible defaults. You can
always change these settings later with 'spotusage config set'.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		fmt.Println("Welcome to SpotUsage! Let's get you set up.")
		fmt.Println()

		reader := bufio.NewReader(os.Stdin)

		// Session threshold
		sessionThreshold := promptFloat(reader,
			"Session (5h) usage threshold (0-100 percent) [default: 80]: ",
			80)

		// Weekly threshold
		weeklyThreshold := promptFloat(reader,
			"Weekly (7d) usage threshold (0-100 percent) [default: 80]: ",
			80)

		// Session token limit (optional)
		sessionLimit := promptInt(reader,
			"Session token limit (optional, leave blank to skip) [default: none]: ",
			-1)

		// Weekly token limit (optional)
		weeklyLimit := promptInt(reader,
			"Weekly token limit (optional, leave blank to skip) [default: none]: ",
			-1)

		// Build the config update request
		req := apiclient.ConfigUpdateRequest{
			SessionThresholdPercentage: sessionThreshold,
			WeeklyThresholdPercentage:  weeklyThreshold,
		}

		if sessionLimit > 0 {
			req.SessionTokenLimit = int64(sessionLimit)
		}
		if weeklyLimit > 0 {
			req.WeeklyTokenLimit = int64(weeklyLimit)
		}

		// Apply configuration
		fmt.Println("\nApplying configuration...")
		var resp map[string]string
		if err := apiclient.New(APIURL()).Post("/api/config", req, &resp); err != nil {
			return fmt.Errorf("failed to apply configuration: %w", err)
		}
		fmt.Println("✅ Configuration saved")

		// Offer to install hook
		fmt.Println()
		if promptYesNo(reader, "Install the Claude Code hook to block prompts when thresholds are exceeded? (y/n) [default: yes]: ", true) {
			fmt.Println("\nRun this to install the hook into your Claude Code settings.json:")
			fmt.Println()
			fmt.Println("  spotusage hook print-config")
			fmt.Println()
			fmt.Println("Then copy and merge the output into your ~/.claude/settings.json")
			fmt.Println("(or .claude/settings.json in your project directory).")
		}

		// Offer to start daemon
		fmt.Println()
		if promptYesNo(reader, "Start the backend daemon now? (y/n) [default: yes]: ", true) {
			fmt.Println()
			return daemonStartCmd.RunE(cmd, args)
		}

		// Offer to install for persistence (macOS)
		fmt.Println()
		if promptYesNo(reader, "Set up SpotUsage to start automatically on login? (y/n) [default: yes]: ", true) {
			fmt.Println("\nRun this to install SpotUsage as a persistent macOS LaunchAgent:")
			fmt.Println()
			fmt.Println("  bash scripts/install-mac-app.sh")
			fmt.Println()
			fmt.Println("This will start the daemon and tray app at login.")
		}

		fmt.Println("\n✅ Setup complete! Next steps:")
		fmt.Println("  1. Run `spotusage daemon start` to start the backend")
		fmt.Println("  2. Run `spotusage hook print-config` to install the Claude Code hook")
		fmt.Println("  3. Run `spotusage status` to see current usage")
		fmt.Println("  4. (Optional) Run `bash scripts/install-mac-app.sh` for automatic startup")
		fmt.Println()
		return nil
	},
}

// promptFloat reads a float from the user with a default value
func promptFloat(reader *bufio.Reader, prompt string, defaultVal float64) float64 {
	for {
		fmt.Print(prompt)
		input, _ := reader.ReadString('\n')
		input = strings.TrimSpace(input)

		if input == "" {
			return defaultVal
		}

		if val, err := strconv.ParseFloat(input, 64); err == nil && val >= 0 && val <= 100 {
			return val
		}

		fmt.Println("Please enter a number between 0 and 100")
	}
}

// promptInt reads an int from the user with a default value (-1 means optional/skip)
func promptInt(reader *bufio.Reader, prompt string, defaultVal int) int {
	for {
		fmt.Print(prompt)
		input, _ := reader.ReadString('\n')
		input = strings.TrimSpace(input)

		if input == "" {
			return defaultVal
		}

		if val, err := strconv.ParseInt(input, 10, 64); err == nil && val > 0 {
			return int(val)
		}

		fmt.Println("Please enter a positive number (or leave blank to skip)")
	}
}

// promptYesNo reads a yes/no response from the user
func promptYesNo(reader *bufio.Reader, prompt string, defaultVal bool) bool {
	for {
		fmt.Print(prompt)
		input, _ := reader.ReadString('\n')
		input = strings.TrimSpace(input)

		if input == "" {
			return defaultVal
		}

		switch strings.ToLower(input) {
		case "y", "yes":
			return true
		case "n", "no":
			return false
		default:
			fmt.Println("Please answer 'y' or 'n'")
		}
	}
}

func init() {
	rootCmd.AddCommand(initCmd)
}
