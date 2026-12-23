// ACME wiring on the service side: when the issuer is the ACME path,
// binds and renewals enqueue durable jobs instead of issuing
// in-process (upstream service.rs ensure_issuance), and the job
// runner records outcomes through these helpers (upstream
// update_certificate / wants_certificate).
package service

import (
	"context"
	"fmt"
	"time"

	"github.com/springeye/opentunnel-go/internal/cert"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

// persistFailed mirrors upstream's PERSIST_FAILED marker: the job
// abandon path recognizes it.
const persistFailed = "Failed to persist certificate state: tunnel or certificate not found"

// PersistFailedMessage is persistFailed for the job runner's abandon
// check.
const PersistFailedMessage = persistFailed

// QueueFunc enqueues one issuance job (a bind's first issuance, a
// renewal, or the server's own). certificateID is unique per job.
type QueueFunc func(ctx context.Context, tunnelID, certificateID, kind string, identifiers []string, csr string) error

// SetJobQueue wires the durable job queue. When set, issue.go's
// in-process local-CA order is replaced by an enqueued job (upstream
// service.rs ensure_issuance).
func (s *Service) SetJobQueue(q QueueFunc) { s.jobQueue = q }

// enqueue queues the record's current certificate's job unless one
// exists (AddJob's insert-if-absent does the "unless").
func (s *Service) enqueue(ctx context.Context, tunnelID, certificateID, kind string, identifiers []string, csr string) error {
	if s.jobQueue == nil {
		return fmt.Errorf("no job queue is wired")
	}
	return s.jobQueue(ctx, tunnelID, certificateID, kind, identifiers, csr)
}

// WantsCertificate reports whether tunnelID still waits for
// certificateID: it is the tunnel's current certificate while it
// issues, or its renewal in flight (upstream wants_certificate).
func (s *Service) WantsCertificate(ctx context.Context, tunnelID, certificateID string) (bool, error) {
	rec, _, err := s.loadLiveAny(ctx, tunnelID)
	if err == ErrNotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if rec.CertificateID == certificateID && rec.Certificate != nil {
		switch rec.Certificate.State.Type {
		case tunnel.CertStateIssuing, tunnel.CertStateChallenge:
			return true, nil
		}
	}
	return rec.Renewal != nil && rec.Renewal.CertificateID == certificateID, nil
}

// SetChallenge shows the DNS-01 challenge while issuance waits for
// DNS, first issuance only (upstream update_certificate's Challenge
// variant). False when nobody wants the certificate any more.
func (s *Service) SetChallenge(ctx context.Context, tunnelID, certificateID, token, key string) (bool, error) {
	err := s.mutate(ctx, tunnelID, func(r *tunnel.StoredTunnel) (bool, error) {
		if r.CertificateID != certificateID || r.Certificate == nil ||
			r.Certificate.State.Type != tunnel.CertStateIssuing {
			return false, nil
		}
		r.Certificate.State = tunnel.CertificateState{
			Type:  tunnel.CertStateChallenge,
			Token: token,
			Key:   key,
		}
		return true, nil
	})
	if err == ErrNotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Confirm it still stands (a concurrent rebind may have replaced
	// it after the mutate's compare-and-set won).
	rec, _, err := s.loadLiveAny(ctx, tunnelID)
	if err != nil {
		return false, nil
	}
	wanted := rec.CertificateID == certificateID &&
		rec.Certificate != nil && rec.Certificate.State.Type == tunnel.CertStateChallenge
	if !wanted {
		return false, nil
	}
	return true, nil
}

func (s *Service) FailOrder(ctx context.Context, tunnelID, certificateID string, renewal bool, cause error) error {
	return s.failOrder(ctx, tunnelID, certificateID, renewal, cause)
}

// CommitIssued records an issued certificate: a first issuance turns
// the `issuing` state ready; a renewal swaps the certificate and drops
// the renewal marker. Returns false when the order was superseded
// (rebind or delete meanwhile) — upstream update_certificate's Ready
// variant. The caller schedules the next renewal alarm.
func (s *Service) CommitIssued(ctx context.Context, tunnelID, certificateID string, issued *cert.Issued, renewal bool) (bool, error) {
	info := tunnel.CertificateInfo{
		ID: certificateID,
		State: tunnel.CertificateState{
			Type:        tunnel.CertStateReady,
			Certificate: issued.Certificate,
			Chain:       issued.Chain,
			Expiry:      iso(issued.Expiry),
		},
	}
	var swapped bool
	err := s.mutate(ctx, tunnelID, func(r *tunnel.StoredTunnel) (bool, error) {
		if renewal {
			// The order wins only if it is still the renewal in
			// flight; GET kept serving the old certificate until now.
			if r.Renewal == nil || r.Renewal.CertificateID != certificateID {
				return false, nil
			}
			r.Renewal = nil
			r.CertificateID = certificateID
			r.Certificate = &info
			swapped = true
			return true, nil
		}
		if r.CertificateID != certificateID || r.Certificate == nil ||
			r.Certificate.State.Type != tunnel.CertStateIssuing &&
				r.Certificate.State.Type != tunnel.CertStateChallenge {
			return false, nil
		}
		r.Certificate = &info
		swapped = true
		return true, nil
	})
	if err != nil {
		if err == ErrNotFound {
			return false, nil
		}
		return false, err
	}
	return swapped, nil
}

// ScheduleRenewal sets the next renewal alarm for the tunnel's ready
// certificate (upstream schedule_renewal).
func (s *Service) ScheduleRenewal(ctx context.Context, tunnelID string) error {
	rec, _, err := s.loadLiveAny(ctx, tunnelID)
	if err != nil || rec.ReadyExpiry() == "" {
		return err
	}
	at, parseErr := time.Parse(isoLayout, rec.ReadyExpiry())
	if parseErr != nil {
		return nil
	}
	due := renewAt(tunnelID, at)
	if min := time.Now().Add(time.Minute); due.Before(min) {
		due = min
	}
	return s.store.SetAlarm(ctx, tunnelID, due.UnixMilli())
}

// SetLastConnectedForTest records a connection time (tests drive the
// renewal alarm, which renews only active tunnels).
func (s *Service) SetLastConnectedForTest(ctx context.Context, id string, at time.Time) error {
	return s.mutate(ctx, id, func(r *tunnel.StoredTunnel) (bool, error) {
		r.LastConnectedAt = iso(at)
		return true, nil
	})
}

// StartRenewalFor begins renewing with the stored CSR from outside
// the service (the job runner's reconcile), unless one already runs
// (upstream start_renewal). Returns whether a renewal was started.
func (s *Service) StartRenewalFor(ctx context.Context, tunnelID string) (bool, error) {
	rec, _, err := s.loadLiveAny(ctx, tunnelID)
	if err != nil {
		if err == ErrNotFound {
			return false, nil
		}
		return false, err
	}
	if err := s.startRenewal(ctx, rec); err != nil {
		return false, err
	}
	return true, nil
}

// IssuingTunnels lists live tunnels whose certificate is still being
// issued, for the orphan reconcile (upstream resume_orphaned_issuance
// reads the issuing index).
func (s *Service) IssuingTunnels(ctx context.Context) ([]*tunnel.StoredTunnel, error) {
	ids, err := s.store.IssuingTunnelIDs(ctx)
	if err != nil {
		return nil, err
	}
	var records []*tunnel.StoredTunnel
	for _, id := range ids {
		rec, _, err := s.loadLiveAny(ctx, id)
		if err != nil {
			continue
		}
		records = append(records, rec)
	}
	return records, nil
}
