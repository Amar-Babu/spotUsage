package cmd

import (
	"fmt"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var (
	costsDays      int
	costsByUseCase bool
)

var costsCmd = &cobra.Command{
	Use:   "costs",
	Short: "Show per-provider token usage and cost (from recorded gateway responses)",
	Long: "Shows per-(provider, model) request count, token usage, and cost recorded by the gateway.\n" +
		"Only non-streaming responses whose provider reported usage in a recognized shape are counted — this is a lower bound, not a complete accounting.",
	RunE: func(cmd *cobra.Command, args []string) error {
		if costsByUseCase {
			return runCostsByUseCase()
		}

		var summary []apiclient.ProviderUsageSummary
		path := fmt.Sprintf("/api/usage/providers?days=%d", costsDays)
		if err := apiclient.New(APIURL()).Get(path, &summary); err != nil {
			return err
		}

		if len(summary) == 0 {
			fmt.Printf("No provider usage recorded in the last %d day(s).\n", costsDays)
			return nil
		}

		var totalCost float64
		fmt.Printf("%-20s %-25s %10s %14s %14s %12s\n", "PROVIDER", "MODEL", "REQUESTS", "INPUT TOKENS", "OUTPUT TOKENS", "COST (USD)")
		for _, s := range summary {
			fmt.Printf("%-20s %-25s %10d %14d %14d %12.4f\n", s.ProviderID, s.Model, s.RequestCount, s.InputTokens, s.OutputTokens, s.CostUSD)
			totalCost += s.CostUSD
		}
		fmt.Printf("\nTotal cost (last %d day(s)): $%.4f\n", costsDays, totalCost)
		return nil
	},
}

func runCostsByUseCase() error {
	var summary []apiclient.UseCaseCostSummary
	path := fmt.Sprintf("/api/usage/use-cases?days=%d", costsDays)
	if err := apiclient.New(APIURL()).Get(path, &summary); err != nil {
		return err
	}

	if len(summary) == 0 {
		fmt.Printf("No provider usage recorded in the last %d day(s).\n", costsDays)
		return nil
	}

	var totalCost float64
	fmt.Printf("%-25s %10s %14s %14s %12s\n", "USE CASE", "REQUESTS", "INPUT TOKENS", "OUTPUT TOKENS", "COST (USD)")
	for _, s := range summary {
		label := s.UseCase
		if label == "" {
			label = "(untagged)"
		}
		fmt.Printf("%-25s %10d %14d %14d %12.4f\n", label, s.RequestCount, s.InputTokens, s.OutputTokens, s.CostUSD)
		totalCost += s.CostUSD
	}
	fmt.Printf("\nTotal cost (last %d day(s)): $%.4f\n", costsDays, totalCost)
	fmt.Println("\nTag requests with the X-SpotUsage-Use-Case header to attribute cost to a feature/call-site.")
	return nil
}

func init() {
	costsCmd.Flags().IntVar(&costsDays, "days", 7, "how many days back to summarize")
	costsCmd.Flags().BoolVar(&costsByUseCase, "by-use-case", false, "group by X-SpotUsage-Use-Case header instead of provider+model")
	rootCmd.AddCommand(costsCmd)
}
