// Certificate issuance to ready and renewals for ISSUER=local,
// following the protocol.md Renewal section. Upstream drives this
// through its jobs table (built for ACME with challenge records,
// leases and concurrency slots); the local path signs in-process in
// milliseconds, so a plain scan of tunnels.alarm_at plus attach-time
// checks replace the job runner — a deliberate, commented deviation.
package service

import (
	"context"
	"fmt"
	"hash/fnv"
	"log/slog"
	"time"

	"github.com/springeye/opentunnel-go/internal/cert"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

// Renewal timing, upstream service.rs constants.
const (
	// RenewBefore: renew this long before the current certificate
	// expires (upstream RENEW_BEFORE_MS).
	RenewBefore = 30 * 24 * time.Hour
	// RenewalSpread: renewals are spread over this long after
	// RenewBefore by a stable per-ID offset (RENEWAL_SPREAD_MS).
	RenewalSpread = 24 * time.Hour
	// ActiveWindow: tunnels with no connection in this window are not
	// renewed and expire (ACTIVE_WINDOW_MS = 90 days).
	ActiveWindow = 90 * 24 * time.Hour
	// RenewalRetry: when a renewal fails, retry this much later
	// (RENEWAL_RETRY_MS).
	RenewalRetry = time.Hour
	// RenewalStale: a renewal still running after this long is treated
	// as lost and restarted (RENEWAL_STALE_MS).
	RenewalStale = 24 * time.Hour
	// ScanInterval: how often the renewal scan looks for due alarms.
	// (Upstream's job runner ticks far more often; local orders are
	// quick, so thirty seconds is plenty.)
	ScanInterval = 30 * time.Second
)

// Issuer signs a stored CSR for DNS identifiers (cert.LocalCa here;
// upstream Issuer::issue without the ACME challenge path).
type Issuer interface {
	Issue(identifiers []string, csr string) (*cert.Issued, error)
}

// SetIssuer wires the certificate issuer: binding a CSR then issues
// to ready in the background. Without an issuer, records stay
// `issuing` (the M1 behavior kept for tests).
func (s *Service) SetIssuer(issuer Issuer) { s.issuer = issuer }

// StartRenewalScan runs the renewal alarm scanner until ctx ends.
func (s *Service) StartRenewalScan(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(ScanInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := s.CheckDueRenewals(ctx); err != nil {
					slog.Error("renewal alarms failed", "err", err)
				}
			}
		}
	}()
}

// CheckDueRenewals fires due renewal alarms once (upstream jobs.rs
// fire_alarms, simplified: local orders need no lease or slots).
// Returns how many fired.
func (s *Service) CheckDueRenewals(ctx context.Context) (int, error) {
	ids, err := s.store.DueAlarms(ctx, time.Now().UnixMilli(), 100)
	if err != nil {
		return 0, err
	}
	fired := 0
	for _, id := range ids {
		if err := s.fireAlarm(ctx, id); err != nil {
			slog.Error("renewal alarm failed", "tunnel", id, "err", err)
			// Upstream retries the failed alarm an hour later too.
			_ = s.store.SetAlarm(ctx, id, time.Now().Add(RenewalRetry).UnixMilli())
			continue
		}
		fired++
	}
	return fired, nil
}

// fireAlarm handles one due alarm: renew when the tunnel is active,
// otherwise leave the certificate to expire (protocol.md Renewal).
func (s *Service) fireAlarm(ctx context.Context, id string) error {
	rec, _, err := s.loadLiveAny(ctx, id)
	if err != nil {
		if err == ErrNotFound {
			return nil // deleted: nothing to renew
		}
		return err
	}
	if !s.recentlyConnected(rec, time.Now()) {
		// Not renewed: clear the alarm so it does not fire again.
		return s.store.SetAlarm(ctx, id, 0)
	}
	return s.startRenewal(ctx, rec)
}

// recentlyConnected reports whether a client connected in the last
// ActiveWindow (90 days), upstream's renewal condition.
func (s *Service) recentlyConnected(rec *tunnel.StoredTunnel, now time.Time) bool {
	if rec.LastConnectedAt == "" {
		return false
	}
	at, err := time.Parse(isoLayout, rec.LastConnectedAt)
	if err != nil {
		return false
	}
	return now.Sub(at) < ActiveWindow
}

