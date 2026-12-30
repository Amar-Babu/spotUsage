package cmd

import (
	"fmt"
	"sort"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var routesCmd = &cobra.Command{
	Use:   "routes",
	Short: "Manage exposed-model routes to specific providers (takes precedence over `models`)",
}

var routesListCmd = &cobra.Command{
	Use:   "list",
	Short: "List configured model routes",
	RunE: func(cmd *cobra.Command, args []string) error {
		var cfg apiclient.Config
		if err := apiclient.New(APIURL()).Get("/api/config", &cfg); err != nil {
			return err
		}

		if len(cfg.ModelRoutes) == 0 {
			fmt.Println("No model routes configured. Add one with `spotusage routes add <exposed-model> --provider <id> --model <target-model>`.")
			return nil
		}

		keys := make([]string, 0, len(cfg.ModelRoutes))
		for k := range cfg.ModelRoutes {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			r := cfg.ModelRoutes[k]
			fmt.Printf("%s -> provider=%s model=%s\n", k, r.Provider, r.Model)
		}
		return nil
	},
}

var (
	routesAddProvider string
	routesAddModel    string
)

var routesAddCmd = &cobra.Command{
	Use:   "add <exposed-model>",
	Short: "Add or update a model route",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		exposed := args[0]

		client := apiclient.New(APIURL())
		var cfg apiclient.Config
		if err := client.Get("/api/config", &cfg); err != nil {
			return err
		}

		if cfg.ModelRoutes == nil {
			cfg.ModelRoutes = make(map[string]apiclient.ModelRoute)
		}
		cfg.ModelRoutes[exposed] = apiclient.ModelRoute{
			Provider: routesAddProvider,
			Model:    routesAddModel,
		}

		req := apiclient.ConfigUpdateRequest{ModelRoutes: cfg.ModelRoutes}
		var resp map[string]string
		if err := client.Post("/api/config", req, &resp); err != nil {
			return err
		}

		fmt.Printf("✅ %s -> provider=%s model=%s\n", exposed, routesAddProvider, routesAddModel)
		return nil
	},
}

var routesRemoveCmd = &cobra.Command{
	Use:   "remove <exposed-model>",
	Short: "Remove a model route",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		exposed := args[0]

		client := apiclient.New(APIURL())
		var cfg apiclient.Config
		if err := client.Get("/api/config", &cfg); err != nil {
			return err
		}

		if _, ok := cfg.ModelRoutes[exposed]; !ok {
			return fmt.Errorf("no route configured for %q", exposed)
		}
		delete(cfg.ModelRoutes, exposed)

		req := apiclient.ConfigUpdateRequest{ModelRoutes: cfg.ModelRoutes}
		var resp map[string]string
		if err := client.Post("/api/config", req, &resp); err != nil {
			return err
		}

		fmt.Printf("✅ removed route %s\n", exposed)
		return nil
	},
}

func init() {
	routesAddCmd.Flags().StringVar(&routesAddProvider, "provider", "", "provider id to route to (required)")
	routesAddCmd.Flags().StringVar(&routesAddModel, "model", "", "target model name on that provider (required)")
	_ = routesAddCmd.MarkFlagRequired("provider")
	_ = routesAddCmd.MarkFlagRequired("model")

	routesCmd.AddCommand(routesListCmd)
	routesCmd.AddCommand(routesAddCmd)
	routesCmd.AddCommand(routesRemoveCmd)
	rootCmd.AddCommand(routesCmd)
}
