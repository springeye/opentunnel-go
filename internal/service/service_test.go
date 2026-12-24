package service

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/cert"
	"github.com/springeye/opentunnel-go/internal/store"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

func newTestService(t *testing.T) (*Service, func()) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	return NewService(st, "opentunnel.test"), func() { st.Close() }
}

// csrFor builds a PKCS#10 CSR as the official clients do: ECDSA P-256,
// ECDSA-SHA256, CN=<hostname>, SANs <hostname> and *.<hostname> (PEM).
func csrFor(t *testing.T, hostname string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:            pkix.Name{CommonName: hostname},
		DNSNames:           []string{hostname, "*." + hostname},
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}, key)
	if err != nil {
		t.Fatalf("create CSR: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

func TestCreateShape(t *testing.T) {
	svc, closeStore := newTestService(t)
	defer closeStore()
	created, err := svc.Create(context.Background())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !tunnel.ValidTunnelID(created.Info.ID) {
		t.Errorf("id %q is not a valid tunnel ID", created.Info.ID)
	}
	if created.Info.Hostname != created.Info.ID+".opentunnel.test" {
		t.Errorf("hostname = %q, want <id>.domain", created.Info.Hostname)
	}
	if created.Info.State != tunnel.StateOffline || created.Info.CertificateID != "" {
		t.Errorf("info = %+v", created.Info)
	}
	if !tunnel.TokenMatches(created.Token, tunnel.HashToken(created.Token)) {
		t.Error("token does not round trip its hash")
	}
}

func TestInfoAndAuthFailures(t *testing.T) {
	svc, closeStore := newTestService(t)
	defer closeStore()
	ctx := context.Background()
	created, err := svc.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	info, err := svc.Info(ctx, created.Info.ID, created.Token)
	if err != nil || info.ID != created.Info.ID {
		t.Fatalf("Info = %+v, %v", info, err)
	}
	if _, err := svc.Info(ctx, created.Info.ID, "rly_wrong"); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("Info with a wrong token = %v, want ErrUnauthorized", err)
	}
	if _, err := svc.Info(ctx, "nottunnelid0", created.Token); !errors.Is(err, ErrNotFound) {
		t.Errorf("Info on a missing tunnel = %v, want ErrNotFound", err)
	}
}

func TestRemoveThenNotFound(t *testing.T) {
	svc, closeStore := newTestService(t)
	defer closeStore()
	ctx := context.Background()
	created, _ := svc.Create(ctx)
	if err := svc.Remove(ctx, created.Info.ID, created.Token); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := svc.Info(ctx, created.Info.ID, created.Token); !errors.Is(err, ErrNotFound) {
		t.Errorf("Info after delete = %v, want ErrNotFound", err)
	}
	if err := svc.Remove(ctx, created.Info.ID, created.Token); !errors.Is(err, ErrNotFound) {
		t.Errorf("second Remove = %v, want ErrNotFound", err)
	}
}

func TestBindCertificateLifecycle(t *testing.T) {
	svc, closeStore := newTestService(t)
	defer closeStore()
	ctx := context.Background()
	created, _ := svc.Create(ctx)
	id, hostname, token := created.Info.ID, created.Info.Hostname, created.Token

	// No certificate yet.
	if _, err := svc.Certificate(ctx, id, token); !errors.Is(err, ErrNoCertificate) {
		t.Fatalf("Certificate before bind = %v, want ErrNoCertificate", err)
	}

	// Binding a CSR for another hostname is rejected.
	if _, err := svc.BindCertificate(ctx, id, token, csrFor(t, "xyz."+svc.domain)); err == nil {
		t.Error("binding a foreign CSR succeeded, want InvalidHostnameError")
	}

	csr := csrFor(t, hostname)
	info, err := svc.BindCertificate(ctx, id, token, csr)
	if err != nil {
		t.Fatalf("BindCertificate: %v", err)
	}
	if info.State.Type != tunnel.CertStateIssuing {
		t.Errorf("state = %+v, want issuing", info.State)
	}

	// M1 stops at issuing: no real issuance happens.
	got, err := svc.Certificate(ctx, id, token)
	if err != nil || got.ID != info.ID || got.State.Type != tunnel.CertStateIssuing {
		t.Fatalf("Certificate = %+v, %v", got, err)
	}

	// The same CSR answers with the current certificate (resume).
	resumed, err := svc.BindCertificate(ctx, id, token, csr)
	if err != nil || resumed.ID != info.ID {
		t.Fatalf("re-bind same CSR = %+v, %v; want the current certificate", resumed, err)
	}

	// A different CSR while issuing conflicts.
	if _, err := svc.BindCertificate(ctx, id, token, csrFor(t, hostname)); err == nil {
		t.Error("bind a different CSR while issuing succeeded, want InProgressError")
	}
}

// TestBindCertificateIssueSurvivesContextCancel reproduces the official
// client deadlock: the bind handler answers 202 and its request context
// goes away, yet the issuance (a background job upstream) must still
// finish. With a local CA issuer, the certificate must reach `ready`
// even though the bind's context was cancelled right after the call.
func TestBindCertificateIssueSurvivesContextCancel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	ca, err := cert.LoadLocalCA(context.Background(), st, 90)
	if err != nil {
		t.Fatalf("LoadLocalCA: %v", err)
	}
	svc := NewService(st, "opentunnel.test")
	svc.SetIssuer(ca)

	created, err := svc.Create(context.Background())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	info, err := svc.BindCertificate(ctx, created.Info.ID, created.Token, csrFor(t, created.Info.Hostname))
	cancel() // The HTTP handler has returned; the request context is gone.
	if err != nil {
		t.Fatalf("BindCertificate: %v", err)
	}

	// The background issuance must turn `issuing` into `ready` despite
	// the cancelled request context.
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := svc.Certificate(context.Background(), created.Info.ID, created.Token)
		if err != nil {
			t.Fatalf("Certificate: %v", err)
		}
		if got.State.Type == tunnel.CertStateReady {
			if got.ID != info.ID {
				t.Fatalf("ready certificate ID = %q, want %q", got.ID, info.ID)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("certificate still %+v after 5s, want ready (issuance observed the request cancellation)", got.State)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRevisionConflictAndMigrationIdempotency(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	created, err := NewService(st, "test").Create(context.Background())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Reopening is idempotent (migrations rerun) and keeps the record.
	st2, err := store.Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()
	version, err := st2.Version(context.Background())
	if err != nil || version != 6 {
		t.Fatalf("schema version = %d, %v; want 6", version, err)
	}
	info, err := NewService(st2, "test").Info(context.Background(), created.Info.ID, created.Token)
	if err != nil || info.ID != created.Info.ID {
		t.Fatalf("Info after reopen = %+v, %v", info, err)
	}

	// Saving against a stale revision conflicts.
	loaded, found, err := st2.LoadTunnel(context.Background(), created.Info.ID)
	if err != nil || !found {
		t.Fatalf("LoadTunnel: found=%v %v", found, err)
	}
	if _, err := st2.SaveTunnel(context.Background(), loaded.Record, 0); !errors.Is(err, store.ErrConflict) {
		t.Errorf("insert of an existing id = %v, want ErrConflict", err)
	}
	fresh := *loaded.Record
	fresh.ID = "newid12345"
	if _, err := st2.SaveTunnel(context.Background(), &fresh, 0); err != nil {
		t.Errorf("insert of a new id: %v", err)
	}
	if _, err := st2.SaveTunnel(context.Background(), loaded.Record, 99); !errors.Is(err, store.ErrConflict) {
		t.Errorf("update with a stale revision = %v, want ErrConflict", err)
	}
}
