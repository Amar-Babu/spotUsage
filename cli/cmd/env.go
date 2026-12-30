package cmd

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

// gatewayBaseURL asks the backend for its configured gateway port rather
// than assuming 8080 — GatewayPort is user-configurable and independent
// of APIURL() (the REST API port), so it can't be derived from the flag.
func gatewayBaseURL() (string, error) {
	var cfg apiclient.Config
	if err := apiclient.New(APIURL()).Get("/api/config", &cfg); err != nil {
		return "", err
	}

	apiURL, err := url.Parse(APIURL())
	if err != nil {
		return "", fmt.Errorf("parse --api-url: %w", err)
	}
	host := apiURL.Hostname()
	if host == "" {
		host = "localhost"
	}

	return fmt.Sprintf("%s://%s:%d", apiURL.Scheme, host, cfg.GatewayPort), nil
}

var envCmd = &cobra.Command{
	Use:   "env",
	Short: "Print a shell export for ANTHROPIC_BASE_URL pointing at the gateway",
	Long: `Prints "export ANTHROPIC_BASE_URL=<gateway-url>", suitable for:

  eval "$(spotusage env)"

After that, any tool respecting ANTHROPIC_BASE_URL routes through the
SpotUsage gateway transparently — no code changes, same pattern
TrueFoundry's Claude Code proxy uses.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		base, err := gatewayBaseURL()
		if err != nil {
			return err
		}
		fmt.Printf("export ANTHROPIC_BASE_URL=%s\n", base)
		return nil
	},
}

var execCmd = &cobra.Command{
	Use:   "exec -- <command> [args...]",
	Short: "Run a command with ANTHROPIC_BASE_URL set to the gateway",
	Long: `Runs the given command as a subprocess with ANTHROPIC_BASE_URL injected,
so it routes through the SpotUsage gateway without needing to export
anything in your shell first:

  spotusage exec -- claude
  spotusage exec -- some-other-anthropic-sdk-tool`,
	// Standard cobra/pflag "--" handling does exactly what's needed here:
	// everything after a literal "--" becomes positional args (the "--"
	// itself stripped), without cobra trying to parse the child command's
	// own flags as its own. DisableFlagParsing would leave the literal "--"
	// in args instead of stripping it — don't set it.
	Args: cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return fmt.Errorf("usage: spotusage exec -- <command> [args...]")
		}

		base, err := gatewayBaseURL()
		if err != nil {
			return err
		}

		child := exec.Command(args[0], args[1:]...)
		child.Stdin = os.Stdin
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		child.Env = append(os.Environ(), "ANTHROPIC_BASE_URL="+base)

		if err := child.Run(); err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				os.Exit(exitErr.ExitCode())
			}
			return fmt.Errorf("run %q: %w", args[0], err)
		}
		return nil
	},
}

func init() {
	rootCmd.AddCommand(envCmd)
	rootCmd.AddCommand(execCmd)
}
