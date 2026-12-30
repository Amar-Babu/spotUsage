// Package pace turns a series of usage observations into burn rate, a
// depletion forecast, and — the part no comparable tool provides — guidance on
// whether the user is *under*-using their quota.
//
// The framing that motivates this package: a Claude subscription grants a
// fixed allowance per rolling window, and unused allowance is not carried
// forward. Every surveyed monitor (Claude-Code-Usage-Monitor, Headroom,
// ccusage) answers "am I about to run out?" — a one-sided question. The
// symmetric question, "am I leaving quota unspent that expires at the reset?",
// is what actually lets someone use an allocation optimally, and it is the
// question this package exists to answer.
package pace

import (
	"fmt"
	"math"
	"time"
)

// Sample is one observation of a usage axis.
//
// ResetsAt is carried on every sample, not just the latest, because it is how
// window rollover is detected. When a rolling window resets, the percentage
// drops discontinuously; a burn rate computed across that boundary would be
// large and negative, and the forecast built on it meaningless. Samples whose
// ResetsAt differs from the current window's belong to a window that no longer
// exists and are excluded rather than smoothed over.
type Sample struct {
	At       time.Time
	Percent  float64
	ResetsAt time.Time
}

// Verdict classifies how consumption compares to what the remaining window can
// sustain.
type Verdict string

const (
	// VerdictUnknown means there aren't enough same-window samples spanning
	// enough time to state a rate. Deliberately distinct from VerdictIdle:
	// "no data" and "measured zero" are different claims.
	VerdictUnknown Verdict = "unknown"
	// VerdictIdle means measurably no consumption.
	VerdictIdle Verdict = "idle"
	// VerdictUnderused means consumption is far enough below the sustainable
	// rate that quota is on track to expire unspent.
	VerdictUnderused Verdict = "underused"
	// VerdictOnTrack means consumption roughly matches what the window can
	// sustain through to reset.
	VerdictOnTrack Verdict = "on_track"
	// VerdictFast means the threshold will be hit before the window resets.
	VerdictFast Verdict = "fast"
	// VerdictExhausted means the threshold is already reached.
	VerdictExhausted Verdict = "exhausted"
)

// minSpan is the shortest sample span that yields a rate. Below this, ordinary
// jitter in the reported integer percentage dominates the signal: a single
// 1-point tick across 20 seconds extrapolates to 180 points/hour, which would
// produce confident-looking nonsense.
const minSpan = 2 * time.Minute

// underusedFactor is how far below the sustainable rate consumption must fall
// before it is called out as under-use. At 0.5, a user is flagged only when
// tracking to finish the window having spent under half their allowance —
// enough headroom to be worth acting on, and high enough to avoid nagging
// someone who is simply pacing themselves.
const underusedFactor = 0.5

// Pace is the computed view of one usage axis.
type Pace struct {
	// BurnRatePerHour is percentage points consumed per hour. Negative is
	// normal and meaningful on a rolling window: older usage aging out of the
	// window can outpace new usage entering it.
	BurnRatePerHour float64 `json:"burn_rate_per_hour"`
	// BurnRateKnown is false when there was insufficient history; consumers
	// must not render BurnRatePerHour as 0 in that case.
	BurnRateKnown bool `json:"burn_rate_known"`
	// ExhaustsAt is when the threshold is projected to be hit at the current
	// rate. Nil when not applicable — already exhausted, not consuming, or
	// projected to reset before reaching the threshold.
	ExhaustsAt *time.Time `json:"exhausts_at,omitempty"`
	// Headroom is percentage points remaining below the threshold (never
	// negative; 0 once at or over).
	Headroom float64 `json:"headroom"`
	// SustainableRatePerHour is the rate that would spend exactly the
	// remaining headroom by the moment the window resets — the "use it all,
	// but don't run out early" pace.
	SustainableRatePerHour float64 `json:"sustainable_rate_per_hour"`
	Verdict                Verdict `json:"verdict"`
	// Advice is a one-sentence human summary suitable for direct display.
	Advice string `json:"advice"`
}

