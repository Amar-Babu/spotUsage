package cmd

import (
	"fmt"
	"sort"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var limitsCmd = &cobra.Command{
	Use:   "limits",
	Short: "Manage requests-per-minute rate limits, per provider and per model",
}

var limitsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List configured rate limits",
	RunE: func(cmd *cobra.Command, args []string) error {
		var cfg apiclient.Config
		if err := apiclient.New(APIURL()).Get("/api/config", &cfg); err != nil {
			return err
		}

		if len(cfg.RateLimitPerProviderRPM) == 0 && len(cfg.RateLimitPerModelRPM) == 0 {
			fmt.Println("No rate limits configured. Add one with `spotusage limits set --provider <id>|--model <name> --rpm N`.")
			return nil
		}

		if len(cfg.RateLimitPerProviderRPM) > 0 {
			fmt.Println("Per-provider:")
			keys := make([]string, 0, len(cfg.RateLimitPerProviderRPM))
			for k := range cfg.RateLimitPerProviderRPM {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Printf("  %s: %d req/min\n", k, cfg.RateLimitPerProviderRPM[k])
			}
		}
		if len(cfg.RateLimitPerModelRPM) > 0 {
			fmt.Println("Per-model:")
			keys := make([]string, 0, len(cfg.RateLimitPerModelRPM))
			for k := range cfg.RateLimitPerModelRPM {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Printf("  %s: %d req/min\n", k, cfg.RateLimitPerModelRPM[k])
			}
		}
		return nil
	},
}

var (
	limitsSetProvider string
	limitsSetModel    string
	limitsSetRPM      int
)

var limitsSetCmd = &cobra.Command{
	Use:   "set",
	Short: "Set (or update) a rate limit for a provider or a model",
	RunE: func(cmd *cobra.Command, args []string) error {
		if limitsSetProvider == "" && limitsSetModel == "" {
			return fmt.Errorf("pass --provider or --model")
		}
		if limitsSetRPM <= 0 {
			return fmt.Errorf("--rpm must be positive")
		}

		client := apiclient.New(APIURL())
		var cfg apiclient.Config
		if err := client.Get("/api/config", &cfg); err != nil {
			return err
		}

		req := apiclient.ConfigUpdateRequest{}
		if limitsSetProvider != "" {
			if cfg.RateLimitPerProviderRPM == nil {
				cfg.RateLimitPerProviderRPM = make(map[string]int)
			}
			cfg.RateLimitPerProviderRPM[limitsSetProvider] = limitsSetRPM
			req.RateLimitPerProviderRPM = cfg.RateLimitPerProviderRPM
			req.RateLimitPerModelRPM = cfg.RateLimitPerModelRPM
		}
		if limitsSetModel != "" {
			if cfg.RateLimitPerModelRPM == nil {
				cfg.RateLimitPerModelRPM = make(map[string]int)
			}
			cfg.RateLimitPerModelRPM[limitsSetModel] = limitsSetRPM
			req.RateLimitPerModelRPM = cfg.RateLimitPerModelRPM
			req.RateLimitPerProviderRPM = cfg.RateLimitPerProviderRPM
		}

		var resp map[string]string
		if err := client.Post("/api/config", req, &resp); err != nil {
			return err
		}
		fmt.Println("✅ Rate limit updated")
		return nil
	},
}

var (
	limitsRemoveProvider string
	limitsRemoveModel    string
)

var limitsRemoveCmd = &cobra.Command{
	Use:   "remove",
	Short: "Remove a rate limit for a provider or a model",
	RunE: func(cmd *cobra.Command, args []string) error {
		if limitsRemoveProvider == "" && limitsRemoveModel == "" {
			return fmt.Errorf("pass --provider or --model")
		}

		client := apiclient.New(APIURL())
		var cfg apiclient.Config
		if err := client.Get("/api/config", &cfg); err != nil {
			return err
		}

		req := apiclient.ConfigUpdateRequest{
			RateLimitPerProviderRPM: cfg.RateLimitPerProviderRPM,
			RateLimitPerModelRPM:    cfg.RateLimitPerModelRPM,
		}
		if limitsRemoveProvider != "" {
			delete(req.RateLimitPerProviderRPM, limitsRemoveProvider)
		}
		if limitsRemoveModel != "" {
			delete(req.RateLimitPerModelRPM, limitsRemoveModel)
		}

		var resp map[string]string
		if err := client.Post("/api/config", req, &resp); err != nil {
			return err
		}
		fmt.Println("✅ Rate limit removed")
		return nil
	},
}

func init() {
	limitsSetCmd.Flags().StringVar(&limitsSetProvider, "provider", "", "provider ID to rate-limit")
	limitsSetCmd.Flags().StringVar(&limitsSetModel, "model", "", "exposed model name to rate-limit")
	limitsSetCmd.Flags().IntVar(&limitsSetRPM, "rpm", 0, "max requests per minute (required)")

	limitsRemoveCmd.Flags().StringVar(&limitsRemoveProvider, "provider", "", "provider ID to remove the limit for")
	limitsRemoveCmd.Flags().StringVar(&limitsRemoveModel, "model", "", "exposed model name to remove the limit for")

	limitsCmd.AddCommand(limitsListCmd)
	limitsCmd.AddCommand(limitsSetCmd)
	limitsCmd.AddCommand(limitsRemoveCmd)
	rootCmd.AddCommand(limitsCmd)
}
