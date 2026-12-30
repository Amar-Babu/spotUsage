package cmd

import (
	"fmt"
	"sort"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var providersCmd = &cobra.Command{
	Use:   "providers",
	Short: "Manage upstream LLM providers the gateway can route to",
}

var providersListCmd = &cobra.Command{
	Use:   "list",
	Short: "List configured providers",
	RunE: func(cmd *cobra.Command, args []string) error {
		var cfg apiclient.Config
		if err := apiclient.New(APIURL()).Get("/api/config", &cfg); err != nil {
			return err
		}

		fmt.Println("anthropic (default, always available)")
		if len(cfg.Providers) == 0 {
			fmt.Println("No additional providers configured. Add one with `spotusage providers add <id> --type <anthropic|openai|google> --api-key-env <VAR>`.")
			return nil
		}

		keys := make([]string, 0, len(cfg.Providers))
		for k := range cfg.Providers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			pc := cfg.Providers[k]
			fmt.Printf("%s: type=%s api_key_env=%s", k, pc.Type, pc.APIKeyEnv)
			if pc.BaseURL != "" {
				fmt.Printf(" base_url=%s", pc.BaseURL)
			}
			fmt.Println()
		}
		return nil
	},
}

var (
	providersAddType        string
	providersAddBaseURL     string
	providersAddAPIKeyEnv   string
	providersAddInputPrice  float64
	providersAddOutputPrice float64
)

var providersAddCmd = &cobra.Command{
	Use:   "add <id>",
	Short: "Add or update a provider",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id := args[0]
		if providersAddType != "anthropic" && providersAddType != "openai" && providersAddType != "google" {
			return fmt.Errorf("--type must be one of anthropic, openai, google (got %q)", providersAddType)
		}

		client := apiclient.New(APIURL())
		var cfg apiclient.Config
		if err := client.Get("/api/config", &cfg); err != nil {
			return err
		}

		if cfg.Providers == nil {
			cfg.Providers = make(map[string]apiclient.ProviderConfig)
		}
		pc := apiclient.ProviderConfig{
			Type:      providersAddType,
			BaseURL:   providersAddBaseURL,
			APIKeyEnv: providersAddAPIKeyEnv,
		}
		if providersAddInputPrice != 0 || providersAddOutputPrice != 0 {
			pc.Pricing = &apiclient.ProviderPricing{
				InputPerMillionUSD:  providersAddInputPrice,
				OutputPerMillionUSD: providersAddOutputPrice,
			}
		}
		cfg.Providers[id] = pc

		req := apiclient.ConfigUpdateRequest{Providers: cfg.Providers}
		var resp map[string]string
		if err := client.Post("/api/config", req, &resp); err != nil {
			return err
		}

		fmt.Printf("✅ provider %q configured (type=%s)\n", id, providersAddType)
		return nil
	},
}

var providersRemoveCmd = &cobra.Command{
	Use:   "remove <id>",
	Short: "Remove a provider",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id := args[0]

		client := apiclient.New(APIURL())
		var cfg apiclient.Config
		if err := client.Get("/api/config", &cfg); err != nil {
			return err
		}

		if _, ok := cfg.Providers[id]; !ok {
			return fmt.Errorf("no provider configured with id %q", id)
		}
		delete(cfg.Providers, id)

		req := apiclient.ConfigUpdateRequest{Providers: cfg.Providers}
		var resp map[string]string
		if err := client.Post("/api/config", req, &resp); err != nil {
			return err
		}

		fmt.Printf("✅ removed provider %q\n", id)
		return nil
	},
}

func init() {
	providersAddCmd.Flags().StringVar(&providersAddType, "type", "", "provider type: anthropic, openai, or google (required)")
	providersAddCmd.Flags().StringVar(&providersAddBaseURL, "base-url", "", "override the provider type's default base URL")
	providersAddCmd.Flags().StringVar(&providersAddAPIKeyEnv, "api-key-env", "", "environment variable spotUsage reads this provider's API key from")
	providersAddCmd.Flags().Float64Var(&providersAddInputPrice, "input-price", 0, "$ per million input tokens (optional, for cost tracking)")
	providersAddCmd.Flags().Float64Var(&providersAddOutputPrice, "output-price", 0, "$ per million output tokens (optional, for cost tracking)")
	_ = providersAddCmd.MarkFlagRequired("type")

	providersCmd.AddCommand(providersListCmd)
	providersCmd.AddCommand(providersAddCmd)
	providersCmd.AddCommand(providersRemoveCmd)
	rootCmd.AddCommand(providersCmd)
}
