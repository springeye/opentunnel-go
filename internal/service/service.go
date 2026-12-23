// Package service implements what one tunnel's Durable Object did in
// the upstream Worker: create, look up, delete and bind certificates,
// over the store (crates/opentunnel-server/src/service.rs).
package service

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/springeye/opentunnel-go/internal/bridge"
	"github.com/springeye/opentunnel-go/internal/limits"
	"github.com/springeye/opentunnel-go/internal/store"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

// Service errors mirroring upstream Bind/Lookup semantics.
var (
	ErrNotFound      = errors.New("tunnel not found")
	ErrUnauthorized  = errors.New("invalid bearer token")
	ErrNoCertificate = errors.New("certificate not found")
)

// IssuanceRateLimitedError reports the tunnel asked for too many new
// certificates lately (upstream Bind::RateLimited; the HTTP layer
// answers 429 with Retry-After).
type IssuanceRateLimitedError struct{ RetryAfterMS int64 }

func (e *IssuanceRateLimitedError) Error() string {
	return "Too many new certificates requested for this tunnel"
}

// BacklogError reports a full issuance queue (upstream Bind::Backlogged;
// answered 503 with Retry-After).
type BacklogError struct{}

func (e *BacklogError) Error() string { return "certificate issuance is busy; try again later" }

// InvalidRequestError reports a CSR that does not parse.
type InvalidRequestError struct{ Message string }

func (e *InvalidRequestError) Error() string { return e.Message }

// InvalidHostnameError reports a CSR whose names do not match the
// tunnel's hostname.
type InvalidHostnameError struct {
	Provided string
	Expected string
}

func (e *InvalidHostnameError) Error() string {
	return "CSR hostname does not match tunnel hostname"
}

// InProgressError reports a certificate issuance already running for
// the tunnel.
type InProgressError struct{}

func (e *InProgressError) Error() string {
	return "Certificate issuance is already in progress"
}

// HostnameUnavailableError reports a created ID already taken by a
// live tunnel (practically never with random slugs).
type HostnameUnavailableError struct{ Name string }

func (e *HostnameUnavailableError) Error() string {
	return "Hostname is unavailable"
}

// iso formats a time exactly as upstream clock::iso: RFC 3339 with
// millisecond precision and a Z suffix.
func iso(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// Created is the POST /api/tunnel response: the tunnel and its token.
// The token is shown only this once; only its hash is stored.
type Created struct {
	Info  tunnel.TunnelInfo
	Token string
}

// Service is the tunnel service.
type Service struct {
	store   *store.Store
	domain  string
	bridges *bridge.Manager
	issuer  Issuer
	limits  *limits.Limits
	// jobQueue, when set, replaces the in-process local-CA order
	// with durable jobs (the ISSUER=acme path).
	jobQueue QueueFunc
}

// SetBridges wires the bridge manager: DELETE closes the tunnel's
// live bridges (upstream delete: close 1000 "deleted"), an M1 leftover.
func (s *Service) SetBridges(m *bridge.Manager) { s.bridges = m }

// SetLimits wires the rate limits: binding a new CSR takes from the
// tunnel's issuance budget and the backlog (M4).
func (s *Service) SetLimits(l *limits.Limits) { s.limits = l }

// NewService creates a service over store, issuing hostnames under
// domain (lowercased, as upstream does).
func NewService(st *store.Store, domain string) *Service {
	return &Service{store: st, domain: lowerASCII(domain)}
}

// Create makes a tunnel with a random ID and token.
func (s *Service) Create(ctx context.Context) (*Created, error) {
	id, err := tunnel.Slug()
	if err != nil {
		return nil, err
	}
	token, err := tunnel.Token()
	if err != nil {
		return nil, err
	}
	rec := &tunnel.StoredTunnel{
		Version:   1,
		ID:        id,
		Hostname:  tunnel.HostnameFor(id, s.domain),
		State:     tunnel.StateOffline,
		TokenHash: tunnel.HashToken(token),
		CreatedAt: iso(time.Now()),
	}
	if _, err := s.store.SaveTunnel(ctx, rec, 0); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, &HostnameUnavailableError{Name: id}
		}
		return nil, err
	}
	return &Created{Info: view(rec), Token: token}, nil
}

