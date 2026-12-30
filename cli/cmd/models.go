package cmd

import (
	"fmt"
	"sort"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var modelsCmd = &cobra.Command{
	Use:   "models",
	Short: "Manage model mappings exposed by the gateway (exposed name -> Claude model)",
}

var modelsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List configured model mappings",
	RunE: func(cmd *cobra.Command, args []string) error {
		var cfg apiclient.Config
		if err := apiclient.New(APIURL()).Get("/api/config", &cfg); err != nil {
			return err
		}

		if len(cfg.ModelMappings) == 0 {
			fmt.Println("No model mappings configured. Add one with `spotusage models add <exposed> <claude-model>`.")
			return nil
		}

		keys := make([]string, 0, len(cfg.ModelMappings))
		for k := range cfg.ModelMappings {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Printf("%s -> %s\n", k, cfg.ModelMappings[k])
		}
		return nil
	},
}

var modelsAddCmd = &cobra.Command{
	Use:   "add <exposed-name> <claude-model>",
	Short: "Add or update a model mapping",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		exposed, claudeModel := args[0], args[1]

		client := apiclient.New(APIURL())
		var cfg apiclient.Config
		if err := client.Get("/api/config", &cfg); err != nil {
			return err
		}

		if cfg.ModelMappings == nil {
			cfg.ModelMappings = make(map[string]string)
		}
		cfg.ModelMappings[exposed] = claudeModel

		// The backend replaces the whole map on write, not merges — send
		// the full updated set back, not just the one changed entry.
		req := apiclient.ConfigUpdateRequest{ModelMappings: cfg.ModelMappings}
		var resp map[string]string
		if err := client.Post("/api/config", req, &resp); err != nil {
			return err
		}

		fmt.Printf("✅ %s -> %s\n", exposed, claudeModel)
		return nil
	},
}

var modelsRemoveCmd = &cobra.Command{
	Use:   "remove <exposed-name>",
	Short: "Remove a model mapping",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		exposed := args[0]

		client := apiclient.New(APIURL())
		var cfg apiclient.Config
		if err := client.Get("/api/config", &cfg); err != nil {
			return err
		}

		if _, ok := cfg.ModelMappings[exposed]; !ok {
			return fmt.Errorf("no mapping configured for %q", exposed)
		}
		delete(cfg.ModelMappings, exposed)

		req := apiclient.ConfigUpdateRequest{ModelMappings: cfg.ModelMappings}
		var resp map[string]string
		if err := client.Post("/api/config", req, &resp); err != nil {
			return err
		}

		fmt.Printf("✅ removed %s\n", exposed)
		return nil
	},
}

func init() {
	modelsCmd.AddCommand(modelsListCmd)
	modelsCmd.AddCommand(modelsAddCmd)
	modelsCmd.AddCommand(modelsRemoveCmd)
	rootCmd.AddCommand(modelsCmd)
}
