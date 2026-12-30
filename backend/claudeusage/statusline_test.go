package claudeusage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// sampleAt writes a statusline sample file and returns its path. Percentages
// and reset offsets are relative to now so tests don't depend on wall clock.
func sampleAt(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), StatuslineFileName)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write sample: %v", err)
	}
	return path
}

// TestReadStatuslineLivePayload uses the exact shape captured from Claude Code
// 2.1.220 on stdin — int used_percentage and Unix-epoch resets_at — to lock in
// that we decode the statusline schema and not the OAuth one (float
// utilization / RFC3339 resets_at). Decoding an epoch int with the OAuth
// struct silently yields a zero time, which is precisely the bug this guards.
func TestReadStatuslineLivePayload(t *testing.T) {
	now := time.Unix(1785459000, 0).UTC()
	path := sampleAt(t, `{"captured_at":1785459000,
		"five_hour":{"used_percentage":48,"resets_at":1785462000},
		"seven_day":{"used_percentage":66,"resets_at":1785470400}}`)

	u, err := readStatuslineAt(path, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if u.Session.UtilizationPercent != 48 {
		t.Errorf("session = %v, want 48", u.Session.UtilizationPercent)
	}
	if u.Weekly.UtilizationPercent != 66 {
		t.Errorf("weekly = %v, want 66", u.Weekly.UtilizationPercent)
	}
	if got, want := u.Session.ResetsAt, time.Unix(1785462000, 0).UTC(); !got.Equal(want) {
		t.Errorf("session resets_at = %v, want %v", got, want)
	}
	if got, want := u.Weekly.ResetsAt, time.Unix(1785470400, 0).UTC(); !got.Equal(want) {
		t.Errorf("weekly resets_at = %v, want %v", got, want)
	}
}

// TestReadStatuslineRejectsUnusable covers every "fall through to OAuth" path.
// Each case must return an error rather than usable-looking data, because a
// caller that trusted any of them would report usage for a window that no
// longer exists — which skews high and keeps the gateway blocked on quota the
// user has actually gotten back.
func TestReadStatuslineRejectsUnusable(t *testing.T) {
	now := time.Unix(1785459000, 0).UTC()

	cases := []struct {
		name string
		body string
	}{
		{"stale beyond max age", `{"captured_at":1785458000,
			"five_hour":{"used_percentage":48,"resets_at":1785462000},
			"seven_day":{"used_percentage":66,"resets_at":1785470400}}`},
		{"session window already reset", `{"captured_at":1785459000,
			"five_hour":{"used_percentage":48,"resets_at":1785458000},
			"seven_day":{"used_percentage":66,"resets_at":1785470400}}`},
		{"missing captured_at", `{"five_hour":{"used_percentage":48,"resets_at":1785462000},
			"seven_day":{"used_percentage":66,"resets_at":1785470400}}`},
		{"missing reset times", `{"captured_at":1785459000,
			"five_hour":{"used_percentage":48},"seven_day":{"used_percentage":66}}`},
		{"captured in the future", `{"captured_at":1785469000,
			"five_hour":{"used_percentage":48,"resets_at":1785472000},
			"seven_day":{"used_percentage":66,"resets_at":1785480400}}`},
		{"not json", `not json at all`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if u, err := readStatuslineAt(sampleAt(t, tc.body), now); err == nil {
				t.Fatalf("expected error, got usable sample %+v", u)
			}
		})
	}
}

func TestReadStatuslineMissingFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.json")
	if _, err := readStatuslineAt(missing, time.Now()); err == nil {
		t.Fatal("expected error for missing file")
	}
}

// TestReadStatuslineFreshBoundary pins the staleness cutoff so the constant
// can't be loosened accidentally: just inside statuslineMaxAge is usable, just
// outside is not.
func TestReadStatuslineFreshBoundary(t *testing.T) {
	captured := time.Unix(1785459000, 0).UTC()
	body := `{"captured_at":1785459000,
		"five_hour":{"used_percentage":48,"resets_at":1785480000},
		"seven_day":{"used_percentage":66,"resets_at":1785490400}}`

	if _, err := readStatuslineAt(sampleAt(t, body), captured.Add(statuslineMaxAge-time.Second)); err != nil {
		t.Errorf("just inside max age should be usable, got %v", err)
	}
	if _, err := readStatuslineAt(sampleAt(t, body), captured.Add(statuslineMaxAge+time.Second)); err == nil {
		t.Error("just outside max age should be rejected")
	}
}
