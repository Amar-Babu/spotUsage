package localusage

import "time"

// EstimateResumeTime answers "if I stop sending messages right now, when
// does this window's usage drop back under the threshold?" It walks the
// window's entries oldest-first, removing each one's tokens as it "expires"
// (windowDuration after it happened — the moment it would age out of a
// rolling window), until the running total falls under thresholdTokens.
// That expiry timestamp is the estimate.
//
// This is necessarily optimistic: it assumes zero further usage between now
// and the resume time. Any new message pushes the real resume time later.
// Callers should present it as an estimate, not a guarantee.
//
// ok is false when there's nothing to estimate: no limit configured, usage
// already under threshold, or (defensively) the entries don't add up to
// TotalTokens for some reason — better to report "unknown" than a wrong number.
func EstimateResumeTime(window WindowUsage, windowDuration time.Duration, limitTokens int64, thresholdPercent float64) (resumeAt time.Time, ok bool) {
	if limitTokens <= 0 {
		return time.Time{}, false
	}

	thresholdTokens := int64(float64(limitTokens) * thresholdPercent / 100)
	if window.TotalTokens < thresholdTokens {
		return time.Time{}, false // not currently over threshold
	}

	remaining := window.TotalTokens
	for _, e := range window.Entries {
		remaining -= e.Tokens
		if remaining < thresholdTokens {
			return e.Timestamp.Add(windowDuration), true
		}
	}

	// Entries didn't sum enough to clear the threshold — shouldn't happen
	// since Entries is what TotalTokens is derived from, but if it does,
	// admit we don't know rather than returning a stale zero-value time.
	return time.Time{}, false
}

// NextExpiry returns when the single oldest message currently in the
// window will age out of it — the next point at which this window's usage
// can only go down, not a "back under threshold" estimate (that's
// EstimateResumeTime, which may need several messages to expire, not just
// the next one). Useful as an always-available "next reset" indicator
// (e.g. for a statusline) regardless of whether any threshold is
// configured or breached. ok is false when the window has no entries.
func NextExpiry(window WindowUsage, windowDuration time.Duration) (t time.Time, ok bool) {
	if len(window.Entries) == 0 {
		return time.Time{}, false
	}
	return window.Entries[0].Timestamp.Add(windowDuration), true // Entries is sorted ascending by Scan()
}
