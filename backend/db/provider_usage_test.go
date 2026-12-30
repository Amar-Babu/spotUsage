package db

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRecordAndSummarizeProviderUsage(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if err := RecordProviderUsage("anthropic", "claude-opus-4", 100, 50, 0, ""); err != nil {
		t.Fatalf("RecordProviderUsage failed: %v", err)
	}
	if err := RecordProviderUsage("anthropic", "claude-opus-4", 200, 100, 0, ""); err != nil {
		t.Fatalf("RecordProviderUsage failed: %v", err)
	}
	if err := RecordProviderUsage("openai-test", "gpt-4o", 500, 250, 3.75, ""); err != nil {
		t.Fatalf("RecordProviderUsage failed: %v", err)
	}

	summary, err := GetProviderUsageSummary(time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("GetProviderUsageSummary failed: %v", err)
	}
	if len(summary) != 2 {
		t.Fatalf("expected 2 aggregated rows (one per provider+model), got %d", len(summary))
	}

	var anthropicRow, openaiRow *ProviderUsageSummary
	for i := range summary {
		switch summary[i].ProviderID {
		case "anthropic":
			anthropicRow = &summary[i]
		case "openai-test":
			openaiRow = &summary[i]
		}
	}

	if anthropicRow == nil {
		t.Fatal("expected an anthropic row")
	}
	if anthropicRow.RequestCount != 2 {
		t.Errorf("expected 2 anthropic requests aggregated, got %d", anthropicRow.RequestCount)
	}
	if anthropicRow.InputTokens != 300 || anthropicRow.OutputTokens != 150 {
		t.Errorf("expected anthropic totals (300, 150), got (%d, %d)", anthropicRow.InputTokens, anthropicRow.OutputTokens)
	}

	if openaiRow == nil {
		t.Fatal("expected an openai-test row")
	}
	if openaiRow.CostUSD != 3.75 {
		t.Errorf("expected openai-test cost 3.75, got %v", openaiRow.CostUSD)
	}
}

func TestGetUseCaseCostSummary(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if err := RecordProviderUsage("anthropic", "claude-opus-4", 100, 50, 1.0, "search-ranking"); err != nil {
		t.Fatalf("RecordProviderUsage failed: %v", err)
	}
	if err := RecordProviderUsage("openai-test", "gpt-4o", 200, 100, 2.0, "search-ranking"); err != nil {
		t.Fatalf("RecordProviderUsage failed: %v", err)
	}
	if err := RecordProviderUsage("anthropic", "claude-opus-4", 50, 25, 0.5, ""); err != nil {
		t.Fatalf("RecordProviderUsage failed: %v", err)
	}

	summary, err := GetUseCaseCostSummary(time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("GetUseCaseCostSummary failed: %v", err)
	}
	if len(summary) != 2 {
		t.Fatalf("expected 2 use-case groups (search-ranking, untagged), got %d", len(summary))
	}

	var searchRanking, untagged *UseCaseCostSummary
	for i := range summary {
		switch summary[i].UseCase {
		case "search-ranking":
			searchRanking = &summary[i]
		case "":
			untagged = &summary[i]
		}
	}

	if searchRanking == nil {
		t.Fatal("expected a search-ranking group")
	}
	if searchRanking.RequestCount != 2 {
		t.Errorf("expected 2 requests tagged search-ranking (across both providers), got %d", searchRanking.RequestCount)
	}
	if searchRanking.CostUSD != 3.0 {
		t.Errorf("expected search-ranking cost 3.0, got %v", searchRanking.CostUSD)
	}

	if untagged == nil {
		t.Fatal("expected an untagged group")
	}
	if untagged.RequestCount != 1 {
		t.Errorf("expected 1 untagged request, got %d", untagged.RequestCount)
	}
}

func TestGetTotalCostSince(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if err := RecordProviderUsage("anthropic", "claude-opus-4", 1000, 500, 2.5, ""); err != nil {
		t.Fatalf("RecordProviderUsage failed: %v", err)
	}
	if err := RecordProviderUsage("openai-test", "gpt-4o", 2000, 1000, 3.5, ""); err != nil {
		t.Fatalf("RecordProviderUsage failed: %v", err)
	}

	total, err := GetTotalCostSince(time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("GetTotalCostSince failed: %v", err)
	}
	if total != 6.0 {
		t.Errorf("expected total 6.0, got %v", total)
	}

	// A cutoff in the future should exclude everything.
	total, err = GetTotalCostSince(time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("GetTotalCostSince failed: %v", err)
	}
	if total != 0 {
		t.Errorf("expected total 0 for a future cutoff, got %v", total)
	}
}

func TestGetProviderUsageSummaryExcludesOldRows(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if err := RecordProviderUsage("anthropic", "claude-opus-4", 10, 5, 0, ""); err != nil {
		t.Fatalf("RecordProviderUsage failed: %v", err)
	}

	// "since" set to the future — nothing recorded should be included.
	summary, err := GetProviderUsageSummary(time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("GetProviderUsageSummary failed: %v", err)
	}
	if len(summary) != 0 {
		t.Errorf("expected no rows for a since-time in the future, got %d", len(summary))
	}
}
