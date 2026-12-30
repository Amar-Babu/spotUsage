package db

import (
	"path/filepath"
	"testing"
	"time"
)

// TestSaveAndGetDailyUsageRoundTrip covers the queue item #17 addition:
// SaveDailyUsage/GetDailyUsage/GetRecentUsage existed since an earlier
// session but were never called or exercised — this locks in the actual
// column mapping (session vs weekly) now that the table carries both axes.
func TestSaveAndGetDailyUsageRoundTrip(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	// Derived from the clock rather than hardcoded: GetRecentUsage filters on
	// DATE('now', '-N days'), so any fixed date silently ages out of the
	// window and turns this into a test that passes only in the week it was
	// written. The previous literal ("2026-07-12") did exactly that and had
	// been failing every run since 2026-07-19.
	//
	// UTC specifically, to match both SQLite's DATE('now') (which is UTC) and
	// runDailyUsageSnapshotter's time.Now().UTC() — using the local date would
	// reintroduce the off-by-one this codebase has hit before, and only
	// between local midnight and UTC midnight.
	date := time.Now().UTC().Format("2006-01-02")
	if err := SaveDailyUsage(date, 42.5, 1000, 17.25, 2000, 5); err != nil {
		t.Fatalf("SaveDailyUsage failed: %v", err)
	}

	got, err := GetDailyUsage(date)
	if err != nil {
		t.Fatalf("GetDailyUsage failed: %v", err)
	}
	if got == nil {
		t.Fatal("expected a row, got nil")
	}
	if got.SessionPercentageUsed != 42.5 {
		t.Errorf("SessionPercentageUsed = %v, want 42.5", got.SessionPercentageUsed)
	}
	if got.SessionTokensUsed != 1000 {
		t.Errorf("SessionTokensUsed = %v, want 1000", got.SessionTokensUsed)
	}
	if got.WeeklyPercentageUsed != 17.25 {
		t.Errorf("WeeklyPercentageUsed = %v, want 17.25", got.WeeklyPercentageUsed)
	}
	if got.WeeklyTokensUsed != 2000 {
		t.Errorf("WeeklyTokensUsed = %v, want 2000", got.WeeklyTokensUsed)
	}
	if got.RequestCount != 5 {
		t.Errorf("RequestCount = %v, want 5", got.RequestCount)
	}

	// Re-saving the same date should overwrite, not duplicate (upsert
	// semantics — see SaveDailyUsage's doc comment).
	if err := SaveDailyUsage(date, 55.0, 1500, 20.0, 2500, 8); err != nil {
		t.Fatalf("second SaveDailyUsage failed: %v", err)
	}
	updated, err := GetDailyUsage(date)
	if err != nil {
		t.Fatalf("GetDailyUsage after update failed: %v", err)
	}
	if updated.SessionPercentageUsed != 55.0 {
		t.Errorf("after upsert, SessionPercentageUsed = %v, want 55.0", updated.SessionPercentageUsed)
	}

	recent, err := GetRecentUsage(7)
	if err != nil {
		t.Fatalf("GetRecentUsage failed: %v", err)
	}
	if len(recent) != 1 {
		t.Fatalf("expected 1 row from GetRecentUsage, got %d", len(recent))
	}
	if recent[0].WeeklyPercentageUsed != 20.0 {
		t.Errorf("GetRecentUsage row WeeklyPercentageUsed = %v, want 20.0", recent[0].WeeklyPercentageUsed)
	}
}

// TestGetDailyUsageReturnsNilForMissingDate confirms the "not found" case
// returns nil, nil rather than an error — matching GetCronJob/GetCronTask's
// established convention elsewhere in this package.
func TestGetDailyUsageReturnsNilForMissingDate(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if _, err := Init(dbPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	got, err := GetDailyUsage("2099-01-01")
	if err != nil {
		t.Fatalf("expected no error for a missing date, got: %v", err)
	}
	if got != nil {
		t.Errorf("expected nil for a missing date, got: %+v", got)
	}
}

// TestMigrateIsIdempotent guards the ALTER TABLE migration in Init(): a
// database that already has the weekly_* columns (e.g. from a previous
// run) must not error on a second Init() call.
func TestMigrateIsIdempotent(t *testing.T) {
	dbInstance = nil
	dbPath := filepath.Join(t.TempDir(), "test.db")
	database, err := Init(dbPath)
	if err != nil {
		t.Fatalf("first Init failed: %v", err)
	}

	if err := migrate(database); err != nil {
		t.Fatalf("second migrate() call failed — migration is not idempotent: %v", err)
	}
}
