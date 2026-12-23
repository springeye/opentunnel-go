// Meta key/value storage and per-tunnel renewal alarms, matching the
// upstream store's meta table and set_alarm / due-alarm queries
// (crates/opentunnel-server/src/store.rs).
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// GetMeta reads a meta value; found is false when unset.
func (s *Store) GetMeta(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("load meta %s: %w", key, err)
	}
	return value, true, nil
}

// SetMeta writes a meta value, inserting or replacing.
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO meta (key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("save meta %s: %w", key, err)
	}
	return nil
}

// SetAlarm stores a tunnel's renewal alarm (Unix ms). A non-positive
// time clears the alarm, as upstream set_alarm(id, None) does.
func (s *Store) SetAlarm(ctx context.Context, id string, atMS int64) error {
	var at any
	if atMS > 0 {
		at = atMS
	}
	_, err := s.db.ExecContext(ctx, `UPDATE tunnels SET alarm_at = ? WHERE id = ?`, at, id)
	if err != nil {
		return fmt.Errorf("set alarm for %s: %w", id, err)
	}
	return nil
}

// DueAlarms returns the IDs of up to limit tunnels whose alarm is due
// at or before nowMS (upstream store.rs due_alarms / fire_alarms scan).
func (s *Store) DueAlarms(ctx context.Context, nowMS int64, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id FROM tunnels WHERE alarm_at IS NOT NULL AND alarm_at <= ? LIMIT ?`,
		nowMS, limit)
	if err != nil {
		return nil, fmt.Errorf("scan due alarms: %w", err)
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
