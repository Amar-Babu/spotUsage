package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const (
	defaultAPIURL = "http://localhost:8000"
	envPrefix     = "SPOTUSAGE"
)

var cfgFile string

var rootCmd = &cobra.Command{
	Use:   "spotusage",
	Short: "Control panel for the SpotUsage Claude gateway",
	Long: `spotusage configures and controls the local SpotUsage backend: the
usage monitor and API gateway that sits in front of your Claude subscription
and pauses traffic once you cross a configured daily usage threshold.

Think of it as a personal spot market for your own Claude quota.`,
	SilenceUsage: true,
	// Cobra prints "Error: <msg>" itself by default when RunE returns an
	// error; Execute() below prints its own. Without this, every command
	// error was printed twice.
	SilenceErrors: true,
}

// Execute runs the root command; called from main().
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func init() {
	cobra.OnInitialize(initConfig)

	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "",
		"config file (default $HOME/.spotUsage/cli.yaml)")
	rootCmd.PersistentFlags().String("api-url", defaultAPIURL,
		"SpotUsage backend API URL")

	_ = viper.BindPFlag("api_url", rootCmd.PersistentFlags().Lookup("api-url"))
}

// initConfig wires up Viper: flags > env vars (SPOTUSAGE_*) > config file > defaults.
func initConfig() {
	if cfgFile != "" {
		viper.SetConfigFile(cfgFile)
	} else {
		home, err := os.UserHomeDir()
		cobra.CheckErr(err)

		configDir := filepath.Join(home, ".spotUsage")
		viper.AddConfigPath(configDir)
		viper.SetConfigType("yaml")
		viper.SetConfigName("cli")
	}

	viper.SetEnvPrefix(envPrefix)
	viper.AutomaticEnv()

	// A missing config file is fine — flags/env/defaults still apply.
	_ = viper.ReadInConfig()
}

// APIURL returns the configured backend API base URL, respecting the
// flag > env (SPOTUSAGE_API_URL) > config file > default precedence Viper gives us.
func APIURL() string {
	return viper.GetString("api_url")
}
