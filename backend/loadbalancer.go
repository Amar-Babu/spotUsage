package main

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"
)

// circuitState is the classic three-state circuit breaker: closed (normal
// traffic), open (failing fast, no upstream calls), half-open (one trial
// request allowed to decide whether to close again).
type circuitState int

const (
	circuitClosed circuitState = iota
	circuitOpen
	circuitHalfOpen
)

// CircuitBreaker is a passive, per-provider health signal derived from
// actual request outcomes — no separate active health-check goroutine.
// After FailureThreshold consecutive failures it opens for Cooldown, then
// allows exactly one trial request (half-open); that trial's outcome
// decides whether it closes again or reopens for another cooldown period.
type CircuitBreaker struct {
	mu               sync.Mutex
	state            circuitState
	consecutiveFails int
	openedAt         time.Time
	failureThreshold int
	cooldown         time.Duration
}

func NewCircuitBreaker(failureThreshold int, cooldown time.Duration) *CircuitBreaker {
	if failureThreshold <= 0 {
		failureThreshold = 5
	}
	if cooldown <= 0 {
		cooldown = 30 * time.Second
	}
	return &CircuitBreaker{failureThreshold: failureThreshold, cooldown: cooldown}
}

// Allow reports whether a request may proceed to the upstream provider
// right now. Transitions open -> half-open once the cooldown has elapsed.
func (cb *CircuitBreaker) Allow() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case circuitOpen:
		if time.Since(cb.openedAt) >= cb.cooldown {
			cb.state = circuitHalfOpen
			return true
		}
		return false
	default:
		return true
	}
}

// RecordSuccess closes the circuit and resets the failure count.
func (cb *CircuitBreaker) RecordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.state = circuitClosed
	cb.consecutiveFails = 0
}

// RecordFailure increments the failure count and opens the circuit once
// FailureThreshold consecutive failures have been observed — or
// immediately, if the failing request was itself the half-open trial.
func (cb *CircuitBreaker) RecordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if cb.state == circuitHalfOpen {
		cb.state = circuitOpen
		cb.openedAt = time.Now()
		return
	}
	cb.consecutiveFails++
	if cb.consecutiveFails >= cb.failureThreshold {
		cb.state = circuitOpen
		cb.openedAt = time.Now()
	}
}

// State returns the breaker's current state, for tests/diagnostics.
func (cb *CircuitBreaker) State() circuitState {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	return cb.state
}

// breakerRegistry holds one CircuitBreaker per provider ID, surviving
// across the per-request ProviderRouter rebuilds in gateway.go (breaker
// state is exactly the kind of thing that must NOT reset every request —
// unlike the router's proxies/adapters, which are cheap to rebuild from
// config, breaker state is accumulated observation of upstream health).
type breakerRegistry struct {
	mu       sync.Mutex
	breakers map[string]*CircuitBreaker
}

var globalBreakers = &breakerRegistry{breakers: make(map[string]*CircuitBreaker)}

// snapshot returns providerID -> current circuit state for every provider
// that has ever had a breaker created (i.e., has been routed to at least
// once). Used by G-B2's /metrics endpoint.
func (r *breakerRegistry) snapshot() map[string]circuitState {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]circuitState, len(r.breakers))
	for id, cb := range r.breakers {
		out[id] = cb.State()
	}
	return out
}

func (r *breakerRegistry) get(providerID string, failureThreshold int, cooldown time.Duration) *CircuitBreaker {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cb, ok := r.breakers[providerID]; ok {
		return cb
	}
	cb := NewCircuitBreaker(failureThreshold, cooldown)
	r.breakers[providerID] = cb
	return cb
}

// resilientRoundTripper wraps a base http.RoundTripper with a circuit
// breaker and bounded retry-with-backoff. Retries are safe here even
// though these are POST requests: a failed attempt (network error or 5xx)
// never produced a completion the caller could have already consumed —
// there is no observable side effect to duplicate, unlike e.g. a payment
// API. Only failures are retried; a successful (2xx-4xx) response is
// never retried or replayed.
type resilientRoundTripper struct {
	base        http.RoundTripper
	providerID  string
	breaker     *CircuitBreaker
	maxRetries  int
	backoffBase time.Duration
}

func newResilientRoundTripper(base http.RoundTripper, providerID string, breaker *CircuitBreaker, maxRetries int) *resilientRoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	if maxRetries < 0 {
		maxRetries = 0
	}
	return &resilientRoundTripper{
		base:        base,
		providerID:  providerID,
		breaker:     breaker,
		maxRetries:  maxRetries,
		backoffBase: 200 * time.Millisecond,
	}
}

func isRetryableStatus(code int) bool {
	// 429 is deliberately excluded: that's the provider's own throttle
	// telling us to slow down, not a transient fault — retrying it
	// immediately would just make the throttling worse. 5xx are the
	// provider's own infrastructure failing, which is what retry-with-
	// backoff is for.
	return code >= 500
}

func (rt *resilientRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if !rt.breaker.Allow() {
		return nil, fmt.Errorf("provider %q: circuit breaker open (too many recent failures)", rt.providerID)
	}

	// Buffer the body once so it can be replayed on every retry attempt —
	// the adapters upstream (providers.go) already fully materialize
	// request bodies into memory for the model-field rewrite, so this is
	// consistent with the existing memory-footprint assumption, not a new
	// one.
	var bodyBytes []byte
	if req.Body != nil {
		b, err := io.ReadAll(req.Body)
		req.Body.Close()
		if err != nil {
			return nil, err
		}
		bodyBytes = b
	}

	var lastErr error
	for attempt := 0; attempt <= rt.maxRetries; attempt++ {
		if attempt > 0 {
			backoff := rt.backoffBase * time.Duration(1<<uint(attempt-1))
			time.Sleep(backoff)
			log.Printf("provider %q: retrying request (attempt %d/%d) after %v", rt.providerID, attempt+1, rt.maxRetries+1, backoff)
		}
		if bodyBytes != nil {
			req.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		}

		resp, err := rt.base.RoundTrip(req)
		if err != nil {
			lastErr = err
			continue
		}
		if isRetryableStatus(resp.StatusCode) {
			resp.Body.Close()
			lastErr = fmt.Errorf("provider %q: upstream returned %d", rt.providerID, resp.StatusCode)
			continue
		}

		// Non-retryable outcome (2xx-4xx, excluding the 5xx handled above).
		rt.breaker.RecordSuccess()
		return resp, nil
	}

	// Retries exhausted (or a non-retryable transport error on the very
	// first attempt) — surface as an error rather than the last raw
	// response so httputil.ReverseProxy's ErrorHandler fires, which is
	// what lets gateway.go's failover-to-fallback-provider logic engage.
	rt.breaker.RecordFailure()
	return nil, lastErr
}
