package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/springeye/opentunnel-go/internal/tunnel"
)

// ErrConflict is returned when a write loses the optimistic-lock race:
// another writer changed the row's revision since it was read.
var ErrConflict = errors.New("record conflict")

// migrateV2 adds the tunnels table, shaped after the upstream MySQL
// schema (crates/opentunnel-server/src/store.rs SCHEMA):
// the record is stored as JSON text exactly as serialized (a JSON
// column type would reorder keys), revision is the optimistic lock,
// and deleted/issuing are derived columns for queries.
// alarm_at (the renewal alarm, Unix ms) is created for schema parity
// with upstream but not used yet: renewals and the job runner arrive
// with M3/M4.
func migrateV2(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tunnels (
		id         TEXT PRIMARY KEY,
		record     TEXT NOT NULL,
		revision   INTEGER NOT NULL,
		deleted    INTEGER NOT NULL DEFAULT 0,
		issuing    INTEGER NOT NULL DEFAULT 0,
		alarm_at   INTEGER NULL,
		updated_at INTEGER NOT NULL
	)`)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS tunnels_issuing ON tunnels(issuing, deleted)`)
	return err
}

// IssuingTunnelIDs lists live tunnels whose certificate is still
// being issued (the issuing flag, or a challenge state in the record),
// for the job runner's orphan reconcile.
func (s *Store) IssuingTunnelIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM tunnels
		WHERE deleted = 0 AND (issuing = 1 OR record LIKE '%"type":"challenge"%')`)
	if err != nil {
		return nil, fmt.Errorf("scan issuing tunnels: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Loaded is a tunnel row: the record and the revision it was read at.
type Loaded struct {
	Record   *tunnel.StoredTunnel
	Revision uint64
}

// LoadTunnel reads a tunnel's record and revision. found is false when
// there is no row (never-created tunnels; deleted rows stay).
func (s *Store) LoadTunnel(ctx context.Context, id string) (Loaded, bool, error) {
	var (
		record   string
		revision uint64
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT record, revision FROM tunnels WHERE id = ?`, id,
	).Scan(&record, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return Loaded{}, false, nil
	}
	if err != nil {
		return Loaded{}, false, fmt.Errorf("load tunnel: %w", err)
	}
	rec, err := tunnel.UnmarshalRecord(record)
	if err != nil {
		return Loaded{}, false, fmt.Errorf("decode tunnel %s: %w", id, err)
	}
	return Loaded{Record: rec, Revision: revision}, true, nil
}

// SaveTunnel inserts the record (expectRevision 0) or updates the row
// only if its revision is still the one read, bumping the revision.
// Returns the row's new revision. A mismatched or taken revision
// returns ErrConflict.
func (s *Store) SaveTunnel(ctx context.Context, rec *tunnel.StoredTunnel, expectRevision uint64) (uint64, error) {
	record, err := tunnel.MarshalRecord(rec)
	if err != nil {
		return 0, fmt.Errorf("encode tunnel %s: %w", rec.ID, err)
	}
	deleted := 0
	if rec.IsDeleted() {
		deleted = 1
	}
	issuing := 0
	if rec.Issuing() {
		issuing = 1
	}
	if expectRevision == 0 {
		res, err := s.db.ExecContext(ctx,
			`INSERT INTO tunnels (id, record, revision, deleted, issuing, updated_at)
			 VALUES (?, ?, 1, ?, ?, unixepoch())
			 ON CONFLICT(id) DO NOTHING`,
			rec.ID, record, deleted, issuing)
		if err != nil {
			return 0, fmt.Errorf("insert tunnel: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, ErrConflict
		}
		return 1, nil
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE tunnels SET record = ?, revision = revision + 1, deleted = ?, issuing = ?,
		   updated_at = unixepoch()
		 WHERE id = ? AND revision = ?`,
		record, deleted, issuing, rec.ID, expectRevision)
	if err != nil {
		return 0, fmt.Errorf("update tunnel: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, ErrConflict
	}
	return expectRevision + 1, nil
}

// LiveTunnelRecords reads every live (non-deleted) tunnel's record,
// in id order (the admin console's dashboard).
func (s *Store) LiveTunnelRecords(ctx context.Context) ([]*tunnel.StoredTunnel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT record FROM tunnels WHERE deleted = 0 ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list tunnels: %w", err)
	}
	defer rows.Close()
	var out []*tunnel.StoredTunnel
	for rows.Next() {
		var record string
		if err := rows.Scan(&record); err != nil {
			return nil, err
		}
		rec, err := tunnel.UnmarshalRecord(record)
		if err != nil {
			return nil, fmt.Errorf("decode tunnel record: %w", err)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// LiveTunnelIDs lists every live tunnel's ID (the admin console's
// live monitor counts attached tunnels).
func (s *Store) LiveTunnelIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM tunnels WHERE deleted = 0 ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list tunnel ids: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// TunnelCertificateExpiries maps every live tunnel's ready
// certificate ID to its expiry timestamp (the jobs page's expiry
// badge, M12: a done job shows when the certificate it issued
// expires, as long as that certificate is still the tunnel's current
// one). Renewed-over certificates simply have no entry.
func (s *Store) TunnelCertificateExpiries(ctx context.Context) (map[string]string, error) {
	records, err := s.LiveTunnelRecords(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string)
	for _, rec := range records {
		if rec.Certificate == nil || rec.Certificate.State.Type != tunnel.CertStateReady {
			continue
		}
		if id, expiry := rec.Certificate.ID, rec.Certificate.State.Expiry; id != "" && expiry != "" {
			out[id] = expiry
		}
	}
	return out, nil
}

// EachRecord streams every stored record's JSON text (live and
// deleted alike) to fn, in id order — the admin console's export,
// byte-identical to what was stored (upstream admin export).
func (s *Store) EachRecord(ctx context.Context, fn func(record string) error) error {
	rows, err := s.db.QueryContext(ctx, `SELECT record FROM tunnels ORDER BY id`)
	if err != nil {
		return fmt.Errorf("stream records: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var record string
		if err := rows.Scan(&record); err != nil {
			return err
		}
		if err := fn(record); err != nil {
			return err
		}
	}
	return rows.Err()
}
