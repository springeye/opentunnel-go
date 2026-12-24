package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/cert"
	"github.com/springeye/opentunnel-go/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// After a failed issuance the stored record has a key and CSR but no
// certificate; Ensure must request a new job instead of idling.
func TestEnsureReissuesWithoutCertificate(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	resolver := &cert.ServerCertificate{}
	sc := NewServerCertificates(st, "api.example.test", resolver)

	if _, err := st.CreateServerCertificate(ctx, "api.example.test", store.ServerCertificate{
		PrivateKey: "key",
		CSR:        "csr",
	}, 100); err != nil {
		t.Fatalf("CreateServerCertificate: %v", err)
	}
	if err := sc.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if n, err := st.PendingJobCount(ctx); err != nil || n != 1 {
		t.Fatalf("pending jobs after Ensure: %d %v", n, err)
	}

	// A second Ensure must not add another job while one is pending.
	if err := sc.Ensure(); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if n, _ := st.PendingJobCount(ctx); n != 1 {
		t.Fatalf("pending jobs after a second Ensure: %d", n)
	}
}

// With a live certificate installed, Ensure must not issue.
func TestEnsureSkipsValidCertificate(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	sc := NewServerCertificates(st, "api.example.test", &cert.ServerCertificate{})

	expiry := time.Now().Add(60 * 24 * time.Hour)
	if _, err := st.CreateServerCertificate(ctx, "api.example.test", store.ServerCertificate{
		PrivateKey:  "key",
		CSR:         "csr",
		Certificate: "cert",
		Chain:       "chain",
		Expiry:      expiry.Format(time.RFC3339Nano),
	}, 100); err != nil {
		t.Fatalf("CreateServerCertificate: %v", err)
	}
	if err := sc.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if n, err := st.PendingJobCount(ctx); err != nil || n != 0 {
		t.Fatalf("pending jobs with a valid certificate: %d %v", n, err)
	}
}

// A pending job recorded in the meta table blocks a re-request even
// when the stored record has no certificate.
func TestEnsureSkipsWhenJobPending(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	sc := NewServerCertificates(st, "api.example.test", &cert.ServerCertificate{})

	if _, err := st.CreateServerCertificate(ctx, "api.example.test", store.ServerCertificate{
		PrivateKey: "key",
		CSR:        "csr",
	}, 100); err != nil {
		t.Fatalf("CreateServerCertificate: %v", err)
	}
	// Another process requested it: set the meta key and add the job.
	if ok, err := st.SwapMeta(ctx, jobKeyPrefix+"api.example.test", "", "server_x"); err != nil || !ok {
		t.Fatalf("SwapMeta: %v %v", ok, err)
	}
	if _, err := st.AddJob(ctx, store.Job{
		CertificateID: "server_x",
		Kind:          store.JobServer,
		Identifiers:   []string{"api.example.test"},
		CSR:           "csr",
		CreatedAtMS:   100,
	}, 100); err != nil {
		t.Fatalf("AddJob: %v", err)
	}
	if err := sc.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if n, err := st.PendingJobCount(ctx); err != nil || n != 1 {
		t.Fatalf("pending jobs with one already pending: %d %v", n, err)
	}
}
