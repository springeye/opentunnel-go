package store

import (
	"context"
	"path/filepath"
	"testing"
)

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func TestMigrateCreatesLatest(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	v, err := s.Version(ctx)
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	if v != 3 {
		t.Fatalf("version = %d, want 3", v)
	}
	for _, table := range []string{"schema_migrations", "meta", "tunnels", "rate_limits"} {
		var name string
		err := s.db.QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name)
		if err != nil {
			t.Errorf("table %s missing: %v", table, err)
		}
	}
}

func TestReopenIdempotent(t *testing.T) {
	_, path := openTemp(t)
	// Reopen the same file: migrations must be a no-op, not an error.
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	v, err := s2.Version(context.Background())
	if err != nil {
		t.Fatalf("Version after reopen: %v", err)
	}
	if v != 3 {
		t.Fatalf("version after reopen = %d, want 3", v)
	}
}

func TestPing(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
}
