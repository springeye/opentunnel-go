// Rate limits (GCRA) storage and the issuance backlog count, per
// crates/opentunnel-server/src/store.rs take_rate/prune_rate_limits and
// the limits.rs description. SQLite is a single-writer database here
// (one pooled connection), which serializes the read-modify-write the
// same way upstream's conditional UPDATE does against MySQL.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// migrateV3 adds the rate_limits table (upstream adds it without a
// schema version; here it rides the versioned migration). One row per
// limited key with the time its budget is full again: GCRA's
// theoretical arrival time, Unix ms. A row in the past is the same as
// no row.
func migrateV3(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS rate_limits (
		name TEXT PRIMARY KEY,
		tat  INTEGER NOT NULL
	)`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS rate_limits_tat ON rate_limits(tat)`)
	return err
}

// TakeRate takes one request from key's budget (GCRA) at now. Allowed
// when the row's theoretical arrival time (or now for a new key) is at
// most now+tolerance; the taken request pushes it interval further, so
// burst requests go through at once and one more every interval after.
// retryAfterMS (only when not allowed) is when the budget has room
// again, at least 1.
func (s *Store) TakeRate(ctx context.Context, key string, now, interval, tolerance int64) (verdict struct {
	Allowed      bool
	RetryAfterMS int64
}, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return verdict, fmt.Errorf("take rate: %w", err)
	}
	defer tx.Rollback()

	// The conditional update only succeeds within the budget.
	res, err := tx.ExecContext(ctx,
		`UPDATE rate_limits SET tat = MAX(tat, ?) + ?
		 WHERE name = ? AND MAX(tat, ?) <= ?`,
		now, interval, key, now, now+tolerance)
	if err != nil {
		return verdict, fmt.Errorf("take rate: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 1 {
		if err := tx.Commit(); err != nil {
			return verdict, fmt.Errorf("take rate: %w", err)
		}
		verdict.Allowed = true
		return verdict, nil
	}
	// A key not seen before is inserted with its budget partially
	// spent (tat = now + interval).
	res, err = tx.ExecContext(ctx,
		`INSERT INTO rate_limits (name, tat) VALUES (?, ?)`, key, now+interval)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) && isConstraintError(err) {
			// It exists and is over budget.
		} else {
			return verdict, fmt.Errorf("take rate: %w", err)
		}
	} else if n, err := res.RowsAffected(); err == nil && n == 1 {
		if err := tx.Commit(); err != nil {
			return verdict, fmt.Errorf("take rate: %w", err)
		}
		verdict.Allowed = true
		return verdict, nil
	}
	// Over budget: report when the budget has room again.
	var tat sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT tat FROM rate_limits WHERE name = ?`, key).Scan(&tat); err != nil {
		return verdict, fmt.Errorf("take rate: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return verdict, fmt.Errorf("take rate: %w", err)
	}
	verdict.RetryAfterMS = max64(tat.Int64-tolerance-now, 1)
	return verdict, nil
}

// PruneRateLimits deletes rate limit rows whose budget is full again
// (the same as no row). Returns how many.
func (s *Store) PruneRateLimits(ctx context.Context, now int64) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM rate_limits WHERE tat < ?`, now)
	if err != nil {
		return 0, fmt.Errorf("prune rate limits: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, nil
}

// CountIssuingTunnels counts tunnels in the `issuing` state: the
// local-CA equivalent of upstream's pending certificate jobs (see
// limits.Limits.Backlogged).
func (s *Store) CountIssuingTunnels(ctx context.Context) (int64, error) {
	var n int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tunnels WHERE issuing = 1 AND deleted = 0`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count issuing tunnels: %w", err)
	}
	return n, nil
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// isConstraintError reports a SQLite uniqueness/primary-key violation.
func isConstraintError(err error) bool {
	text := err.Error()
	return strings.Contains(text, "UNIQUE constraint failed") ||
		strings.Contains(text, "constraint failed")
}
