// The API domain's own certificate, stored so a restarted server (or
// a future second instance) serves and renews the same certificate
// (upstream store.rs server_certificates).
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ServerCertificate is the API domain's key, CSR and issued
// certificate.
type ServerCertificate struct {
	PrivateKey  string
	CSR         string
	Certificate string
	Chain       string
	Expiry      string
}

// ServerCertificate reads the stored certificate for name; nil when
// none is stored (upstream server_certificate).
func (s *Store) ServerCertificate(ctx context.Context, name string) (*ServerCertificate, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT private_key, csr, certificate, chain, expiry FROM server_certificates WHERE name = ?`, name)
	var stored ServerCertificate
	var certificate, chain, expiry sql.NullString
	err := row.Scan(&stored.PrivateKey, &stored.CSR, &certificate, &chain, &expiry)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("server certificate %s: %w", name, err)
	}
	stored.Certificate = certificate.String
	stored.Chain = chain.String
	stored.Expiry = expiry.String
	return &stored, nil
}

// CreateServerCertificate stores the first key and CSR for name
// unless another process already did, and returns what is stored
// (upstream create_server_certificate).
func (s *Store) CreateServerCertificate(ctx context.Context, name string, stored ServerCertificate, nowMS int64) (*ServerCertificate, error) {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO server_certificates (name, private_key, csr, certificate, chain, expiry, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		name, stored.PrivateKey, stored.CSR, nullable(stored.Certificate), nullable(stored.Chain),
		nullable(stored.Expiry), nowMS)
	if err != nil && !isUniqueViolation(err) {
		return nil, fmt.Errorf("create server certificate %s: %w", name, err)
	}
	result, err := s.ServerCertificate(ctx, name)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, fmt.Errorf("the server certificate disappeared")
	}
	return result, nil
}

// SaveServerCertificate stores an issued certificate, only for the
// CSR it was issued for (upstream save_server_certificate).
func (s *Store) SaveServerCertificate(ctx context.Context, name string, stored ServerCertificate, nowMS int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE server_certificates SET certificate = ?, chain = ?, expiry = ?, updated_at = ?
		 WHERE name = ? AND csr = ?`,
		nullable(stored.Certificate), nullable(stored.Chain), nullable(stored.Expiry), nowMS, name, stored.CSR)
	if err != nil {
		return fmt.Errorf("save server certificate %s: %w", name, err)
	}
	return nil
}

// SwapMeta sets key to value only if it is still expected (empty:
// absent), the compare-and-set the server job request uses; false
// when someone else changed it first (upstream swap_meta).
func (s *Store) SwapMeta(ctx context.Context, key, expected, value string) (bool, error) {
	if expected == "" {
		result, err := s.db.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES (?, ?)`, key, value)
		if err != nil {
			if isUniqueViolation(err) {
				return false, nil
			}
			return false, fmt.Errorf("swap meta %s: %w", key, err)
		}
		affected, err := result.RowsAffected()
		return err == nil && affected == 1, err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE meta SET value = ? WHERE key = ? AND value = ?`, value, key, expected)
	if err != nil {
		return false, fmt.Errorf("swap meta %s: %w", key, err)
	}
	affected, err := result.RowsAffected()
	return err == nil && affected == 1, err
}
