package main

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/amarbabu/spotUsage/backend/db"
)

func TestResponseRecorderCapturesExplicitStatus(t *testing.T) {
	w := httptest.NewRecorder()
	rec := &responseRecorder{ResponseWriter: w}
	rec.WriteHeader(429)
	rec.Write([]byte("blocked"))

	if rec.status != 429 {
		t.Errorf("expected captured status 429, got %d", rec.status)
	}
	if w.Code != 429 {
		t.Errorf("expected underlying recorder to also see 429, got %d", w.Code)
	}
}

func TestResponseRecorderDefaultsTo200OnImplicitWrite(t *testing.T) {
	w := httptest.NewRecorder()
	rec := &responseRecorder{ResponseWriter: w}
	rec.Write([]byte("ok, no explicit WriteHeader call"))

	if rec.status != 200 {
		t.Errorf("expected implicit write to default to 200, got %d", rec.status)
	}
}

func TestResponseRecorderImplementsFlusher(t *testing.T) {
	w := httptest.NewRecorder()
	rec := &responseRecorder{ResponseWriter: w}
	// httptest.ResponseRecorder implements http.Flusher; this should not
	// panic and should reach it via the type assertion in Flush().
	rec.Flush()
	if !w.Flushed {
		t.Error("expected Flush() to forward to the underlying ResponseWriter")
	}
}

// TestNonBlockingSendDropsRatherThanBlocks exercises the exact select+
// default pattern enqueueTrace uses on the package-level traceQueue,
// against a small local channel instead of the real one. Deliberately
// avoids calling enqueueTrace/db.Init directly: the real traceQueue is
// drained by a long-lived background goroutine (tracing.go's init()) that
// outlives any single test function, so pointing it at a t.TempDir() DB
// races with that directory's cleanup once the test returns — this
// isolates the invariant under test (never blocks) from that shared,
// binary-lifetime state.
func TestNonBlockingSendDropsRatherThanBlocks(t *testing.T) {
	queue := make(chan db.RequestTrace, 4) // small and never drained, unlike the real one

	nonBlockingSend := func(t db.RequestTrace) (sent bool) {
		select {
		case queue <- t:
			return true
		default:
			return false
		}
	}

	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			nonBlockingSend(db.RequestTrace{Method: "POST", Path: "/v1/messages", StatusCode: 200, Outcome: "proxied"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("non-blocking send appears to have blocked")
	}
	if len(queue) != 4 {
		t.Errorf("expected the queue to fill to its capacity (4) and stop, got %d", len(queue))
	}
}
