package db

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRecordAndListRequestTraces(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	traces := []RequestTrace{
		{ProviderID: "anthropic", Model: "claude-opus-4", Method: "POST", Path: "/v1/messages", StatusCode: 200, Outcome: "proxied", LatencyMs: 120},
		{ProviderID: "", Model: "", Method: "POST", Path: "/v1/messages", StatusCode: 429, Outcome: "blocked", LatencyMs: 1},
		{ProviderID: "anthropic", Model: "claude-opus-4", Method: "POST", Path: "/v1/messages", StatusCode: 200, Outcome: "cache_hit", CacheHit: true, LatencyMs: 2},
	}
	for _, tr := range traces {
		if err := RecordRequestTrace(tr); err != nil {
			t.Fatalf("RecordRequestTrace failed: %v", err)
		}
	}

	got, err := ListRequestTraces(10)
	if err != nil {
		t.Fatalf("ListRequestTraces failed: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 traces, got %d", len(got))
	}
	// Newest first.
	if got[0].Outcome != "cache_hit" {
		t.Errorf("expected newest trace first (cache_hit), got %q", got[0].Outcome)
	}
	if !got[0].CacheHit {
		t.Error("expected CacheHit true on the cache_hit trace")
	}
}

func TestListRequestTracesRespectsLimit(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	for i := 0; i < 5; i++ {
		if err := RecordRequestTrace(RequestTrace{Method: "POST", Path: "/v1/messages", StatusCode: 200, Outcome: "proxied"}); err != nil {
			t.Fatalf("RecordRequestTrace failed: %v", err)
		}
	}

	got, err := ListRequestTraces(2)
	if err != nil {
		t.Fatalf("ListRequestTraces failed: %v", err)
	}
	if len(got) != 2 {
		t.Errorf("expected limit=2 to return 2 rows, got %d", len(got))
	}
}

func TestGetRequestOutcomeCounts(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	traces := []RequestTrace{
		{ProviderID: "anthropic", Outcome: "proxied", Method: "POST", Path: "/v1/messages", StatusCode: 200, LatencyMs: 100},
		{ProviderID: "anthropic", Outcome: "proxied", Method: "POST", Path: "/v1/messages", StatusCode: 200, LatencyMs: 200},
		{ProviderID: "anthropic", Outcome: "cache_hit", CacheHit: true, Method: "POST", Path: "/v1/messages", StatusCode: 200, LatencyMs: 2},
		{ProviderID: "", Outcome: "blocked", Method: "POST", Path: "/v1/messages", StatusCode: 429, LatencyMs: 1},
	}
	for _, tr := range traces {
		if err := RecordRequestTrace(tr); err != nil {
			t.Fatalf("RecordRequestTrace failed: %v", err)
		}
	}

	counts, err := GetRequestOutcomeCounts(time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("GetRequestOutcomeCounts failed: %v", err)
	}

	var anthropicProxied, anthropicCacheHit, blocked *RequestOutcomeCount
	for i := range counts {
		c := &counts[i]
		switch {
		case c.ProviderID == "anthropic" && c.Outcome == "proxied":
			anthropicProxied = c
		case c.ProviderID == "anthropic" && c.Outcome == "cache_hit":
			anthropicCacheHit = c
		case c.ProviderID == "" && c.Outcome == "blocked":
			blocked = c
		}
	}

	if anthropicProxied == nil {
		t.Fatal("expected an anthropic/proxied aggregate row")
	}
	if anthropicProxied.Count != 2 {
		t.Errorf("expected 2 proxied requests, got %d", anthropicProxied.Count)
	}
	if anthropicProxied.AvgLatencyMs != 150 {
		t.Errorf("expected avg latency 150ms, got %v", anthropicProxied.AvgLatencyMs)
	}

	if anthropicCacheHit == nil {
		t.Fatal("expected an anthropic/cache_hit aggregate row")
	}
	if anthropicCacheHit.CacheHitCount != 1 {
		t.Errorf("expected 1 cache hit counted, got %d", anthropicCacheHit.CacheHitCount)
	}

	if blocked == nil {
		t.Fatal("expected a blocked aggregate row with empty provider_id")
	}
	if blocked.Count != 1 {
		t.Errorf("expected 1 blocked request, got %d", blocked.Count)
	}
}

func TestPurgeRequestTracesOlderThan(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if err := RecordRequestTrace(RequestTrace{Method: "POST", Path: "/v1/messages", StatusCode: 200, Outcome: "proxied"}); err != nil {
		t.Fatalf("RecordRequestTrace failed: %v", err)
	}

	// Cutoff in the past — nothing should be purged.
	if err := PurgeRequestTracesOlderThan(time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("PurgeRequestTracesOlderThan failed: %v", err)
	}
	got, err := ListRequestTraces(10)
	if err != nil {
		t.Fatalf("ListRequestTraces failed: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected the row to survive a past cutoff, got %d rows", len(got))
	}

	// Cutoff in the future — the row should be purged.
	if err := PurgeRequestTracesOlderThan(time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("PurgeRequestTracesOlderThan failed: %v", err)
	}
	got, err = ListRequestTraces(10)
	if err != nil {
		t.Fatalf("ListRequestTraces failed: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected the row to be purged with a future cutoff, got %d rows", len(got))
	}
}
