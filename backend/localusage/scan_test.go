package localusage

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeFixture builds a fake ~/.claude/projects/<proj>/<id>.jsonl under a
// temp HOME so the scanner's real filesystem-walking code path is exercised
// end-to-end, without touching the developer's actual transcripts.
func writeFixture(t *testing.T, lines []string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)

	dir := filepath.Join(home, ".claude", "projects", "test-project")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "session.jsonl")
	content := ""
	for _, l := range lines {
		content += l + "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

func assistantLine(ts time.Time, inputTokens, outputTokens int64) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"usage":{"input_tokens":%d,"output_tokens":%d}}}`,
		ts.Format(time.RFC3339), inputTokens, outputTokens)
}

func TestScanSumsTokensWithinWindows(t *testing.T) {
	now := time.Date(2026, 7, 7, 12, 0, 0, 0, time.UTC)

	writeFixture(t, []string{
		assistantLine(now.Add(-1*time.Hour), 100, 50),          // in session + weekly
		assistantLine(now.Add(-3*time.Hour), 200, 100),         // in session + weekly
		assistantLine(now.Add(-6*time.Hour), 400, 200),         // out of session, in weekly
		assistantLine(now.Add(-8*24*time.Hour), 999, 999),      // out of both windows
		`{"type":"system","timestamp":"2026-07-07T11:00:00Z"}`, // non-assistant, ignored
		`not even json`, // malformed line, must be skipped without aborting the scan
	})

	session, weekly, err := Scan(now)
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	wantSession := int64(100 + 50 + 200 + 100)
	if session.TotalTokens != wantSession {
		t.Errorf("session.TotalTokens = %d, want %d", session.TotalTokens, wantSession)
	}
	if session.MessageCount != 2 {
		t.Errorf("session.MessageCount = %d, want 2", session.MessageCount)
	}

	wantWeekly := wantSession + 400 + 200
	if weekly.TotalTokens != wantWeekly {
		t.Errorf("weekly.TotalTokens = %d, want %d", weekly.TotalTokens, wantWeekly)
	}
	if weekly.MessageCount != 3 {
		t.Errorf("weekly.MessageCount = %d, want 3", weekly.MessageCount)
	}
}

func TestScanNoTranscriptsReturnsZeroWithoutError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home) // ~/.claude/projects doesn't exist at all

	session, weekly, err := Scan(time.Now())
	if err != nil {
		t.Fatalf("Scan should tolerate a missing projects dir, got: %v", err)
	}
	if session.TotalTokens != 0 || weekly.TotalTokens != 0 {
		t.Errorf("expected zero usage, got session=%+v weekly=%+v", session, weekly)
	}
}