// Info returns a tunnel's view after checking the bearer token.
// Live bridges are the truth for state (upstream service.rs view);
// the stored state can be stale after a restart or an import.
func (s *Service) Info(ctx context.Context, id, token string) (tunnel.TunnelInfo, error) {
	rec, _, err := s.loadLive(ctx, id, token)
	if err != nil {
		return tunnel.TunnelInfo{}, err
	}
	info := view(rec)
	if s.bridges != nil {
		if s.bridges.HasAttached(id) {
			info.State = tunnel.StateOnline
		} else {
			info.State = tunnel.StateOffline
		}
	}
	return info, nil
}

// Certificate returns a tunnel's certificate info after checking the
// bearer token. ErrNoCertificate when none is bound yet.
func (s *Service) Certificate(ctx context.Context, id, token string) (tunnel.CertificateInfo, error) {
	rec, _, err := s.loadLive(ctx, id, token)
	if err != nil {
		return tunnel.CertificateInfo{}, err
	}
	if rec.Certificate == nil {
		return tunnel.CertificateInfo{}, ErrNoCertificate
	}
	return *rec.Certificate, nil
}

// Remove soft-deletes a tunnel after checking the bearer token.
// The compare-and-set loop rides out races with the attach
// bookkeeping (recordConnected) and issuance.
func (s *Service) Remove(ctx context.Context, id, token string) error {
	if _, _, err := s.loadLive(ctx, id, token); err != nil {
		return err
	}
	return s.remove(ctx, id)
}

// RemoveAdmin soft-deletes a tunnel without a bearer token: the admin
// console is authenticated by its own session (M7). Same close-the-
// bridges semantics as Remove.
func (s *Service) RemoveAdmin(ctx context.Context, id string) error {
	if _, _, err := s.loadLiveAny(ctx, id); err != nil {
		return err
	}
	return s.remove(ctx, id)
}

// remove marks the record deleted and closes the tunnel's live
// bridges (upstream delete).
func (s *Service) remove(ctx context.Context, id string) error {
	deleted := iso(time.Now())
	err := s.mutate(ctx, id, func(rec *tunnel.StoredTunnel) (bool, error) {
		if rec.IsDeleted() {
			return false, nil
		}
		rec.State = tunnel.StateOffline
		rec.DeletedAt = deleted
		return true, nil
	})
	if err != nil {
		if err == ErrNotFound {
			return ErrNotFound
		}
		return err
	}
	// Close the tunnel's live bridges and release their routes
	// (upstream delete: finish_channels + close 1000 "deleted").
	if s.bridges != nil {
		s.bridges.CloseTunnel(id)
	}
	return nil
}

