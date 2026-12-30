package cmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
)

func TestWatchBarUnknownWhenNoLimitConfigured(t *testing.T) {
	bar := watchBar(-1)
	if !strings.Contains(bar, "unknown") {
		t.Errorf("expected an 'unknown' bar for percent=-1, got: %q", bar)
	}
	if strings.Contains(bar, "█") {
		t.Errorf("expected an unfilled bar for unknown usage, got: %q", bar)
	}
}

func TestWatchBarClampsAbove100(t *testing.T) {
	// A resume estimate can be stale by the time it's rendered, or the
	// scan can legitimately land above 100% between polls — the bar
	// itself must never overflow its width even though the printed
	// number still shows the true (possibly >100%) percentage.
	bar := watchBar(250)
	if !strings.Contains(bar, "250.0%") {
		t.Errorf("expected the raw percentage to still be shown, got: %q", bar)
	}
	filled := strings.Count(bar, "█")
	if filled != 20 {
		t.Errorf("expected the bar to clamp at full width (20), got %d filled cells: %q", filled, bar)
	}
}

func TestWatchLineCountsAreConsistent(t *testing.T) {
	// redraw()'s cursor-up math assumes every render path emits exactly
	// watchLineCount lines — a mismatch here would desync the terminal
	// redraw (move up too few/many lines and corrupt prior output).
	statusLines := watchStatusLines(apiclient.GatewayStatus{})
	if len(statusLines) != watchLineCount {
		t.Errorf("watchStatusLines returned %d lines, want %d", len(statusLines), watchLineCount)
	}

	errorLines := watchErrorLines(errors.New("boom"))
	if len(errorLines) != watchLineCount {
		t.Errorf("watchErrorLines returned %d lines, want %d", len(errorLines), watchLineCount)
	}
}
