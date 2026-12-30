package pace

import (
	"testing"
	"time"
)

var (
	base  = time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
	reset = base.Add(4 * time.Hour) // 4h left in the window
)

// series builds evenly spaced samples in one window, ending at `base`, going
// from startPct to endPct across span.
func series(startPct, endPct float64, span time.Duration, n int, resetsAt time.Time) []Sample {
	out := make([]Sample, n)
	for i := 0; i < n; i++ {
		f := float64(i) / float64(n-1)
		out[i] = Sample{
			At:       base.Add(-span + time.Duration(f*float64(span))),
			Percent:  startPct + f*(endPct-startPct),
			ResetsAt: resetsAt,
		}
	}
	return out
}

func TestComputeUnderused(t *testing.T) {
	// 4h left, threshold 90, at 10% => 80 points headroom => 20 pts/hr
	// sustainable. Burning 2 pts/hr is far under half of that.
	p := Compute(series(8, 10, time.Hour, 10, reset), base, 90)

	if p.Verdict != VerdictUnderused {
		t.Fatalf("verdict = %q, want %q (advice: %s)", p.Verdict, VerdictUnderused, p.Advice)
	}
	if !p.BurnRateKnown {
		t.Error("burn rate should be known")
	}
	if got := p.BurnRatePerHour; got < 1.9 || got > 2.1 {
		t.Errorf("burn rate = %v, want ~2", got)
	}
	if got := p.SustainableRatePerHour; got < 19.9 || got > 20.1 {
		t.Errorf("sustainable = %v, want ~20", got)
	}
	if p.ExhaustsAt != nil {
		t.Error("underused axis should not forecast exhaustion")
	}
}

func TestComputeFastForecastsExhaustion(t *testing.T) {
	// 4h left, threshold 90, at 50% => 40 points headroom => 10 pts/hr
	// sustainable. Burning 40 pts/hr exhausts in ~1h.
	p := Compute(series(10, 50, time.Hour, 10, reset), base, 90)

	if p.Verdict != VerdictFast {
		t.Fatalf("verdict = %q, want %q (advice: %s)", p.Verdict, VerdictFast, p.Advice)
	}
	if p.ExhaustsAt == nil {
		t.Fatal("fast axis must forecast an exhaustion time")
	}
	wantAt := base.Add(time.Hour)
	if diff := p.ExhaustsAt.Sub(wantAt); diff > time.Minute || diff < -time.Minute {
		t.Errorf("exhausts at %v, want ~%v", p.ExhaustsAt, wantAt)
	}
}

func TestComputeExhausted(t *testing.T) {
	p := Compute(series(88, 95, time.Hour, 10, reset), base, 90)
	if p.Verdict != VerdictExhausted {
		t.Fatalf("verdict = %q, want %q", p.Verdict, VerdictExhausted)
	}
	if p.Headroom != 0 {
		t.Errorf("headroom = %v, want 0 when over threshold", p.Headroom)
	}
}

func TestComputeIdle(t *testing.T) {
	p := Compute(series(30, 30, time.Hour, 10, reset), base, 90)
	if p.Verdict != VerdictIdle {
		t.Fatalf("verdict = %q, want %q", p.Verdict, VerdictIdle)
	}
}

// TestBurnRateIgnoresPriorWindow is the core rollover guard: samples from a
// window that already reset must not be mixed into the current window's rate.
// Without the ResetsAt filter the 70->5 drop reads as a huge negative burn.
func TestBurnRateIgnoresPriorWindow(t *testing.T) {
	oldWindow := reset.Add(-5 * time.Hour)
	samples := append(
		series(60, 70, 2*time.Hour, 5, oldWindow),
		series(5, 15, time.Hour, 5, reset)...,
	)

	p := Compute(samples, base, 90)
	if !p.BurnRateKnown {
		t.Fatal("burn rate should be known from the current window alone")
	}
	if p.BurnRatePerHour < 0 {
		t.Errorf("burn rate = %v; prior-window samples leaked in", p.BurnRatePerHour)
	}
	if got := p.BurnRatePerHour; got < 9.9 || got > 10.1 {
		t.Errorf("burn rate = %v, want ~10 from current window only", got)
	}
}

// TestShortSpanIsUnknown guards against extrapolating a confident rate from
// integer-percentage jitter over a few seconds.
func TestShortSpanIsUnknown(t *testing.T) {
	p := Compute(series(10, 11, 20*time.Second, 3, reset), base, 90)
	if p.BurnRateKnown {
		t.Errorf("span under minSpan should not yield a rate, got %v", p.BurnRatePerHour)
	}
	if p.Verdict != VerdictUnknown {
		t.Errorf("verdict = %q, want %q", p.Verdict, VerdictUnknown)
	}
}

func TestNoSamples(t *testing.T) {
	p := Compute(nil, base, 90)
	if p.Verdict != VerdictUnknown || p.BurnRateKnown {
		t.Errorf("empty input should be unknown, got %+v", p)
	}
}

// TestNegativeBurnRateIsValid: on a rolling window, usage aging out can exceed
// usage coming in. That must read as idle/underused, never as a forecast.
func TestNegativeBurnRateIsValid(t *testing.T) {
	p := Compute(series(40, 30, time.Hour, 10, reset), base, 90)
	if p.BurnRatePerHour >= 0 {
		t.Fatalf("expected negative burn rate, got %v", p.BurnRatePerHour)
	}
	if p.ExhaustsAt != nil {
		t.Error("declining usage must not forecast exhaustion")
	}
	if p.Verdict != VerdictIdle {
		t.Errorf("verdict = %q, want %q", p.Verdict, VerdictIdle)
	}
}

// TestExhaustedStillReportsBurnRate: past the threshold the rate is still the
// user's main signal for whether they are climbing further or coasting back
// down toward the reset, so it must survive the exhausted branch.
func TestExhaustedStillReportsBurnRate(t *testing.T) {
	p := Compute(series(88, 95, time.Hour, 10, reset), base, 90)
	if p.Verdict != VerdictExhausted {
		t.Fatalf("verdict = %q, want %q", p.Verdict, VerdictExhausted)
	}
	if !p.BurnRateKnown {
		t.Fatal("burn rate must still be reported when exhausted")
	}
	if got := p.BurnRatePerHour; got < 6.9 || got > 7.1 {
		t.Errorf("burn rate = %v, want ~7", got)
	}
}
