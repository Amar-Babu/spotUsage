package main

import "testing"

func TestLabelValueEscapesQuotesAndBackslashes(t *testing.T) {
	got := labelValue(`weird"provider\name`)
	want := `weird\"provider\\name`
	if got != want {
		t.Errorf("expected %q, got %q", want, got)
	}
}

func TestLabelValueEmptyBecomesUnknown(t *testing.T) {
	if got := labelValue(""); got != "unknown" {
		t.Errorf("expected empty string to become \"unknown\", got %q", got)
	}
}

func TestCircuitStateName(t *testing.T) {
	cases := []struct {
		state circuitState
		want  string
	}{
		{circuitClosed, "closed"},
		{circuitHalfOpen, "half_open"},
		{circuitOpen, "open"},
	}
	for _, c := range cases {
		if got := circuitStateName(c.state); got != c.want {
			t.Errorf("circuitStateName(%v) = %q, want %q", c.state, got, c.want)
		}
	}
}

func TestBoolToInt(t *testing.T) {
	if boolToInt(true) != 1 {
		t.Error("expected boolToInt(true) == 1")
	}
	if boolToInt(false) != 0 {
		t.Error("expected boolToInt(false) == 0")
	}
}

func TestBreakerRegistrySnapshotReflectsState(t *testing.T) {
	reg := &breakerRegistry{breakers: make(map[string]*CircuitBreaker)}
	cb := reg.get("test-provider", 1, 0)
	cb.RecordFailure() // opens immediately (threshold 1)

	snap := reg.snapshot()
	if snap["test-provider"] != circuitOpen {
		t.Errorf("expected snapshot to reflect open state, got %v", snap["test-provider"])
	}
}
