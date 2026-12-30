package db

import (
	"os"
	"path/filepath"
	"testing"
)

// TestInitWorksRegardlessOfWorkingDirectory guards against a real bug: Init
// used to read the schema via the relative path "backend/db/schema.sql",
// which only resolved when the process's CWD happened to be the repo root
// — breaking both `go test` (which runs with CWD set to the package dir)
// and the compiled binary the moment it was run from anywhere else
// (confirmed by actually running it from /tmp before the go:embed fix).
// This test runs from wherever `go test` puts it (backend/db/), which
// alone would have failed under the old relative-path implementation.
func TestInitWorksRegardlessOfWorkingDirectory(t *testing.T) {
	dbInstance = nil // Init caches a package-level singleton; reset between tests

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")

	database, err := Init(dbPath)
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer database.Close()

	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("expected database file to exist at %s: %v", dbPath, err)
	}

	var tableName string
	err = database.QueryRow(
		"SELECT name FROM sqlite_master WHERE type='table' AND name='config'",
	).Scan(&tableName)
	if err != nil {
		t.Fatalf("expected schema.sql to have created the config table: %v", err)
	}
}
