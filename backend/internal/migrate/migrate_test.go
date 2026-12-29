package migrate_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/verspaetungsbegleiter/backend/internal/migrate"
)

func TestListMigrations_OrderedAndFiltered(t *testing.T) {
	dir := t.TempDir()

	os.WriteFile(filepath.Join(dir, "002_second.sql"), []byte("SELECT 2"), 0644)
	os.WriteFile(filepath.Join(dir, "001_first.sql"), []byte("SELECT 1"), 0644)
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("ignore me"), 0644)

	files, err := migrate.ListFiles(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("expected 2 files, got %d", len(files))
	}
	if files[0] != "001_first.sql" {
		t.Errorf("first file: got %q, want %q", files[0], "001_first.sql")
	}
	if files[1] != "002_second.sql" {
		t.Errorf("second file: got %q, want %q", files[1], "002_second.sql")
	}
}

func TestRunMigrations_IdempotentOnLivePostgres(t *testing.T) {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping live Postgres migration test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)

	// Running twice verifies schema_migrations tracking and IF NOT EXISTS idempotency.
	for i := 0; i < 2; i++ {
		if err := migrate.Run(ctx, pool, "../../migrations"); err != nil {
			t.Fatalf("migrate.Run pass %d failed: %v", i+1, err)
		}
	}
}
