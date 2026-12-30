package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
)

func TestBlockedMessageIncludesOnlyBreachedAxis(t *testing.T) {
	resumeAt := time.Now().Add(90 * time.Minute)
	s := apiclient.GatewayStatus{
		SessionUsagePercent:        85,
		SessionThresholdPercentage: 80,
		SessionResumeAt:            &resumeAt,
		WeeklyUsagePercent:         30, // under its threshold — should not appear
		WeeklyThresholdPercentage:  80,
	}

	msg := blockedMessage(s)

	if !strings.Contains(msg, "Session (5h)") {
		t.Error("expected message to mention the breached session axis")
	}
	if strings.Contains(msg, "Weekly (7d)") {
		t.Error("message should not mention the weekly axis when it's under threshold")
	}
	if !strings.Contains(msg, "resume") {
		t.Error("expected a resume-time estimate to be included when available")
	}
}

func TestBlockedMessageBothAxesBreached(t *testing.T) {
	s := apiclient.GatewayStatus{
		SessionUsagePercent:        90,
		SessionThresholdPercentage: 80,
		WeeklyUsagePercent:         95,
		WeeklyThresholdPercentage:  80,
	}

	msg := blockedMessage(s)

	if !strings.Contains(msg, "Session (5h)") || !strings.Contains(msg, "Weekly (7d)") {
		t.Errorf("expected both axes mentioned, got: %s", msg)
	}
}

// TestBlockResumeInfoPicksLaterOfBreachedAxes guards the logic behind
// automatic session registration (cli/cmd/hook.go's RunE, POST
// /api/sessions/blocked): when both axes are breached, the session must
// not be scheduled to resume until BOTH clear — i.e. the later of the two
// resume times, not the earlier one (resuming too early would immediately
// re-block on the still-breached axis).
func TestBlockResumeInfoPicksLaterOfBreachedAxes(t *testing.T) {
	earlier := time.Now().Add(30 * time.Minute)
	later := time.Now().Add(2 * time.Hour)

	s := apiclient.GatewayStatus{
		SessionUsagePercent:        90,
		SessionThresholdPercentage: 80,
		SessionResumeAt:            &earlier,
		WeeklyUsagePercent:         95,
		WeeklyThresholdPercentage:  80,
		WeeklyResumeAt:             &later,
	}

	resumeAt, axis := blockResumeInfo(s)

	if axis != "both" {
		t.Errorf("expected axis %q, got %q", "both", axis)
	}
	if resumeAt == nil || !resumeAt.Equal(later) {
		t.Errorf("expected the later resume time (%v) to win, got %v", later, resumeAt)
	}
}

// TestBlockResumeInfoSingleAxis guards the simpler, more common case: only
// one axis breached, its own resume time and axis label are used directly.
func TestBlockResumeInfoSingleAxis(t *testing.T) {
	resumeAt := time.Now().Add(90 * time.Minute)
	s := apiclient.GatewayStatus{
		SessionUsagePercent:        85,
		SessionThresholdPercentage: 80,
		SessionResumeAt:            &resumeAt,
		WeeklyUsagePercent:         30,
		WeeklyThresholdPercentage:  80,
	}

	got, axis := blockResumeInfo(s)

	if axis != "session" {
		t.Errorf("expected axis %q, got %q", "session", axis)
	}
	if got == nil || !got.Equal(resumeAt) {
		t.Errorf("expected resume time %v, got %v", resumeAt, got)
	}
}

// TestReadHookPayloadParsesSessionID guards the actual stdin-decode path
// this feature depends on: Claude Code pipes JSON containing session_id
// to the UserPromptSubmit hook, and readHookPayload must extract it.
func TestReadHookPayloadParsesSessionID(t *testing.T) {
	payload := readHookPayloadFrom(strings.NewReader(`{"session_id":"abc-123","cwd":"/Users/x/repo","hook_event_name":"UserPromptSubmit"}`))

	if payload.SessionID != "abc-123" {
		t.Errorf("SessionID = %q, want %q", payload.SessionID, "abc-123")
	}
	if payload.Cwd != "/Users/x/repo" {
		t.Errorf("Cwd = %q, want %q", payload.Cwd, "/Users/x/repo")
	}
}

// TestReadHookPayloadToleratesMalformedInput guards the fail-open
// requirement: automatic session registration is a nice-to-have, never a
// reason the hook itself should error or behave differently — malformed or
// empty stdin must yield a zero-value payload, not an error.
func TestReadHookPayloadToleratesMalformedInput(t *testing.T) {
	cases := []string{"", "not json", "{", `{"session_id": 123}`}
	for _, c := range cases {
		payload := readHookPayloadFrom(strings.NewReader(c))
		if payload.SessionID != "" {
			t.Errorf("input %q: expected empty SessionID on malformed input, got %q", c, payload.SessionID)
		}
	}
}
