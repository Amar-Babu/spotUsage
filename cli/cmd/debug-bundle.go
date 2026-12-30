package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var debugBundleCmd = &cobra.Command{
	Use:   "debug-bundle",
	Short: "Collect support-ready diagnostic bundle (logs, config, status, version info)",
	Long: `Collects a support-ready bundle containing logs, configuration, status, and
system information useful for diagnosing issues or reporting bugs. The bundle is
written to a single file in ~/.spotUsage/debug-bundle-<timestamp>.txt.

⚠️  IMPORTANT: Review the bundle contents before sharing it with anyone, as
automated redaction may miss sensitive information like tokens or credentials.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		bundle := &Bundle{
			timestamp: time.Now(),
		}

		// Collect all information
		bundle.collectSystemInfo()
		bundle.collectDoctorChecks()
		bundle.collectBackendLog()
		bundle.collectConfigFile()
		bundle.collectStatusJSON()
		bundle.collectConfigJSON()
		bundle.collectPIDFile()

		// Redact secrets
		bundle.redactSecrets()

		// Write to file
		path, err := bundle.writeBundleFile()
		if err != nil {
			return fmt.Errorf("failed to write debug bundle: %w", err)
		}

		fmt.Printf("Debug bundle written to: %s\n", path)
		fmt.Println()
		fmt.Println("⚠️  IMPORTANT: Please review the bundle contents before sharing it.")
		fmt.Println("Automated redaction may have missed sensitive information like tokens.")
		fmt.Println()
		fmt.Printf("To share: attach %s to your GitHub issue or support request.\n", filepath.Base(path))

		return nil
	},
}

// Bundle holds all diagnostic information to be collected.
type Bundle struct {
	timestamp         time.Time
	sections          []string // Ordered sections of output
	content           map[string]string
	sensitivePatterns []*regexp.Regexp
}

func (b *Bundle) addSection(title, content string) {
	b.sections = append(b.sections, title)
	if b.content == nil {
		b.content = make(map[string]string)
	}
	b.content[title] = content
}

func (b *Bundle) collectSystemInfo() {
	info := fmt.Sprintf(`Go version:     %s
OS:             %s
Architecture:   %s
Timestamp:      %s
Hostname:       %s
API URL:        %s`,
		runtime.Version(),
		runtime.GOOS,
		runtime.GOARCH,
		b.timestamp.Format("2006-01-02 15:04:05 MST"),
		getHostname(),
		APIURL(),
	)
	b.addSection("SYSTEM INFO", info)
}

// collectDoctorChecks runs the same diagnostics `spotusage doctor` prints
// (queue item #12: the two commands used to duplicate and diverge on what
// "healthy" meant — a bundle carried raw status/config JSON but none of
// doctor's actual pass/fail verdicts, so sharing a bundle never told anyone
// what doctor would have flagged). Sharing collectDiagnostics() means a
// bug report always carries the same verdicts a live `doctor` run would.
func (b *Bundle) collectDoctorChecks() {
	var lines []string
	for _, check := range collectDiagnostics() {
		icon := "OK"
		if !check.ok {
			icon = "FAIL"
		}
		lines = append(lines, fmt.Sprintf("[%s] %s", icon, check.name))
		if check.details != "" {
			lines = append(lines, "       "+check.details)
		}
	}
	b.addSection("DOCTOR CHECKS", strings.Join(lines, "\n"))
}

func (b *Bundle) collectBackendLog() {
	dir, err := spotUsageDir()
	if err != nil {
		b.addSection("BACKEND LOG", fmt.Sprintf("Error: %v", err))
		return
	}

	logPath := filepath.Join(dir, "backend.log")
	data, err := os.ReadFile(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			b.addSection("BACKEND LOG", "(file not found — backend may not have been started yet)")
		} else {
			b.addSection("BACKEND LOG", fmt.Sprintf("Error reading log: %v", err))
		}
		return
	}

	// Tail the last 100 lines
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	const maxLines = 100
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
		b.addSection("BACKEND LOG", fmt.Sprintf("(last %d lines of %d total)\n\n%s",
			maxLines, len(lines), strings.Join(lines, "\n")))
	} else {
		b.addSection("BACKEND LOG", string(data))
	}
}

func (b *Bundle) collectConfigFile() {
	dir, err := spotUsageDir()
	if err != nil {
		b.addSection("CLI CONFIG", fmt.Sprintf("Error: %v", err))
		return
	}

	configPath := filepath.Join(dir, "cli.yaml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			b.addSection("CLI CONFIG", "(file not found — using defaults)")
		} else {
			b.addSection("CLI CONFIG", fmt.Sprintf("Error reading config: %v", err))
		}
		return
	}

	b.addSection("CLI CONFIG", string(data))
}

func (b *Bundle) collectStatusJSON() {
	var s apiclient.GatewayStatus
	if err := apiclient.New(APIURL()).Get("/api/status", &s); err != nil {
		b.addSection("STATUS JSON", fmt.Sprintf("Error: %v", err))
		return
	}

	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		b.addSection("STATUS JSON", fmt.Sprintf("Error: %v", err))
		return
	}

	b.addSection("STATUS JSON", string(data))
}

func (b *Bundle) collectConfigJSON() {
	var c apiclient.Config
	if err := apiclient.New(APIURL()).Get("/api/config", &c); err != nil {
		b.addSection("CONFIG JSON", fmt.Sprintf("Error: %v", err))
		return
	}

	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		b.addSection("CONFIG JSON", fmt.Sprintf("Error: %v", err))
		return
	}

	b.addSection("CONFIG JSON", string(data))
}

func (b *Bundle) collectPIDFile() {
	dir, err := spotUsageDir()
	if err != nil {
		b.addSection("PID FILE", fmt.Sprintf("Error: %v", err))
		return
	}

	pidPath := filepath.Join(dir, "backend.pid")
	data, err := os.ReadFile(pidPath)
	if err != nil {
		if os.IsNotExist(err) {
			b.addSection("PID FILE", "(file not found — backend not running)")
		} else {
			b.addSection("PID FILE", fmt.Sprintf("Error reading PID: %v", err))
		}
		return
	}

	pid := strings.TrimSpace(string(data))
	// Verify the process is alive
	if pidInt, err := strconv.Atoi(pid); err == nil {
		if isProcessAlive(pidInt) {
			b.addSection("PID FILE", fmt.Sprintf("PID: %s (process ALIVE)", pid))
		} else {
			b.addSection("PID FILE", fmt.Sprintf("PID: %s (process DEAD — stale PID file?)", pid))
		}
	} else {
		b.addSection("PID FILE", fmt.Sprintf("PID: %s (invalid format)", pid))
	}
}

// tokenCharClass matches every character that can legitimately appear inside
// a bearer/API token or JWT segment: alphanumerics, and the full set of
// standard + URL-safe base64 punctuation (+, /, =, -, _) plus "." (JWT
// segment separator). Earlier versions of these patterns used
// [A-Za-z0-9_-] or [A-Za-z0-9_.-], which stop at the first "+", "/", or
// unlisted "." — confirmed live to leave the tail of a real token in
// cleartext immediately after "[REDACTED]" (e.g.
// "Bearer sk-ant-oat01-abc+def/ghi==" redacted to "[REDACTED]+def/ghi=="
// — the marker looks safe but half the token is still readable). Matching
// greedily on this wider class, then stripping any trailing punctuation
// the real token wouldn't end with, avoids that false sense of safety.
const tokenChars = `[A-Za-z0-9_.+/=-]`
const tokenCharClass = tokenChars + `+`

// redactSecrets removes or masks sensitive information like tokens,
// credentials, and private URLs. Two layers, deliberately redundant:
//  1. Targeted patterns for known token shapes (sk-ant-*, Bearer, JWT, etc).
//  2. A whole-line fallback for anything mentioning Authorization/Bearer/
//     credentials that the targeted patterns didn't fully catch — losing an
//     entire diagnostic log line is a much smaller cost than a leaked
//     credential fragment sitting next to a "[REDACTED]" marker that reads
//     as reassuring.
//
// This is paranoid and may over-redact; that's the intended trade-off.
func (b *Bundle) redactSecrets() {
	patterns := []*regexp.Regexp{
		// Anthropic/Claude Code OAuth tokens — confirmed real prefix is
		// "sk-ant-" (see backend/claudeusage/oauth_test.go's sample token).
		// Also keep the bare "sk-" prefix for other Anthropic/OpenAI-style keys.
		regexp.MustCompile(`sk-(?:ant-)?` + tokenCharClass),
		// Generic bearer tokens.
		regexp.MustCompile(`Bearer\s+` + tokenCharClass),
		// API keys/tokens/passwords/secrets in "key=value" or URL query form.
		regexp.MustCompile(`(?i)(?:api[_-]?key|access[_-]?token|token|password|secret)\s*[=:]\s*[^\s&\n"']+`),
		// Keychain/credential paths (macOS).
		regexp.MustCompile(`keychain://[^\s\n]+`),
		// Email addresses (privacy).
		regexp.MustCompile(`[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}`),
		// JWTs: three dot-separated base64url segments.
		regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`),
	}

	for title := range b.content {
		content := b.content[title]
		for _, pattern := range patterns {
			content = pattern.ReplaceAllString(content, "[REDACTED]")
		}
		content = redactLinesMentioningAuth(content)
		b.content[title] = content
	}
}

// redactLinesMentioningAuth is the whole-line fallback described in
// redactSecrets' doc comment: any line that mentions an auth-shaped keyword
// but still contains a long (16+ char) token-shaped run after the targeted
// patterns above have already run is replaced wholesale, rather than risking
// a partially-matched token fragment surviving into the bundle.
func redactLinesMentioningAuth(content string) string {
	authKeyword := regexp.MustCompile(`(?i)authorization|bearer|access[_-]?token|credentials\.json`)
	leftoverToken := regexp.MustCompile(tokenChars + `{16,}`)

	lines := strings.Split(content, "\n")
	for i, line := range lines {
		if authKeyword.MatchString(line) && leftoverToken.MatchString(line) {
			lines[i] = "[REDACTED LINE — mentioned auth/credentials]"
		}
	}
	return strings.Join(lines, "\n")
}

func (b *Bundle) writeBundleFile() (string, error) {
	dir, err := spotUsageDir()
	if err != nil {
		return "", err
	}

	filename := fmt.Sprintf("debug-bundle-%d.txt", b.timestamp.Unix())
	path := filepath.Join(dir, filename)

	file, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	// Write header
	fmt.Fprintf(file, "SpotUsage Debug Bundle\n")
	fmt.Fprintf(file, "Generated: %s\n", b.timestamp.Format("2006-01-02 15:04:05 MST"))
	fmt.Fprintf(file, "\n")
	fmt.Fprintf(file, "⚠️  REDACTED: Sensitive information (tokens, emails, API keys) has been\n")
	fmt.Fprintf(file, "masked with [REDACTED]. Review before sharing.\n")
	fmt.Fprintf(file, "\n")
	fmt.Fprint(file, strings.Repeat("=", 70)+"\n\n")

	// Write all sections in order
	for _, title := range b.sections {
		fmt.Fprintf(file, "[ %s ]\n\n", title)
		fmt.Fprintf(file, "%s\n", b.content[title])
		fmt.Fprint(file, "\n"+strings.Repeat("-", 70)+"\n\n")
	}

	return path, nil
}

func getHostname() string {
	hostname, err := os.Hostname()
	if err != nil {
		return "unknown"
	}
	return hostname
}

func init() {
	rootCmd.AddCommand(debugBundleCmd)
}