// BindCertificate binds a CSR to a tunnel: validates, then stores the
// certificate in the `issuing` state. Real issuance (state -> ready)
// is the local CA's job in M3; M1 stops here, as the task scopes.
// Binding the CSR the tunnel already has answers with its current
// certificate, so an interrupted provision can resume.
func (s *Service) BindCertificate(ctx context.Context, id, token, csr string) (tunnel.CertificateInfo, error) {
	rec, revision, err := s.loadLive(ctx, id, token)
	if err != nil {
		return tunnel.CertificateInfo{}, err
	}
	request := tunnel.ParseCSR(csr)
	if request == nil {
		return tunnel.CertificateInfo{}, &InvalidRequestError{Message: "Failed to parse CSR"}
	}
	if !tunnel.EqualFoldASCII(request.Hostname, rec.Hostname) {
		return tunnel.CertificateInfo{}, &InvalidHostnameError{
			Provided: request.Hostname, Expected: rec.Hostname,
		}
	}
	wildcard := "*." + rec.Hostname
	for _, identifier := range request.Identifiers {
		if !tunnel.EqualFoldASCII(identifier, rec.Hostname) && !tunnel.EqualFoldASCII(identifier, wildcard) {
			return tunnel.CertificateInfo{}, &InvalidHostnameError{
				Provided: joinASCII(request.Identifiers, ","),
				Expected: rec.Hostname + "," + wildcard,
			}
		}
	}
	if rec.Certificate != nil && rec.CertificateCSR == csr {
		// A resumed provision: the same CSR answers with its current
		// certificate. One still stuck in `issuing` (e.g. after a
		// restart) gets its issuance resumed.
		if (s.issuer != nil || s.jobQueue != nil) && rec.Certificate.State.Type == tunnel.CertStateIssuing {
			s.issueFor(ctx, id)
		}
		return *rec.Certificate, nil
	}
	if rec.Certificate != nil &&
		(rec.Certificate.State.Type == tunnel.CertStateIssuing || rec.Certificate.State.Type == tunnel.CertStateChallenge) {
		return tunnel.CertificateInfo{}, &InProgressError{}
	}
	// A new certificate costs an issuance on the shared CA, so it is
	// limited (upstream service.rs bind: the limits sit on the
	// new-certificate path only; a resumed provision above passes).
	if s.limits != nil {
		if s.limits.Backlogged(ctx) {
			return tunnel.CertificateInfo{}, &BacklogError{}
		}
		verdict, err := s.limits.Issuance(ctx, id)
		if err != nil {
			return tunnel.CertificateInfo{}, err
		}
		if !verdict.Allowed {
			return tunnel.CertificateInfo{}, &IssuanceRateLimitedError{RetryAfterMS: verdict.RetryAfterMS}
		}
	}
	certificateID, err := newCertificateID()
	if err != nil {
		return tunnel.CertificateInfo{}, err
	}
	info := tunnel.CertificateInfo{ID: certificateID, State: tunnel.CertificateState{Type: tunnel.CertStateIssuing}}
	rec.CertificateID = certificateID
	rec.Certificate = &info
	rec.CertificateCSR = csr
	rec.CertificateIdentifiers = request.Identifiers
	rec.CertificateStartedAt = iso(time.Now())
	rec.Renewal = nil
	if _, err := s.store.SaveTunnel(ctx, rec, revision); err != nil {
		return tunnel.CertificateInfo{}, err
	}
	// M3: the local CA turns `issuing` into `ready` right after the
	// bind (upstream enqueues an issuance job; the local path orders
	// in-process, see issue.go for the deviation).
	if s.issuer != nil || s.jobQueue != nil {
		s.issueFor(ctx, id)
	}
	return info, nil
}

// loadLive reads a live (non-deleted) tunnel and checks its token.
func (s *Service) loadLive(ctx context.Context, id, token string) (*tunnel.StoredTunnel, uint64, error) {
	loaded, found, err := s.store.LoadTunnel(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	rec := loaded.Record
	if !found || rec.IsDeleted() {
		return nil, 0, ErrNotFound
	}
	if !tunnel.TokenMatches(token, rec.TokenHash) {
		return nil, 0, ErrUnauthorized
	}
	return rec, loaded.Revision, nil
}

// loadLiveAny loads a live tunnel without checking a token, for
// server-internal work (issuance, renewals, attach bookkeeping).
func (s *Service) loadLiveAny(ctx context.Context, id string) (*tunnel.StoredTunnel, uint64, error) {
	loaded, found, err := s.store.LoadTunnel(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	if !found || loaded.Record.IsDeleted() {
		return nil, 0, ErrNotFound
	}
	return loaded.Record, loaded.Revision, nil
}

// view is the API's TunnelInfo for a record. Info() overrides the
// state from live bridges when a bridge manager is wired; without
// one, the stored state stands.
func view(rec *tunnel.StoredTunnel) tunnel.TunnelInfo {
	info := tunnel.TunnelInfo{
		ID:       rec.ID,
		Hostname: rec.Hostname,
		State:    rec.State,
	}
	if rec.CertificateID != "" {
		info.CertificateID = rec.CertificateID
	}
	return info
}

// newCertificateID is `cert_` plus a random version 4 UUID, as
// upstream crypto::uuid.
func newCertificateID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	const hexDigits = "0123456789abcdef"
	out := make([]byte, 0, 36)
	for i, v := range b {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out = append(out, '-')
		}
		out = append(out, hexDigits[v>>4], hexDigits[v&0x0f])
	}
	return "cert_" + string(out), nil
}

// joinASCII joins parts with sep, for upstream-style error fields.
func joinASCII(parts []string, sep string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += sep
		}
		out += p
	}
	return out
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
