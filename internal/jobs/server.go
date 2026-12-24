// The API domain's own certificate: issued through the same jobs,
// renewed 30 days before expiry, and served from memory (upstream
// jobs.rs ServerCertificates).
package jobs

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/springeye/opentunnel-go/internal/cert"
	"github.com/springeye/opentunnel-go/internal/store"
)

// jobKeyPrefix is the meta key holding the pending server job's ID,
// so only one job for the domain runs at a time.
const jobKeyPrefix = "server_job:"

// ServerCertificates issues and renews the API domain's certificate
// through the job runner.
type ServerCertificates struct {
	store    *store.Store
	name     string
	resolver *cert.ServerCertificate
	// directory is the ACME directory URL server jobs are queued
	// against (M12: recorded on the job row).
	directory string

	mu sync.Mutex
	// requested guards Ensure's one-shot start before the loop runs.
	requested bool
	// runner hooks, wired by Runner.SetServerCertificates: nudge
	// wakes the runner loop at once (a forced retry), isRunning
	// reports whether a job attempt is executing in this process.
	nudge     func()
	isRunning func(certificateID string) bool
}

// setRunnerHooks wires the runner's wake-up and running checks.
func (s *ServerCertificates) setRunnerHooks(nudge func(), isRunning func(string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nudge, s.isRunning = nudge, isRunning
}

// NewServerCertificates wires the flow for name.
func NewServerCertificates(st *store.Store, name string, resolver *cert.ServerCertificate) *ServerCertificates {
	return &ServerCertificates{store: st, name: strings.ToLower(name), resolver: resolver}
}

// SetDirectory records the ACME directory URL server certificate jobs
// are queued against (main.go; M12).
func (s *ServerCertificates) SetDirectory(directory string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.directory = directory
}

// Load serves the stored certificate, if any (upstream load).
func (s *ServerCertificates) Load() error {
	stored, err := s.store.ServerCertificate(context.Background(), s.name)
	if err != nil || stored == nil {
		return err
	}
	if stored.Certificate == "" || stored.Chain == "" {
		return nil
	}
	if err := s.resolver.Install(stored.Certificate+"\n"+stored.Chain, stored.PrivateKey); err != nil {
		return err
	}
	slog.Info("serving the stored certificate", "domain", s.name, "expiry", stored.Expiry)
	return nil
}

// Ensure starts issuance when there is no certificate or it is due
// for renewal and no job is pending (upstream ensure).
func (s *ServerCertificates) Ensure() error {
	ctx := context.Background()
	now := nowMS()
	stored, err := s.store.ServerCertificate(ctx, s.name)
	if err != nil {
		return err
	}
	// No record, a record left without a certificate by a failed
	// issuance, or a certificate close to expiry: issue.
	due := stored == nil || stored.Certificate == ""
	if !due && stored.Expiry != "" {
		if expiry, err := time.Parse(time.RFC3339Nano, stored.Expiry); err == nil {
			due = expiry.Add(-certRenewBefore).Before(time.Now())
		}
	}
	if !due {
		return nil
	}
	jobKey := jobKeyPrefix + s.name
	previous, _, err := s.store.GetMeta(ctx, jobKey)
	if err != nil {
		return err
	}
	if previous != "" {
		if pending, err := s.store.JobPending(ctx, previous); err == nil && pending {
			return nil
		}
	}
	if stored == nil {
		keyPEM, csrPEM, err := generateKeyAndCSR(s.name)
		if err != nil {
			return err
		}
		// Another process sharing the database may have stored one
		// first; everyone uses that one.
		if stored, err = s.store.CreateServerCertificate(ctx, s.name, store.ServerCertificate{
			PrivateKey: keyPEM,
			CSR:        csrPEM,
		}, now); err != nil {
			return err
		}
	}
	id := fmt.Sprintf("server_%s", certificateIDSuffix())
	if ok, err := s.store.SwapMeta(ctx, jobKey, previous, id); err != nil {
		return err
	} else if !ok {
		return nil // another process requested it meanwhile
	}
	s.mu.Lock()
	directory := s.directory
	s.mu.Unlock()
	_, err = s.store.AddJob(ctx, store.Job{
		CertificateID: id,
		Kind:          store.JobServer,
		Directory:     directory,
		Identifiers:   []string{s.name},
		CSR:           stored.CSR,
		CreatedAtMS:   now,
	}, now)
	if err != nil {
		return err
	}
	slog.Info("requested a certificate for the API domain", "domain", s.name)
	return nil
}

// RequestRenewal re-enqueues issuance for the API domain now,
// ignoring the renewal window (the admin console's manual reissue,
// the tunnel StartRenewalFor pattern). The stored certificate's
// issued state is cleared — key and CSR are kept, so the reissued
// certificate installs for the same CSR — and Ensure places one
// server job. A pending job waiting out a retry backoff is not a
// rejection: its run_at is reset to now (a forced immediate retry,
// which needs the new order only, since every attempt builds its ACME
// order against the current directory) and the runner is woken. Only
// an attempt executing right now answers "pending". The old
// certificate keeps serving until the job completes: Install runs
// only in installed(), so a reissue never interrupts serving.
// Results: "ok" (a new order was placed), "forced" (the waiting job
// was rescheduled to run immediately), "pending" (an attempt is
// running), or "" with an error.
func (s *ServerCertificates) RequestRenewal() (string, error) {
	ctx := context.Background()
	stored, err := s.store.ServerCertificate(ctx, s.name)
	if err != nil {
		return "", err
	}
	jobKey := jobKeyPrefix + s.name
	previous, _, err := s.store.GetMeta(ctx, jobKey)
	if err != nil {
		return "", err
	}
	if previous != "" {
		if pending, err := s.store.JobPending(ctx, previous); err == nil && pending {
			s.mu.Lock()
			isRunning := s.isRunning
			nudge := s.nudge
			s.mu.Unlock()
			if isRunning != nil && isRunning(previous) {
				return "pending", nil // an attempt is executing; leave it alone
			}
			// Waiting out a retry backoff: force it to run now. The
			// job row carries only the CSR — the order is built fresh
			// against the current directory every attempt — so the
			// reset is safe even right after a CA switch.
			if _, err := s.store.RescheduleJob(ctx, previous, nowMS(), nowMS()); err != nil {
				return "", err
			}
			slog.Info("forced an immediate retry of the pending server job",
				"domain", s.name, "certificate", previous)
			if nudge != nil {
				nudge()
			}
			return "forced", nil
		}
	}
	if stored == nil || stored.Certificate == "" {
		// Nothing issued yet: Ensure already requests issuance.
		if err := s.Ensure(); err != nil {
			return "", err
		}
		return "ok", nil
	}
	if err := s.store.SaveServerCertificate(ctx, s.name, store.ServerCertificate{
		PrivateKey: stored.PrivateKey,
		CSR:        stored.CSR,
	}, nowMS()); err != nil {
		return "", err
	}
	slog.Info("manual reissue requested for the API domain", "domain", s.name)
	if err := s.Ensure(); err != nil {
		return "", err
	}
	return "ok", nil
}

// installed stores the issued certificate and serves it at once, only
// for the CSR the job carried (upstream installed).
func (s *ServerCertificates) installed(job *store.Job, issued *cert.Issued) error {
	ctx := context.Background()
	stored, err := s.store.ServerCertificate(ctx, s.name)
	if err != nil || stored == nil {
		return err
	}
	if stored.CSR != job.CSR {
		return nil
	}
	if err := s.resolver.Install(issued.Certificate+"\n"+issued.Chain, stored.PrivateKey); err != nil {
		return err
	}
	if err := s.store.SaveServerCertificate(ctx, s.name, store.ServerCertificate{
		PrivateKey:  stored.PrivateKey,
		CSR:         stored.CSR,
		Certificate: issued.Certificate,
		Chain:       issued.Chain,
		Expiry:      issued.Expiry.UTC().Format("2006-01-02T15:04:05.000Z"),
	}, nowMS()); err != nil {
		return err
	}
	slog.Info("installed a new certificate for the API domain",
		"domain", s.name, "expiry", issued.Expiry)
	return nil
}

// Run loads, ensures and repeats: hourly once installed (which also
// spaces out retries after a failed issuance), every ten seconds
// until the first certificate exists (upstream run).
func (s *ServerCertificates) Run(ctx context.Context) {
	for {
		if err := s.Load(); err != nil {
			slog.Error("loading the API domain certificate failed", "err", err)
		}
		if err := s.Ensure(); err != nil {
			slog.Error("ensuring the API domain certificate failed", "err", err)
		}
		wait := 10 * time.Second
		if s.resolver.Certificate() != nil {
			wait = time.Hour
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// certRenewBefore is when the server certificate is renewed (the
// tunnel certificates' 30-day window; upstream RENEW_BEFORE_MS).
const certRenewBefore = 30 * 24 * time.Hour

// ForcePendingServerJob resets the API domain's pending server job —
// if one exists and is waiting out a retry backoff — to run
// immediately (the reconfiguration apply's hook: after a CA or
// credential switch the restarted runner must re-attempt at once
// instead of waiting out the old backoff; the job row carries only
// the CSR, every attempt builds its order against the current
// directory). Returns whether a pending job was rescheduled.
func ForcePendingServerJob(st *store.Store, name string, nowMS int64) bool {
	previous, found, err := st.GetMeta(context.Background(), jobKeyPrefix+strings.ToLower(name))
	if err != nil || !found || previous == "" {
		return false
	}
	ok, err := st.RescheduleJob(context.Background(), previous, nowMS, nowMS)
	if err != nil {
		slog.Warn("rescheduling the pending server job failed", "domain", name, "err", err)
		return false
	}
	return ok
}

// certificateIDSuffix is a random version 4 UUID, as upstream
// crypto::uuid (the job ID is "server_" plus one).
func certificateIDSuffix() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "00000000-0000-4000-8000-000000000000"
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
	return string(out)
}

// generateKeyAndCSR makes the API domain's P-256 key and CSR.
func generateKeyAndCSR(name string) (keyPEM, csrPEM string, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return "", "", err
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:  pkix.Name{CommonName: name},
		DNSNames: []string{name},
	}, key)
	if err != nil {
		return "", "", err
	}
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	csrPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER}))
	return keyPEM, csrPEM, nil
}
