package cmd

import (
	"fmt"
	"os/exec"
	"runtime"

	"github.com/spf13/cobra"
)

var webCmd = &cobra.Command{
	Use:   "web",
	Short: "Open the SpotUsage web dashboard in your default browser",
	Long: `Opens the browser-based dashboard served by the backend itself
(backend/webui) — the same status, thresholds, and model-mapping controls
as the Electron tray app's full window, reachable from any browser on this
machine without installing the Electron app.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		url := APIURL()
		fmt.Printf("Opening %s in your default browser...\n", url)
		return openBrowser(url)
	},
}

func init() {
	rootCmd.AddCommand(webCmd)
}

// openBrowser shells out to the OS-appropriate "open a URL" command. No
// third-party dependency for this — every supported OS ships one.
func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default: // linux and other unix-likes
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not open browser (try opening %s manually): %w", url, err)
	}
	return nil
}
