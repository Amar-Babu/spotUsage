package localusage

import (
	"testing"
	"time"
)

func TestEstimateResumeTimeWalksOldestFirst(t *testing.T) {
	now := time.Date(2026, 7, 7, 12, 0, 0, 0, time.UTC)
	window := WindowUsage{
		TotalTokens: 1000,
		Entries: []Entry{
			{Timestamp: now.Add(-4 * time.Hour), Tokens: 400}, // oldest, expires first
			{Timestamp: now.Add(-2 * time.Hour), Tokens: 300},
			{Timestamp: now.Add(-1 * time.Hour), Tokens: 300},
		},
	}

	// limit=1000, threshold=80% -> thresholdTokens=800.
	// Removing the oldest (400) drops remaining to 600, which is < 800.
	// So resume time = oldest entry's timestamp + windowDuration.
	resumeAt, ok := EstimateResumeTime(window, 5*time.Hour, 1000, 80)
	if !ok {
		t.Fatal("expected ok=true, got false")
	}
	want := now.Add(-4 * time.Hour).Add(5 * time.Hour) // = now + 1h
	if !resumeAt.Equal(want) {
		t.Errorf("resumeAt = %v, want %v", resumeAt, want)
	}
}

func TestEstimateResumeTimeAlreadyUnderThreshold(t *testing.T) {
	window := WindowUsage{TotalTokens: 100, Entries: []Entry{{Tokens: 100}}}

	_, ok := EstimateResumeTime(window, 5*time.Hour, 1000, 80) // 100 < 800
	if ok {
		t.Error("expected ok=false when already under threshold")
	}
}

func TestEstimateResumeTimeNoLimitConfigured(t *testing.T) {
	window := WindowUsage{TotalTokens: 999999}

	_, ok := EstimateResumeTime(window, 5*time.Hour, 0, 80)
	if ok {
		t.Error("expected ok=false when limitTokens is unconfigured (0)")
	}
}

func TestNextExpiryReturnsOldestEntryPlusWindow(t *testing.T) {
	now := time.Date(2026, 7, 7, 12, 0, 0, 0, time.UTC)
	window := WindowUsage{
		Entries: []Entry{
			{Timestamp: now.Add(-4 * time.Hour), Tokens: 100}, // oldest
			{Timestamp: now.Add(-1 * time.Hour), Tokens: 200},
		},
	}

	got, ok := NextExpiry(window, 5*time.Hour)
	if !ok {
		t.Fatal("expected ok=true")
	}
	want := now.Add(-4 * time.Hour).Add(5 * time.Hour)
	if !got.Equal(want) {
		t.Errorf("NextExpiry = %v, want %v", got, want)
	}
}

func TestNextExpiryNoEntries(t *testing.T) {
	_, ok := NextExpiry(WindowUsage{}, 5*time.Hour)
	if ok {
		t.Error("expected ok=false for a window with no entries")
	}
}

func TestEstimateResumeTimeNeedsMultipleEntriesToClear(t *testing.T) {
	now := time.Date(2026, 7, 7, 12, 0, 0, 0, time.UTC)
	window := WindowUsage{
		TotalTokens: 1000,
		Entries: []Entry{
			{Timestamp: now.Add(-4 * time.Hour), Tokens: 100},
			{Timestamp: now.Add(-3 * time.Hour), Tokens: 100},
			{Timestamp: now.Add(-2 * time.Hour), Tokens: 500}, // clearing this one is what finally does it
			{Timestamp: now.Add(-1 * time.Hour), Tokens: 300},
		},
	}

	// threshold=80% of 1000 = 800. After dropping first two (100+100=200),
	// remaining=800, not yet <800. After dropping the third (500),
	// remaining=300 < 800 -> resume at that entry's expiry.
	resumeAt, ok := EstimateResumeTime(window, 5*time.Hour, 1000, 80)
	if !ok {
		t.Fatal("expected ok=true")
	}
	want := now.Add(-2 * time.Hour).Add(5 * time.Hour)
	if !resumeAt.Equal(want) {
		t.Errorf("resumeAt = %v, want %v", resumeAt, want)
	}
}