// AfterAttach is the renewal check of an attach (upstream
// after_attach's on_attached; the lastConnectedAt bookkeeping lives
// with the bridge manager). A certificate within 30 days of expiry —
// or already expired — starts a renewal immediately.
func (s *Service) AfterAttach(ctx context.Context, id string) {
	rec, _, err := s.loadLiveAny(ctx, id)
	if err != nil || rec.Issuing() {
		return
	}
	expiry := rec.ReadyExpiry()
	if expiry == "" {
		return
	}
	at, err := time.Parse(isoLayout, expiry)
	if err != nil || time.Until(at) > RenewBefore {
		return
	}
	if err := s.startRenewal(ctx, rec); err != nil {
		slog.Warn("renewal check on attach failed", "tunnel", id, "err", err)
	}
}

// startRenewal begins renewing with the stored CSR (the key never
// changes), marking the record with a Renewal. During the renewal GET
// keeps returning the current certificate.
func (s *Service) startRenewal(ctx context.Context, rec *tunnel.StoredTunnel) error {
	id := rec.ID
	csr := rec.CertificateCSR
	identifiers := rec.Identifiers()
	if csr == "" {
		return fmt.Errorf("no stored CSR to renew with")
	}
	certificateID, err := newCertificateID()
	if err != nil {
		return err
	}
	started := iso(time.Now())
	err = s.mutate(ctx, id, func(r *tunnel.StoredTunnel) (bool, error) {
		if r.Issuing() {
			// A first issuance already runs; it finishes first.
			return false, nil
		}
		if r.Renewal != nil {
			// A renewal already runs; the alarm scan re-checks later.
			// In the queued mode a renewal left over from a lost job
			// is restarted once it is stale (upstream alarm's
			// staleness check).
			if s.jobQueue == nil {
				return false, nil
			}
			if started, perr := time.Parse(isoLayout, r.Renewal.StartedAt); perr == nil &&
				time.Since(started) < RenewalStale {
				return false, nil
			}
		}
		if r.ReadyExpiry() == "" {
			return false, nil
		}
		r.Renewal = &tunnel.Renewal{CertificateID: certificateID, StartedAt: started}
		return true, nil
	})
	if err != nil {
		return err
	}
	if s.jobQueue != nil {
		// The durable job does the order (upstream ensure_issuance);
		// this alarm is the watchdog that restarts a renewal lost
		// mid-flight (upstream start_renewal's stale alarm).
		if err := s.enqueue(ctx, id, certificateID, "renew", identifiers, csr); err != nil {
			return err
		}
		_ = s.store.SetAlarm(ctx, id, time.Now().Add(RenewalStale+time.Minute).UnixMilli())
		return nil
	}
	go s.issue(context.WithoutCancel(ctx), id, certificateID, identifiers, csr, true)
	return nil
}

// issueFor runs the issuance started by a bind (upstream the job the
// API enqueues). The record answers issuing until the order ends.
func (s *Service) issueFor(ctx context.Context, id string) {
	rec, _, err := s.loadLiveAny(ctx, id)
	if err != nil || rec.Certificate == nil {
		return
	}
	if rec.Certificate.State.Type != tunnel.CertStateIssuing {
		return
	}
	if s.jobQueue != nil {
		// The bind HTTP handler answers 202 and returns; the durable
		// job carries the order from here (upstream the bind's job).
		if err := s.enqueue(ctx, id, rec.CertificateID, "issue", rec.Identifiers(), rec.CertificateCSR); err != nil {
			slog.Error("queueing the issuance job failed", "tunnel", id, "err", err)
		}
		return
	}
	// The bind HTTP handler has returned (answering 202) and its request
	// context is gone; the issuance must not observe that cancellation.
	go s.issue(context.WithoutCancel(ctx), id, rec.CertificateID, rec.Identifiers(), rec.CertificateCSR, false)
}

