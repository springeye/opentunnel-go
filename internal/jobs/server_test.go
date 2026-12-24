package jobs

import (
	"context"
	"sync/atomic"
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

// RequestRenewal re-enqueues issuance even with a valid certificate
// (ignoring the renewal window), clears the stored certificate state
// but keeps the CSR, and is idempotent while a job is pending.
func TestRequestRenewalReissuesAndIsIdempotent(t *testing.T) {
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
	// Ensure alone does nothing (the certificate is far from expiry).
	if err := sc.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if n, _ := st.PendingJobCount(ctx); n != 0 {
		t.Fatalf("pending jobs after Ensure: %d", n)
	}
	result, err := sc.RequestRenewal()
	if err != nil || result != "ok" {
		t.Fatalf("RequestRenewal = %q %v, want ok", result, err)
	}
	if n, _ := st.PendingJobCount(ctx); n != 1 {
		t.Fatalf("pending jobs after RequestRenewal: %d", n)
	}
	// The stored certificate state is cleared, key and CSR survive.
	stored, err := st.ServerCertificate(ctx, "api.example.test")
	if err != nil {
		t.Fatalf("ServerCertificate: %v", err)
	}
	if stored.Certificate != "" || stored.Chain != "" || stored.Expiry != "" {
		t.Fatalf("certificate state not cleared: %+v", stored)
	}
	if stored.PrivateKey != "key" || stored.CSR != "csr" {
		t.Fatalf("key/CSR lost: %+v", stored)
	}
	// A second RequestRenewal while the job is pending is a no-op.
	result, err = sc.RequestRenewal()
	if err != nil || result != "forced" {
		t.Fatalf("second RequestRenewal = %q %v, want forced", result, err)
	}
	if n, _ := st.PendingJobCount(ctx); n != 1 {
		t.Fatalf("pending jobs after the second RequestRenewal: %d", n)
	}
}

// A pending job waiting out its retry backoff is not a rejection: the
// forced retry resets its run_at to now (and wakes the runner), while
// an attempt executing in this process answers "pending".
func TestRequestRenewalForcesPendingJobRetry(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	sc := NewServerCertificates(st, "api.example.test", &cert.ServerCertificate{})
	var nudges atomic.Int64
	sc.setRunnerHooks(func() { nudges.Add(1) }, func(id string) bool { return id == "running-job" })

	if _, err := st.CreateServerCertificate(ctx, "api.example.test", store.ServerCertificate{
		PrivateKey: "key", CSR: "csr",
	}, 100); err != nil {
		t.Fatalf("CreateServerCertificate: %v", err)
	}
	// A pending server job parked until tomorrow.
	tomorrow := time.Now().Add(24 * time.Hour).UnixMilli()
	if ok, err := st.SwapMeta(ctx, jobKeyPrefix+"api.example.test", "", "server_x"); err != nil || !ok {
		t.Fatalf("SwapMeta: %v %v", ok, err)
	}
	if _, err := st.AddJob(ctx, store.Job{
		CertificateID: "server_x",
		Kind:          store.JobServer,
		Identifiers:   []string{"api.example.test"},
		CSR:           "csr",
		CreatedAtMS:   100,
	}, tomorrow); err != nil {
		t.Fatalf("AddJob: %v", err)
	}

	result, err := sc.RequestRenewal()
	if err != nil || result != "forced" {
		t.Fatalf("RequestRenewal = %q %v, want forced", result, err)
	}
	if nudges.Load() != 1 {
		t.Fatalf("the runner was not nudged")
	}
	// The run_at is now (within a second), no extra job was queued.
	schedule, err := st.JobSchedule(ctx, "other-owner", time.Now().UnixMilli(), 10)
	if err != nil || len(schedule) != 1 || schedule[0].CertificateID != "server_x" {
		t.Fatalf("schedule = %+v %v, want server_x due", schedule, err)
	}
	if schedule[0].ReadyAtMS > time.Now().UnixMilli() {
		t.Fatalf("run_at not reset: %d", schedule[0].ReadyAtMS)
	}

	// With the attempt executing in this process, the answer is
	// "pending" and the schedule is left alone. Claim the job first
	// so its lease looks held, like a live attempt's.
	if _, err := st.ClaimJob(ctx, "server_x", "worker", time.Now().UnixMilli()); err != nil {
		t.Fatalf("ClaimJob: %v", err)
	}
	if ok, err := st.RetryJob(ctx, "server_x", "worker", 1, tomorrow, "rate limited", time.Now().UnixMilli()); !ok || err != nil {
		t.Fatalf("RetryJob: %v %v", ok, err)
	}
	sc.setRunnerHooks(func() {}, func(id string) bool { return id == "server_x" })
	result, err = sc.RequestRenewal()
	if err != nil || result != "pending" {
		t.Fatalf("RequestRenewal (running) = %q %v, want pending", result, err)
	}
	schedule, _ = st.JobSchedule(ctx, "other-owner", time.Now().UnixMilli(), 10)
	if len(schedule) != 1 || schedule[0].ReadyAtMS <= time.Now().UnixMilli() {
		t.Fatalf("a running attempt's schedule was touched: %+v", schedule)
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
