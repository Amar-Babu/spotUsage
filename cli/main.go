// Command spotusage is the CLI control panel for the SpotUsage backend —
// the local usage monitor and API gateway that sits in front of a Claude
// subscription and pauses traffic once a configured daily threshold is hit.
package main

import "github.com/amarbabu/spotUsage/cli/cmd"

func main() {
	cmd.Execute()
}
