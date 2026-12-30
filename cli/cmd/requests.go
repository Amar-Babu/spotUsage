package cmd

import (
	"fmt"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var requestsLimit int

var requestsCmd = &cobra.Command{
	Use:   "requests",
	Short: "Show recent gateway request trace log (blocked, cached, proxied, etc.)",
	RunE: func(cmd *cobra.Command, args []string) error {
		var traces []apiclient.RequestTrace
		path := fmt.Sprintf("/api/requests?limit=%d", requestsLimit)
		if err := apiclient.New(APIURL()).Get(path, &traces); err != nil {
			return err
		}

		if len(traces) == 0 {
			fmt.Println("No requests recorded yet.")
			return nil
		}

		fmt.Printf("%-20s %-6s %-4s %-20s %-15s %-8s %6s %8s\n", "TIME", "METHOD", "CODE", "PROVIDER", "MODEL", "OUTCOME", "CACHE", "LATENCY")
		for _, t := range traces {
			cacheMark := "-"
			if t.CacheHit {
				cacheMark = "hit"
			}
			fmt.Printf("%-20s %-6s %-4d %-20s %-15s %-8s %6s %6dms\n",
				t.RequestedAt.Format("2006-01-02 15:04:05"), t.Method, t.StatusCode, t.ProviderID, t.Model, t.Outcome, cacheMark, t.LatencyMs)
		}
		return nil
	},
}

func init() {
	requestsCmd.Flags().IntVar(&requestsLimit, "limit", 50, "how many recent requests to show")
	rootCmd.AddCommand(requestsCmd)
}
