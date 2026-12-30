package main

import (
	"testing"
	"time"
)

func TestRateLimiterUnlimitedAlwaysAllows(t *testing.T) {
	rl := NewRateLimiter()
	for i := 0; i < 100; i++ {
		if !rl.Allow("anthropic", 0) {
			t.Fatal("expected limit <= 0 to always allow")
		}
	}
}

func TestRateLimiterAllowsUpToLimit(t *testing.T) {
	rl := NewRateLimiter()
	for i := 0; i < 5; i++ {
		if !rl.Allow("anthropic", 5) {
			t.Fatalf("expected request %d/5 to be allowed", i+1)
		}
	}
}

func TestRateLimiterRejectsOverLimit(t *testing.T) {
	rl := NewRateLimiter()
	for i := 0; i < 5; i++ {
		rl.Allow("anthropic", 5)
	}
	if rl.Allow("anthropic", 5) {
		t.Error("expected the 6th request within the same window to be rejected")
	}
}

func TestRateLimiterKeysAreIndependent(t *testing.T) {
	rl := NewRateLimiter()
	for i := 0; i < 5; i++ {
		rl.Allow("anthropic", 5)
	}
	if !rl.Allow("openai-test", 5) {
		t.Error("expected a different key to have its own independent limit")
	}
}

func TestRateLimiterWindowResets(t *testing.T) {
	rl := NewRateLimiter()
	rl.counters["anthropic"] = &rateWindow{windowStart: time.Now().Add(-2 * time.Minute), count: 999}

	if !rl.Allow("anthropic", 5) {
		t.Error("expected a stale (>1 minute old) window to reset and allow the request")
	}
}
