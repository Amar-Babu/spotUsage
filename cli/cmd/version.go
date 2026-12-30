package cmd

import (
	"fmt"

	"github.com/amarbabu/spotUsage/version"
	"github.com/spf13/cobra"
)

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the spotusage CLI version",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Printf("spotusage %s (commit %s, built %s)\n",
			version.Version, version.Commit, version.BuildDate)
	},
}

func init() {
	rootCmd.AddCommand(versionCmd)
}
