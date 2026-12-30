package cmd

import (
	"fmt"
	"sort"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "View or update SpotUsage backend configuration",
}

var configGetCmd = &cobra.Command{
	Use:   "get",
	Short: "Print the current configuration",
	RunE: func(cmd *cobra.Command, args []string) error {
		var cfg apiclient.Config
		if err := apiclient.New(APIURL()).Get("/api/config", &cfg); err != nil {
			return err
		}

		fmt.Printf("Session threshold:   %.0f%%\n", cfg.SessionThresholdPercentage)
		if cfg.SessionTokenLimit > 0 {
			fmt.Printf("Session token limit: %d\n", cfg.SessionTokenLimit)
		} else {
			fmt.Println("Session token limit: (not set — set with `config set --session-limit-tokens`)")
		}
		fmt.Printf("Weekly threshold:    %.0f%%\n", cfg.WeeklyThresholdPercentage)
		if cfg.WeeklyTokenLimit > 0 {
			fmt.Printf("Weekly token limit:  %d\n", cfg.WeeklyTokenLimit)
		} else {
			fmt.Println("Weekly token limit:  (not set — set with `config set --weekly-limit-tokens`)")
		}
		fmt.Printf("Refresh interval:    %ds\n", cfg.RefreshIntervalSeconds)
		fmt.Printf("Gateway Enabled:     %t\n", cfg.GatewayEnabled)
		fmt.Printf("Gateway Port:        %d\n", cfg.GatewayPort)
		fmt.Printf("API Port:            %d\n", cfg.APIPort)
		fmt.Printf("Notification Freq:   every %d%%\n", cfg.NotificationFreq)
		fmt.Printf("Cron Durable Resume: %t\n", cfg.CronDurableResumeEnabled)
		fmt.Printf("Auto Resume Sessions: %t\n", cfg.AutoResumeSessionsEnabled)
		fmt.Printf("Auto Dispatch: %t (min headroom %.0f points)\n",
			cfg.AutoDispatchEnabled, cfg.AutoDispatchMinHeadroom)
		fmt.Printf("Session Threshold Enabled: %t\n", cfg.SessionThresholdEnabled)
		fmt.Printf("Weekly Threshold Enabled:  %t\n", cfg.WeeklyThresholdEnabled)
		if cfg.DailyBudgetUSD > 0 {
			fmt.Printf("Daily Budget:        $%.2f (%s)\n", cfg.DailyBudgetUSD, cfg.DailyBudgetEnforcement)
		} else {
			fmt.Println("Daily Budget:        (not set — set with `config set --daily-budget-usd`)")
		}
		fmt.Println("Model Mappings:")
		if len(cfg.ModelMappings) == 0 {
			fmt.Println("  (none configured)")
			return nil
		}
		keys := make([]string, 0, len(cfg.ModelMappings))
		for k := range cfg.ModelMappings {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Printf("  %s -> %s\n", k, cfg.ModelMappings[k])
		}
		return nil
	},
}

var (
	setSessionThreshold        float64
	setSessionLimit            int64
	setWeeklyThreshold         float64
	setWeeklyLimit             int64
	setRefreshInterval         int
	setCronDurableResume       string // "true", "false", or empty (not set)
	setAutoResumeSessions      string // "true", "false", or empty (not set)
	setAutoDispatch            string // "true", "false", or empty (not set)
	setAutoDispatchMinHeadroom float64
	setSessionThresholdEnabled string // "true", "false", or empty (not set)
	setWeeklyThresholdEnabled  string // "true", "false", or empty (not set)
	setDailyBudgetUSD          float64
	setDailyBudgetEnforcement  string // "warn", "block", or empty (not set)
)

