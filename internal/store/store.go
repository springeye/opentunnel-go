// Package store manages the SQLite database: connection lifecycle and
// versioned schema migrations.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// Store wraps the SQLite database handle.
type Store struct {
	db *sql.DB
}

// Open connects to the SQLite database at path and applies pending
// migrations. The connection is configured with WAL journaling and a
// busy timeout so concurrent readers/writers do not fail immediately.
func Open(path string) (*Store, error) {
	return openMigrated(path, len(migrations))
}

// openMigrated connects like Open but applies migrations only up to
// target (inclusive). Tests use it to build legacy databases and then
// upgrade them through Open.
func openMigrated(path string, target int) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite is a single-writer database; serialize access.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(context.Background(), target); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database handle.
func (s *Store) Close() error {
	return s.db.Close()
}

// Ping verifies the database is reachable.
func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// migrations holds one entry per schema version, in order. New
// milestones append new entries; existing ones must never change.
var migrations = []migration{
	{version: 1, up: migrateV1},
	{version: 2, up: migrateV2},
	{version: 3, up: migrateV3},
	{version: 4, up: migrateV4},
	{version: 5, up: migrateV5},
	{version: 6, up: migrateV6},
}

type migration struct {
	version int
	up      func(ctx context.Context, tx *sql.Tx) error
}

// migrate applies pending migrations up to target (inclusive). Open
// passes len(migrations); tests pass a lower target to build legacy
// databases and then upgrade them through Open.
func (s *Store) migrate(ctx context.Context, target int) error {
	if err := s.ensureMigrationsTable(ctx); err != nil {
		return err
	}
	current, err := s.currentVersion(ctx)
	if err != nil {
		return err
	}
	for _, m := range migrations {
		if m.version <= current || m.version > target {
			continue
		}
		if err := s.apply(ctx, m); err != nil {
			return fmt.Errorf("migration v%d: %w", m.version, err)
		}
	}
	return nil
}

func (s *Store) ensureMigrationsTable(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`)
	return err
}

func (s *Store) currentVersion(ctx context.Context) (int, error) {
	var v sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&v)
	if err != nil {
		return 0, err
	}
	if !v.Valid {
		return 0, nil
	}
	return int(v.Int64), nil
}

func (s *Store) apply(ctx context.Context, m migration) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := m.up(ctx, tx); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
		m.version, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Version returns the currently applied schema version.
func (s *Store) Version(ctx context.Context) (int, error) {
	return s.currentVersion(ctx)
}

// DB exposes the raw database handle (the admin console's backup page
// runs VACUUM INTO through it). Callers must not close it.
func (s *Store) DB() *sql.DB {
	return s.db
}

// migrateV1 creates the baseline tables. Tunnels/jobs and other domain
// tables are added by later milestone migrations.
func migrateV1(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE meta (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`)
	return err
}
