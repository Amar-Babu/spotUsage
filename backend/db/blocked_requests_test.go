package db

import (
	"path/filepath"
	"testing"
	"time"
)

// TestLogAndCountBlockedRequests covers queue item #18's audit-log design
// (replacing the old queued_requests literal-replay-queue table, which
// couldn't actually work — a rejected request's HTTP connection is already
// closed by the time anything could "drain" it).
func TestLogAndCountBlockedRequests(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	before := time.Now().Add(-time.Second)

	if err := LogBlockedRequest("session", "POST", "/v1/messages"); err != nil {
		t.Fatalf("LogBlockedRequest failed: %v", err)
	}
	if err := LogBlockedRequest("weekly", "POST", "/v1/messages"); err != nil {
		t.Fatalf("LogBlockedRequest failed: %v", err)
	}
	if err := LogBlockedRequest("both", "POST", "/v1/complete"); err != nil {
		t.Fatalf("LogBlockedRequest failed: %v", err)
	}

	count, err := CountBlockedRequestsSince(before)
	if err != nil {
		t.Fatalf("CountBlockedRequestsSince failed: %v", err)
	}
	if count != 3 {
		t.Errorf("CountBlockedRequestsSince(before all 3) = %d, want 3", count)
	}

	// A "since" timestamp after all three log entries should find none —
	// this is what scopes QueuedRequestCount to "the current streak" once
	// GatewayManager.blockedSince resets.
	after := time.Now().Add(time.Second)
	countAfter, err := CountBlockedRequestsSince(after)
	if err != nil {
		t.Fatalf("CountBlockedRequestsSince failed: %v", err)
	}
	if countAfter != 0 {
		t.Errorf("CountBlockedRequestsSince(after all 3) = %d, want 0", countAfter)
	}
}

// TestQueuedRequestsTableDropped confirms the old literal-replay-queue
// table is actually gone after migrate() runs, not just unused.
func TestQueuedRequestsTableDropped(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	database, err := Init(dbPath)
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	var name string
	err = database.QueryRow(
		"SELECT name FROM sqlite_master WHERE type='table' AND name='queued_requests'",
	).Scan(&name)
	if err == nil {
		t.Error("expected queued_requests table to be dropped, but it still exists")
	}

	// blocked_requests should exist in its place.
	err = database.QueryRow(
		"SELECT name FROM sqlite_master WHERE type='table' AND name='blocked_requests'",
	).Scan(&name)
	if err != nil {
		t.Errorf("expected blocked_requests table to exist: %v", err)
	}
}
