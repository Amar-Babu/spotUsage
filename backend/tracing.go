package main

import (
	"log"
	"net/http"

	"github.com/amarbabu/spotUsage/backend/db"
)

// traceQueue buffers RequestTrace writes so recording never adds latency
// to the actual proxied response — same "fire-and-forget, log on failure"
// philosophy as gateway auth metering (see gateway.go's checkGatewayAuth).
// Buffered (not unbounded) so a stalled DB can't leak goroutines forever;
// a full queue just drops the trace (observability losing a sample under
// extreme load beats observability itself becoming the bottleneck).
var traceQueue = make(chan db.RequestTrace, 256)

func init() {
	go func() {
		for t := range traceQueue {
			if err := db.RecordRequestTrace(t); err != nil {
				log.Printf("failed to record request trace: %v", err)
			}
		}
	}()
}

func enqueueTrace(t db.RequestTrace) {
	select {
	case traceQueue <- t:
	default:
		log.Printf("trace queue full, dropping trace for %s %s", t.Method, t.Path)
	}
}

// responseRecorder wraps http.ResponseWriter to capture the status code
// ultimately written, regardless of which code path in handleProxyRequest
// writes it (blocked, auth-rejected, cache hit, or a real proxied
// response) — lets one deferred call at the top of the handler record a
// trace for every outcome instead of duplicating logging at each return.
type responseRecorder struct {
	http.ResponseWriter
	status int
}

func (r *responseRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Flush forwards to the underlying ResponseWriter's Flush when available.
// Without this, wrapping w in responseRecorder would make it fail the
// http.Flusher type assertion httputil.ReverseProxy uses to stream
// responses incrementally (SSE, etc.) — silently changing streaming
// requests to fully-buffered ones, a behavior regression tracing must not
// introduce.
func (r *responseRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// requestTraceState accumulates the fields a trace needs as
// handleProxyRequest progresses — provider/model aren't known until
// routing resolves, cache-hit isn't known until the cache lookup runs, so
// this is populated incrementally rather than all at once.
type requestTraceState struct {
	providerID string
	model      string
	cacheHit   bool
	outcome    string
}
