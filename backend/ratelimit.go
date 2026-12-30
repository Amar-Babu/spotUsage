package main

import (
	"sync"
	"time"
)

// RateLimiter enforces requests-per-minute caps, independent of (and
// complementary to) the subscription-quota threshold blocking blockStatus()
// already does and the failure-driven circuit breakers in loadbalancer.go.
// A fixed 60s window per key (not a sliding window or token bucket) —
// simple, and precise enough for a single-user local gateway; a burst at
// the window boundary can momentarily exceed the configured rate by up to
// 2x, an acceptable tradeoff for the implementation simplicity given this
// isn't protecting a shared multi-tenant resource (that's a Tier C
// concern, not this one).
type RateLimiter struct {
	mu       sync.Mutex
	counters map[string]*rateWindow
}

type rateWindow struct {
	windowStart time.Time
	count       int
}

func NewRateLimiter() *RateLimiter {
	return &RateLimiter{counters: make(map[string]*rateWindow)}
}

var globalRateLimiter = NewRateLimiter()

// Allow reports whether one more request under the given key is permitted
// this minute, given limitRPM (<=0 means unlimited — always allowed).
// Increments the counter as a side effect of a true result... and also of
// a false result, deliberately: a caller hammering past the limit still
// needs 60s of continued misses to age the window out, not a "free" reset
// on every rejected attempt.
func (rl *RateLimiter) Allow(key string, limitRPM int) bool {
	if limitRPM <= 0 {
		return true
	}

	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	w, ok := rl.counters[key]
	if !ok || now.Sub(w.windowStart) >= time.Minute {
		w = &rateWindow{windowStart: now, count: 0}
		rl.counters[key] = w
	}

	w.count++
	return w.count <= limitRPM
}