// issue runs one certificate order and commits its outcome, whether
// it was a first issuance or a renewal. If the record meanwhile moved
// on (rebind, delete), the order is dropped.
func (s *Service) issue(ctx context.Context, id, certificateID string, identifiers []string, csr string, renewal bool) {
	issued, err := s.issuer.Issue(identifiers, csr)
	if err != nil {
		slog.Warn("certificate issuance failed", "tunnel", id, "err", err)
		s.failOrder(ctx, id, certificateID, renewal, err)
		return
	}
	swapped, err := s.CommitIssued(ctx, id, certificateID, issued, renewal)
	if err != nil {
		slog.Error("committing the issued certificate failed", "tunnel", id, "err", err)
		return
	}
	if !swapped {
		return // superseded
	}
	// Schedule the next renewal at the new certificate's expiry.
	// Upstream also floors the alarm at "now" (service.rs
	// renew_at.max(now + MINUTE_MS)) so a short validity can never
	// spin the renewal loop.
	if err := s.ScheduleRenewal(ctx, id); err != nil {
		slog.Error("setting the renewal alarm failed", "tunnel", id, "err", err)
	}
}

// failOrder ends a failed order: a first issuance marks the
// certificate failed; a failed renewal drops the renewal and retries
// an hour later (upstream set_alarm(RENEWAL_RETRY_MS)).
func (s *Service) failOrder(ctx context.Context, id, certificateID string, renewal bool, cause error) error {
	err := s.mutate(ctx, id, func(r *tunnel.StoredTunnel) (bool, error) {
		if renewal {
			if r.Renewal == nil || r.Renewal.CertificateID != certificateID {
				return false, nil
			}
			r.Renewal = nil
			return true, nil
		}
		if r.CertificateID != certificateID || r.Certificate == nil ||
			r.Certificate.State.Type != tunnel.CertStateIssuing &&
				r.Certificate.State.Type != tunnel.CertStateChallenge {
			return false, nil
		}
		r.Certificate.State = tunnel.CertificateState{
			Type:   tunnel.CertStateFailed,
			Reason: cause.Error(),
		}
		return true, nil
	})
	if err == ErrNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if renewal {
		_ = s.store.SetAlarm(ctx, id, time.Now().Add(RenewalRetry).UnixMilli())
	}
	return nil
}

// mutate applies fn to the record with a compare-and-set retry loop:
// another writer (the API, an attach) may save between read and
// write, and each attempt re-reads.
func (s *Service) mutate(ctx context.Context, id string, fn func(r *tunnel.StoredTunnel) (bool, error)) error {
	for attempt := 0; attempt < 5; attempt++ {
		loaded, found, err := s.store.LoadTunnel(ctx, id)
		if err != nil || !found {
			return err
		}
		rec := loaded.Record
		if rec.IsDeleted() {
			return ErrNotFound
		}
		changed, err := fn(rec)
		if err != nil || !changed {
			return err
		}
		if _, err := s.store.SaveTunnel(ctx, rec, loaded.Revision); err == nil {
			return nil
		}
	}
	return fmt.Errorf("record for %s kept changing", id)
}

// renewAt is when the renewal of a certificate expiring at expiry is
// due: RenewBefore before it, plus a stable offset within
// RenewalSpread from the tunnel's ID (upstream service.rs renew_at).
func renewAt(id string, expiry time.Time) time.Time {
	h := fnv.New32a()
	h.Write([]byte(id))
	offset := time.Duration(h.Sum32()%uint32(RenewalSpread/time.Millisecond)) * time.Millisecond
	return expiry.Add(-RenewBefore).Add(offset)
}

// isoLayout is the record timestamp format (see iso).
const isoLayout = "2006-01-02T15:04:05.000Z"

// SetAlarmForTest moves a tunnel's renewal alarm (used by tests to
// make a renewal due immediately).
func (s *Service) SetAlarmForTest(ctx context.Context, id string, at time.Time) error {
	return s.store.SetAlarm(ctx, id, at.UnixMilli())
}

// DueAlarmIDsForTest lists tunnels with due alarms.
func (s *Service) DueAlarmIDsForTest(ctx context.Context) ([]string, error) {
	return s.store.DueAlarms(ctx, time.Now().UnixMilli(), 100)
}

// RecordForTest loads a tunnel's stored record (tests inspect
// lastConnectedAt bookkeeping).
func (s *Service) RecordForTest(ctx context.Context, id string) (*tunnel.StoredTunnel, uint64, error) {
	return s.loadLiveAny(ctx, id)
}