var configSetCmd = &cobra.Command{
	Use:   "set",
	Short: "Update configuration",
	RunE: func(cmd *cobra.Command, args []string) error {
		req := apiclient.ConfigUpdateRequest{}
		changed := false

		if cmd.Flags().Changed("session-threshold") {
			if setSessionThreshold <= 0 || setSessionThreshold > 100 {
				return fmt.Errorf("--session-threshold must be between 0 and 100, got %v", setSessionThreshold)
			}
			req.SessionThresholdPercentage = setSessionThreshold
			changed = true
		}
		if cmd.Flags().Changed("session-limit-tokens") {
			if setSessionLimit <= 0 {
				return fmt.Errorf("--session-limit-tokens must be positive, got %v", setSessionLimit)
			}
			req.SessionTokenLimit = setSessionLimit
			changed = true
		}
		if cmd.Flags().Changed("weekly-threshold") {
			if setWeeklyThreshold <= 0 || setWeeklyThreshold > 100 {
				return fmt.Errorf("--weekly-threshold must be between 0 and 100, got %v", setWeeklyThreshold)
			}
			req.WeeklyThresholdPercentage = setWeeklyThreshold
			changed = true
		}
		if cmd.Flags().Changed("weekly-limit-tokens") {
			if setWeeklyLimit <= 0 {
				return fmt.Errorf("--weekly-limit-tokens must be positive, got %v", setWeeklyLimit)
			}
			req.WeeklyTokenLimit = setWeeklyLimit
			changed = true
		}
		if cmd.Flags().Changed("refresh-interval") {
			if setRefreshInterval <= 0 {
				return fmt.Errorf("--refresh-interval must be positive (seconds), got %v", setRefreshInterval)
			}
			req.RefreshIntervalSeconds = setRefreshInterval
			changed = true
		}
		if cmd.Flags().Changed("cron-durable-resume") {
			var val bool
			switch setCronDurableResume {
			case "true":
				val = true
			case "false":
				val = false
			default:
				return fmt.Errorf("--cron-durable-resume must be 'true' or 'false', got %q", setCronDurableResume)
			}
			req.CronDurableResumeEnabled = &val
			changed = true
		}
		if cmd.Flags().Changed("auto-resume-sessions") {
			var val bool
			switch setAutoResumeSessions {
			case "true":
				val = true
			case "false":
				val = false
			default:
				return fmt.Errorf("--auto-resume-sessions must be 'true' or 'false', got %q", setAutoResumeSessions)
			}
			req.AutoResumeSessionsEnabled = &val
			changed = true
		}
		if cmd.Flags().Changed("auto-dispatch") {
			var val bool
			switch setAutoDispatch {
			case "true":
				val = true
			case "false":
				val = false
			default:
				return fmt.Errorf("--auto-dispatch must be 'true' or 'false', got %q", setAutoDispatch)
			}
			req.AutoDispatchEnabled = &val
			changed = true
		}
		if cmd.Flags().Changed("auto-dispatch-min-headroom") {
			if setAutoDispatchMinHeadroom < 0 || setAutoDispatchMinHeadroom > 100 {
				return fmt.Errorf("--auto-dispatch-min-headroom must be between 0 and 100, got %v", setAutoDispatchMinHeadroom)
			}
			req.AutoDispatchMinHeadroom = &setAutoDispatchMinHeadroom
			changed = true
		}
		if cmd.Flags().Changed("session-threshold-enabled") {
			var val bool
			switch setSessionThresholdEnabled {
			case "true":
				val = true
			case "false":
				val = false
			default:
				return fmt.Errorf("--session-threshold-enabled must be 'true' or 'false', got %q", setSessionThresholdEnabled)
			}
			req.SessionThresholdEnabled = &val
			changed = true
		}
		if cmd.Flags().Changed("weekly-threshold-enabled") {
			var val bool
			switch setWeeklyThresholdEnabled {
			case "true":
				val = true
			case "false":
				val = false
			default:
				return fmt.Errorf("--weekly-threshold-enabled must be 'true' or 'false', got %q", setWeeklyThresholdEnabled)
			}
			req.WeeklyThresholdEnabled = &val
			changed = true
		}

		if cmd.Flags().Changed("daily-budget-usd") {
			if setDailyBudgetUSD < 0 {
				return fmt.Errorf("--daily-budget-usd must not be negative, got %v", setDailyBudgetUSD)
			}
			req.DailyBudgetUSD = setDailyBudgetUSD
			changed = true
		}
		if cmd.Flags().Changed("daily-budget-enforcement") {
			if setDailyBudgetEnforcement != "warn" && setDailyBudgetEnforcement != "block" {
				return fmt.Errorf("--daily-budget-enforcement must be 'warn' or 'block', got %q", setDailyBudgetEnforcement)
			}
			req.DailyBudgetEnforcement = setDailyBudgetEnforcement
			changed = true
		}

		if !changed {
			return fmt.Errorf("nothing to update: pass at least one of --session-threshold, " +
				"--session-limit-tokens, --weekly-threshold, --weekly-limit-tokens, --refresh-interval, " +
				"--cron-durable-resume, --auto-resume-sessions, --auto-dispatch, --auto-dispatch-min-headroom, --session-threshold-enabled, --weekly-threshold-enabled, --daily-budget-usd, --daily-budget-enforcement")
		}

		var resp map[string]string
		if err := apiclient.New(APIURL()).Post("/api/config", req, &resp); err != nil {
			return err
		}

		fmt.Println("✅ Configuration updated")
		return nil
	},
}

