package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCircuitBreakerOpensAfterThreshold(t *testing.T) {
	cb := NewCircuitBreaker(3, time.Minute)
	if cb.State() != circuitClosed {
		t.Fatalf("expected initial state closed, got %v", cb.State())
	}
	cb.RecordFailure()
	cb.RecordFailure()
	if cb.State() != circuitClosed {
		t.Fatalf("expected still closed after 2/3 failures, got %v", cb.State())
	}
	cb.RecordFailure()
	if cb.State() != circuitOpen {
		t.Fatalf("expected open after 3/3 failures, got %v", cb.State())
	}
	if cb.Allow() {
		t.Error("expected Allow() to be false while circuit is open and within cooldown")
	}
}

func TestCircuitBreakerHalfOpenAfterCooldown(t *testing.T) {
	cb := NewCircuitBreaker(1, 10*time.Millisecond)
	cb.RecordFailure()
	if cb.State() != circuitOpen {
		t.Fatalf("expected open, got %v", cb.State())
	}
	time.Sleep(20 * time.Millisecond)
	if !cb.Allow() {
		t.Fatal("expected Allow() true after cooldown elapsed (half-open trial)")
	}
	if cb.State() != circuitHalfOpen {
		t.Fatalf("expected half-open after Allow() past cooldown, got %v", cb.State())
	}
}

func TestCircuitBreakerHalfOpenTrialFailureReopens(t *testing.T) {
	cb := NewCircuitBreaker(1, 10*time.Millisecond)
	cb.RecordFailure() // opens
	time.Sleep(20 * time.Millisecond)
	cb.Allow() // -> half-open
	cb.RecordFailure()
	if cb.State() != circuitOpen {
		t.Fatalf("expected a failed half-open trial to reopen the circuit, got %v", cb.State())
	}
}

func TestCircuitBreakerHalfOpenTrialSuccessCloses(t *testing.T) {
	cb := NewCircuitBreaker(1, 10*time.Millisecond)
	cb.RecordFailure()
	time.Sleep(20 * time.Millisecond)
	cb.Allow()
	cb.RecordSuccess()
	if cb.State() != circuitClosed {
		t.Fatalf("expected a successful half-open trial to close the circuit, got %v", cb.State())
	}
}

// countingTransport counts RoundTrip calls and always returns the
// configured status code (or error).
type countingTransport struct {
	calls      int
	statusCode int
	err        error
}

func (ct *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ct.calls++
	if ct.err != nil {
		return nil, ct.err
	}
	return &http.Response{
		StatusCode: ct.statusCode,
		Body:       http.NoBody,
		Header:     make(http.Header),
	}, nil
}

func TestResilientRoundTripperRetriesOn5xx(t *testing.T) {
	base := &countingTransport{statusCode: 503}
	cb := NewCircuitBreaker(10, time.Minute)
	rt := newResilientRoundTripper(base, "test-provider", cb, 2)

	req := httptest.NewRequest("POST", "/v1/messages", nil)
	_, err := rt.RoundTrip(req)
	if err == nil {
		t.Fatal("expected an error after retries exhausted against a persistent 503")
	}
	if base.calls != 3 { // initial + 2 retries
		t.Errorf("expected 3 attempts (1 initial + 2 retries), got %d", base.calls)
	}
}

func TestResilientRoundTripperNoRetryOnSuccess(t *testing.T) {
	base := &countingTransport{statusCode: 200}
	cb := NewCircuitBreaker(10, time.Minute)
	rt := newResilientRoundTripper(base, "test-provider", cb, 2)

	req := httptest.NewRequest("POST", "/v1/messages", nil)
	resp, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != 200 {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}
	if base.calls != 1 {
		t.Errorf("expected exactly 1 attempt on immediate success, got %d", base.calls)
	}
}

func TestResilientRoundTripperNoRetryOn429(t *testing.T) {
	base := &countingTransport{statusCode: 429}
	cb := NewCircuitBreaker(10, time.Minute)
	rt := newResilientRoundTripper(base, "test-provider", cb, 2)

	req := httptest.NewRequest("POST", "/v1/messages", nil)
	resp, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != 429 {
		t.Errorf("expected 429 passed straight through, got %d", resp.StatusCode)
	}
	if base.calls != 1 {
		t.Errorf("expected exactly 1 attempt for 429 (not retried), got %d", base.calls)
	}
}

func TestResilientRoundTripperOpenCircuitFailsFast(t *testing.T) {
	base := &countingTransport{statusCode: 200}
	cb := NewCircuitBreaker(1, time.Minute)
	cb.RecordFailure() // opens immediately (threshold 1)
	rt := newResilientRoundTripper(base, "test-provider", cb, 2)

	req := httptest.NewRequest("POST", "/v1/messages", nil)
	_, err := rt.RoundTrip(req)
	if err == nil {
		t.Fatal("expected an error when circuit is open")
	}
	if base.calls != 0 {
		t.Errorf("expected 0 upstream calls while circuit is open, got %d", base.calls)
	}
}

func TestResilientRoundTripperNetworkErrorRetries(t *testing.T) {
	base := &countingTransport{err: errors.New("connection refused")}
	cb := NewCircuitBreaker(10, time.Minute)
	rt := newResilientRoundTripper(base, "test-provider", cb, 1)

	req := httptest.NewRequest("POST", "/v1/messages", nil)
	_, err := rt.RoundTrip(req)
	if err == nil {
		t.Fatal("expected an error after retries exhausted against a persistent network failure")
	}
	if base.calls != 2 { // initial + 1 retry
		t.Errorf("expected 2 attempts (1 initial + 1 retry), got %d", base.calls)
	}
}