// Compute derives pace for one axis from its samples.
//
// threshold is the configured cutoff (the point the gateway blocks at), not
// necessarily 100 — headroom and forecasts are all relative to the limit the
// user actually set, since that is what will stop their work.
func Compute(samples []Sample, now time.Time, threshold float64) Pace {
	p := Pace{Verdict: VerdictUnknown, Advice: "Not enough history yet to judge pace."}
	if len(samples) == 0 {
		return p
	}

	latest := samples[len(samples)-1]
	p.Headroom = math.Max(0, threshold-latest.Percent)

	hoursLeft := latest.ResetsAt.Sub(now).Hours()
	if hoursLeft > 0 {
		p.SustainableRatePerHour = p.Headroom / hoursLeft
	}

	// Rate is computed before the exhausted branch because it stays
	// meaningful past the threshold: on a rolling window a user sitting at
	// 83% wants to know whether they are still climbing or already coasting
	// back down toward the reset.
	rate, ok := burnRate(samples, latest.ResetsAt)
	if ok {
		p.BurnRatePerHour, p.BurnRateKnown = rate, true
	}

	if latest.Percent >= threshold {
		p.Verdict = VerdictExhausted
		p.Advice = fmt.Sprintf("At %.0f%% of your %.0f%% limit — resets %s.",
			latest.Percent, threshold, humanizeUntil(latest.ResetsAt, now))
		return p
	}

	if !ok {
		// Level is still worth reporting even without a rate.
		p.Advice = fmt.Sprintf("%.0f%% used, %.0f points of headroom — still measuring pace.",
			latest.Percent, p.Headroom)
		return p
	}

	switch {
	case rate <= 0.01:
		p.Verdict = VerdictIdle
		p.Advice = fmt.Sprintf("Not consuming. %.0f points of headroom expire %s.",
			p.Headroom, humanizeUntil(latest.ResetsAt, now))

	case hoursLeft <= 0:
		// Window is at/past its reset with a fresh sample; treat as on track
		// rather than forecasting against a non-positive horizon.
		p.Verdict = VerdictOnTrack
		p.Advice = fmt.Sprintf("Using %.1f points/hour; window is resetting now.", rate)

	case rate > p.SustainableRatePerHour:
		p.Verdict = VerdictFast
		exhaust := now.Add(time.Duration(p.Headroom / rate * float64(time.Hour)))
		p.ExhaustsAt = &exhaust
		p.Advice = fmt.Sprintf("Using %.1f points/hour — you hit %.0f%% around %s, before the %s reset.",
			rate, threshold, exhaust.Local().Format("3:04pm"), humanizeUntil(latest.ResetsAt, now))

	case rate < p.SustainableRatePerHour*underusedFactor:
		p.Verdict = VerdictUnderused
		p.Advice = fmt.Sprintf("Only %.1f points/hour against %.1f sustainable — about %.0f points will expire unused %s. Room to start heavier work.",
			rate, p.SustainableRatePerHour, projectedUnspent(p, hoursLeft, rate), humanizeUntil(latest.ResetsAt, now))

	default:
		p.Verdict = VerdictOnTrack
		p.Advice = fmt.Sprintf("Using %.1f points/hour against %.1f sustainable — on track through the %s reset.",
			rate, p.SustainableRatePerHour, humanizeUntil(latest.ResetsAt, now))
	}

	return p
}

// projectedUnspent estimates headroom that will still be unused at reset if the
// current rate holds.
func projectedUnspent(p Pace, hoursLeft, rate float64) float64 {
	return math.Max(0, p.Headroom-rate*hoursLeft)
}

// burnRate returns percentage points per hour across samples belonging to the
// current window, and whether enough history existed to compute it.
func burnRate(samples []Sample, currentWindow time.Time) (float64, bool) {
	// Only samples from the live window are comparable — see Sample.ResetsAt.
	var window []Sample
	for _, s := range samples {
		if s.ResetsAt.Equal(currentWindow) {
			window = append(window, s)
		}
	}
	if len(window) < 2 {
		return 0, false
	}

	first, last := window[0], window[len(window)-1]
	span := last.At.Sub(first.At)
	if span < minSpan {
		return 0, false
	}
	return (last.Percent - first.Percent) / span.Hours(), true
}

// humanizeUntil renders the gap to t as "in 1h12m" / "in 8m", or "now" once
// it has passed — phrased to read naturally mid-sentence.
func humanizeUntil(t, now time.Time) string {
	d := t.Sub(now)
	if d <= 0 {
		return "now"
	}
	if d < time.Hour {
		return fmt.Sprintf("in %dm", int(d.Minutes()))
	}
	return fmt.Sprintf("in %dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}