func init() {
	configSetCmd.Flags().Float64Var(&setSessionThreshold, "session-threshold", 0,
		"session (5h) usage threshold percentage (0-100) at which the gateway pauses")
	configSetCmd.Flags().Int64Var(&setSessionLimit, "session-limit-tokens", 0,
		"session (5h) token limit — check Claude Code's /status for your plan's actual number")
	configSetCmd.Flags().Float64Var(&setWeeklyThreshold, "weekly-threshold", 0,
		"weekly (7d) usage threshold percentage (0-100) at which the gateway pauses")
	configSetCmd.Flags().Int64Var(&setWeeklyLimit, "weekly-limit-tokens", 0,
		"weekly (7d) token limit — check Claude Code's /status for your plan's actual number")
	configSetCmd.Flags().IntVar(&setRefreshInterval, "refresh-interval", 0,
		"how often (seconds) the backend re-scans local usage; varies by how often you want fresh numbers")
	configSetCmd.Flags().StringVar(&setCronDurableResume, "cron-durable-resume", "",
		"enable/disable durable watcher for /cron jobs (true/false); allows resuming across reboots")
	configSetCmd.Flags().StringVar(&setAutoResumeSessions, "auto-resume-sessions", "",
		"enable/disable automatic resume for ANY blocked session, not just /cron jobs (true/false); "+
			"zero manual intervention once your quota resets — see 'spotusage sessions status'")
	configSetCmd.Flags().StringVar(&setAutoDispatch, "auto-dispatch", "",
		"enable/disable auto-starting QUEUED /cron jobs when quota headroom exists (true/false). "+
			"Off by default: this spawns an agent that spends quota and edits files unattended, "+
			"unlike --auto-resume-sessions which only continues work you started")
	configSetCmd.Flags().Float64Var(&setAutoDispatchMinHeadroom, "auto-dispatch-min-headroom", 0,
		"percentage points that must remain below BOTH thresholds before auto-dispatch starts a job (default 20)")
	configSetCmd.Flags().StringVar(&setSessionThresholdEnabled, "session-threshold-enabled", "",
		"enable/disable session (5h) threshold blocking entirely (true/false); off means this axis never blocks")
	configSetCmd.Flags().StringVar(&setWeeklyThresholdEnabled, "weekly-threshold-enabled", "",
		"enable/disable weekly (7d) threshold blocking entirely (true/false); off means this axis never blocks")
	configSetCmd.Flags().Float64Var(&setDailyBudgetUSD, "daily-budget-usd", 0,
		"cap on rolling-24h provider spend in USD (requires provider Pricing configured); 0 = unconfigured")
	configSetCmd.Flags().StringVar(&setDailyBudgetEnforcement, "daily-budget-enforcement", "",
		"what happens once daily-budget-usd is reached: 'warn' (log only, default) or 'block' (reject new requests with 402)")

	configCmd.AddCommand(configGetCmd)
	configCmd.AddCommand(configSetCmd)
	rootCmd.AddCommand(configCmd)
}
