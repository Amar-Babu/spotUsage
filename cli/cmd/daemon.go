package cmd

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var daemonCmd = &cobra.Command{
	Use:   "daemon",
	Short: "Manage the SpotUsage backend process lifecycle",
}

func spotUsageDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".spotUsage")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func pidFilePath() (string, error) {
	dir, err := spotUsageDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "backend.pid"), nil
}

func readPID() (int, error) {
	path, err := pidFilePath()
	if err != nil {
		return 0, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(data)))
}

func writePID(pid int) error {
	path, err := pidFilePath()
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strconv.Itoa(pid)), 0o644)
}

func removePIDFile() {
	if path, err := pidFilePath(); err == nil {
		_ = os.Remove(path)
	}
}

// isProcessAlive checks liveness via signal 0, which the OS validates
// without actually delivering anything to the target process.
func isProcessAlive(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return process.Signal(syscall.Signal(0)) == nil
}

// findBackendBinary looks next to the running spotusage executable first
// (matches the Makefile's bin/ layout), then falls back to PATH.
func findBackendBinary() (string, error) {
	const name = "spotUsage-backend"

	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exe), name)
		if _, statErr := os.Stat(candidate); statErr == nil {
			return candidate, nil
		}
	}
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("could not find %s (looked next to spotusage and on PATH) — run `make build-backend` first", name)
}

func waitForHealth(apiURL string, timeout time.Duration) bool {
	client := &http.Client{Timeout: 1 * time.Second}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		resp, err := client.Get(apiURL + "/api/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return true
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	return false
}

var daemonStartCmd = &cobra.Command{
	Use:   "start",
	Short: "Start the SpotUsage backend if it isn't already running",
	RunE: func(cmd *cobra.Command, args []string) error {
		if pid, err := readPID(); err == nil && isProcessAlive(pid) {
			fmt.Printf("Backend already running (pid %d)\n", pid)
			return nil
		}

		binPath, err := findBackendBinary()
		if err != nil {
			return err
		}

		dir, err := spotUsageDir()
		if err != nil {
			return err
		}
		logFile, err := os.OpenFile(filepath.Join(dir, "backend.log"),
			os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return fmt.Errorf("open log file: %w", err)
		}
		defer logFile.Close()

		proc := exec.Command(binPath)
		proc.Stdout = logFile
		proc.Stderr = logFile
		// Detach into its own session so it survives this CLI process exiting,
		// same effect as the Makefile's `nohup ... &`.
		proc.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

		if err := proc.Start(); err != nil {
			return fmt.Errorf("start backend: %w", err)
		}
		if err := writePID(proc.Process.Pid); err != nil {
			return fmt.Errorf("write pid file: %w", err)
		}

		if !waitForHealth(APIURL(), 10*time.Second) {
			return fmt.Errorf("backend started (pid %d) but did not become healthy within 10s — check %s/backend.log",
				proc.Process.Pid, dir)
		}

		fmt.Printf("✅ Backend started (pid %d)\n", proc.Process.Pid)
		fmt.Printf("   API:     %s\n", APIURL())
		fmt.Printf("   Logs:    %s/backend.log\n", dir)
		return nil
	},
}

var daemonStopCmd = &cobra.Command{
	Use:   "stop",
	Short: "Stop the running SpotUsage backend",
	RunE: func(cmd *cobra.Command, args []string) error {
		pid, err := readPID()
		if err != nil {
			fmt.Println("Backend not running (no pid file)")
			return nil
		}
		if !isProcessAlive(pid) {
			removePIDFile()
			fmt.Println("Backend not running (stale pid file removed)")
			return nil
		}

		process, err := os.FindProcess(pid)
		if err != nil {
			return err
		}
		if err := process.Signal(syscall.SIGTERM); err != nil {
			return fmt.Errorf("send SIGTERM to pid %d: %w", pid, err)
		}

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if !isProcessAlive(pid) {
				removePIDFile()
				fmt.Printf("✅ Backend stopped (pid %d)\n", pid)
				return nil
			}
			time.Sleep(200 * time.Millisecond)
		}

		return fmt.Errorf("backend (pid %d) did not exit within 5s after SIGTERM", pid)
	},
}

var daemonStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show backend process liveness plus gateway status",
	RunE: func(cmd *cobra.Command, args []string) error {
		pid, err := readPID()
		if err != nil || !isProcessAlive(pid) {
			fmt.Println("Backend:  🔴 NOT RUNNING (no active pid file)")
			return nil
		}
		fmt.Printf("PID:      %d\n", pid)

		var s apiclient.GatewayStatus
		if err := apiclient.New(APIURL()).Get("/api/status", &s); err != nil {
			fmt.Println("Process is alive but the API isn't responding:")
			return err
		}
		printGatewayStatus(s)
		return nil
	},
}

func init() {
	daemonCmd.AddCommand(daemonStartCmd)
	daemonCmd.AddCommand(daemonStopCmd)
	daemonCmd.AddCommand(daemonStatusCmd)
	rootCmd.AddCommand(daemonCmd)
}
