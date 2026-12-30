package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Manage gateway auth tokens",
	Long: `Mint, list, and revoke the short-lived tokens the gateway proxy demands via
the X-SpotUsage-Gateway-Token header when Config.GatewayAuthRequired is on
(see 'spotusage config set --gateway-auth-required=true'). Off by default —
loopback-only binding is the baseline trust boundary; this is an opt-in
extra layer for anyone whose tooling can send a custom header.`,
}

var authTokenCmd = &cobra.Command{
	Use:   "token",
	Short: "Mint a new gateway auth token (valid 1 hour)",
	RunE: func(cmd *cobra.Command, args []string) error {
		label, _ := cmd.Flags().GetString("label")

		var resp apiclient.IssueGatewayTokenResponse
		if err := apiclient.New(APIURL()).Post("/api/auth/token", map[string]string{"label": label}, &resp); err != nil {
			return err
		}

		fmt.Println(resp.Token)
		fmt.Fprintf(os.Stderr, "\nID: %s\nExpires: %s\nHeader: %s: <token>\n",
			resp.ID, resp.ExpiresAt.Format(time.RFC3339), resp.Header)
		fmt.Fprintf(os.Stderr, "\nExample: curl -H \"%s: %s\" http://localhost:8080/v1/messages ...\n",
			resp.Header, resp.Token)
		return nil
	},
}

var authListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all registered gateway connections (issued tokens)",
	RunE: func(cmd *cobra.Command, args []string) error {
		jsonOutput, _ := cmd.Flags().GetBool("json")

		var tokens []apiclient.GatewayToken
		if err := apiclient.New(APIURL()).Get("/api/auth/tokens", &tokens); err != nil {
			return err
		}

		if jsonOutput {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(tokens)
		}

		if len(tokens) == 0 {
			fmt.Println("No gateway tokens have been issued yet.")
			return nil
		}

		now := time.Now()
		for _, t := range tokens {
			status := "active"
			if t.Revoked {
				status = "revoked"
			} else if now.After(t.ExpiresAt) {
				status = "expired"
			}

			label := t.Label
			if label == "" {
				label = "(unlabeled)"
			}

			connectedFor := now.Sub(t.IssuedAt).Round(time.Second)
			lastUsed := "never"
			if t.LastUsedAt != nil {
				lastUsed = t.LastUsedAt.Format(time.RFC3339)
			}

			fmt.Printf("%s  [%s]  %s\n", t.ID, status, label)
			fmt.Printf("  issued %s ago, expires %s\n", connectedFor, t.ExpiresAt.Format(time.RFC3339))
			fmt.Printf("  requests: %d, last used: %s\n\n", t.RequestCount, lastUsed)
		}
		return nil
	},
}

var authRevokeCmd = &cobra.Command{
	Use:   "revoke <token-id>",
	Short: "Revoke a gateway token immediately",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := apiclient.New(APIURL()).Delete("/api/auth/tokens/"+args[0], nil); err != nil {
			return err
		}
		fmt.Printf("Revoked token %s\n", args[0])
		return nil
	},
}

func init() {
	authTokenCmd.Flags().String("label", "", "Optional human-readable label for this connection")
	authListCmd.Flags().BoolP("json", "j", false, "Output as JSON")

	authCmd.AddCommand(authTokenCmd, authListCmd, authRevokeCmd)
	rootCmd.AddCommand(authCmd)
}
