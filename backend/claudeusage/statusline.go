package claudeusage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// StatuslineFileName is where Claude Code's statusline command drops the
// rate-limit numbers it was handed on stdin. Claude Code >= 2.1.x passes
// `rate_limits.five_hour` / `.seven_day` to every statusline render for
// Pro/Max subscribers, so this file is refreshed for free on each render:
// no network call, no OAuth token, no rate limit to trip over.
//
// This is the same architecture github.com/patwalls/headroom uses (statusline
// writes a JSON file, the menu bar app reads it) and it exists because the
// alternative — polling the undocumented api.anthropic.com/api/oauth/usage
// endpoint (see oauth.go) — is throttled to 300s and backs off to 30 minutes
// after a 429 streak, which meant the tray could sit half an hour behind the
// user's real usage. Reported live as a tray icon showing 12% while Claude
// Code's own statusline showed 23%.
const StatuslineFileName = "spotusage-rate-limits.json"

// statuslineMaxAge bounds how long a written sample stays trustworthy.
//
// The statusline only re-renders while Claude Code is actually being used, so
// a quiet machine leaves this file untouched indefinitely. Stale data here
// skews in one specific direction: the 5h/7d windows keep rolling forward
// while nothing rewrites the file, so old numbers *over*-report usage and
// would keep the gateway blocked after the user's quota had really freed up.
// Past this age we fall through to the OAuth fetch, which is slower but
// always current.
const statuslineMaxAge = 15 * time.Minute

// statuslineWindow mirrors one of the "five_hour"/"seven_day" objects as they
// arrive on statusline stdin. Both the field name and the type differ from the
// OAuth endpoint's shape (Window, oauth.go) — verified against a captured live
// payload on Claude Code 2.1.220:
//
//	stdin: {"used_percentage": 48, "resets_at": 1785462000}   // int, Unix epoch
//	oauth: {"utilization": 48.0, "resets_at": "2026-07-31T01:40:00Z"} // float, RFC3339
//
// Decoding stdin's epoch integer with the OAuth struct would silently yield a
// zero time, so the two shapes deliberately do not share a type.
type statuslineWindow struct {
	UsedPercentage float64 `json:"used_percentage"`
	ResetsAtEpoch  int64   `json:"resets_at"`
}

func (w statuslineWindow) resetsAt() time.Time {
	if w.ResetsAtEpoch <= 0 {
		return time.Time{}
	}
	return time.Unix(w.ResetsAtEpoch, 0).UTC()
}

// statuslineSample is the on-disk format written by the statusline hook. It is
// the raw `rate_limits` object plus the capture timestamp we need to age it
// out — Claude Code doesn't stamp the payload itself.
type statuslineSample struct {
	CapturedAtEpoch int64            `json:"captured_at"`
	Session         statuslineWindow `json:"five_hour"`
	Weekly          statuslineWindow `json:"seven_day"`
}

// StatuslinePath returns the absolute path of the statusline sample file.
func StatuslinePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("locate home directory: %w", err)
	}
	return filepath.Join(home, ".claude", StatuslineFileName), nil
}

// ReadStatusline returns the most recent rate-limit sample the statusline
// wrote, converted into the same Usage shape the OAuth path produces so
// callers can treat the two interchangeably.
//
// Returns an error for every "no usable sample" case — missing file, unparsable
// content, a sample older than statuslineMaxAge, or a window whose reset time
// has already passed (which means the window rolled over and the percentages
// describe a window that no longer exists). Callers MUST treat any error as
// "fall through to the next source", never as fatal.
func ReadStatusline() (*Usage, error) {
	path, err := StatuslinePath()
	if err != nil {
		return nil, err
	}
	return readStatuslineAt(path, time.Now())
}

// readStatuslineAt is ReadStatusline with the path and clock injected so tests
// don't depend on the real home directory or wall-clock time.
func readStatuslineAt(path string, now time.Time) (*Usage, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read statusline sample: %w", err)
	}

	var s statuslineSample
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("parse statusline sample: %w", err)
	}

	if s.CapturedAtEpoch <= 0 {
		return nil, fmt.Errorf("statusline sample has no captured_at timestamp")
	}
	capturedAt := time.Unix(s.CapturedAtEpoch, 0).UTC()

	// A sample from the future means a clock skew or a hand-edited file;
	// trusting it would pin stale numbers in place for as long as the skew
	// lasts, so reject rather than clamp.
	if capturedAt.After(now.Add(time.Minute)) {
		return nil, fmt.Errorf("statusline sample is dated in the future (%s)", capturedAt.Format(time.RFC3339))
	}
	if age := now.Sub(capturedAt); age > statuslineMaxAge {
		return nil, fmt.Errorf("statusline sample is stale (%s old)", age.Round(time.Second))
	}

	sessionResets, weeklyResets := s.Session.resetsAt(), s.Weekly.resetsAt()
	if sessionResets.IsZero() || weeklyResets.IsZero() {
		return nil, fmt.Errorf("statusline sample is missing reset times")
	}
	// Once a window's reset time has passed, its percentage describes a window
	// that no longer exists. The statusline will overwrite the file with fresh
	// numbers on its next render, but until then this sample must not be used
	// to keep the gateway blocked on quota that has already come back.
	if !sessionResets.After(now) {
		return nil, fmt.Errorf("statusline sample's session window already reset at %s", sessionResets.Format(time.RFC3339))
	}

	return &Usage{
		Session: Window{UtilizationPercent: s.Session.UsedPercentage, ResetsAt: sessionResets},
		Weekly:  Window{UtilizationPercent: s.Weekly.UsedPercentage, ResetsAt: weeklyResets},
	}, nil
}
