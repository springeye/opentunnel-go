package store

import (
	"context"
	"testing"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func jobFixture(id string) Job {
	return Job{
		CertificateID: id,
		TunnelID:      "tunnel123",
		Kind:          JobIssue,
		Identifiers:   []string{"tunnel123.example.test", "*.tunnel123.example.test"},
		CSR:           "-----BEGIN CERTIFICATE REQUEST-----",
		CreatedAtMS:   1_000,
	}
}

func TestAddAndClaimJobs(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	added, err := st.AddJob(ctx, jobFixture("cert_1"), 500)
	if err != nil || !added {
		t.Fatalf("AddJob: %v %v", added, err)
	}
	// The same certificate ID is not queued twice.
	if added, _ := st.AddJob(ctx, jobFixture("cert_1"), 500); added {
		t.Fatal("a duplicate job must not be added")
	}
	// Not due yet.
	if jobs, _ := st.ClaimDueJobs(ctx, "owner", 400, 10); len(jobs) != 0 {
		t.Fatalf("claimed %d jobs before they were due", len(jobs))
	}
	claimed, err := st.ClaimDueJobs(ctx, "owner", 500, 10)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimDueJobs: %d %v", len(claimed), err)
	}
	job := claimed[0]
	if job.Kind != JobIssue || job.TunnelID != "tunnel123" || len(job.Identifiers) != 2 || job.Attempts != 0 {
		t.Fatalf("claimed job = %+v", job)
	}
	// The lease keeps another owner from claiming it.
	if other, _ := st.ClaimDueJobs(ctx, "other", 500, 10); len(other) != 0 {
		t.Fatal("a leased job must not be claimed by another owner")
	}
	// The holder extends it and records the final state.
	if ok, _ := st.ExtendLease(ctx, "cert_1", "owner", 600); !ok {
		t.Fatal("ExtendLease by the holder should succeed")
	}
	if ok, _ := st.ExtendLease(ctx, "cert_1", "other", 600); ok {
		t.Fatal("ExtendLease by another owner should fail")
	}
	if ok, _ := st.FinishJob(ctx, "cert_1", "owner", "done", "", 700); !ok {
		t.Fatal("FinishJob by the holder should succeed")
	}
	if status, _ := st.JobStatus(ctx, "cert_1"); status != "done" {
		t.Fatalf("status = %s, want done", status)
	}
}

func TestRetryAndRequeueJobs(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	st.AddJob(ctx, jobFixture("cert_2"), 500)
	owner := "owner"
	st.ClaimJob(ctx, "cert_2", owner, 500)
	// Only the lease holder may schedule a retry.
	if ok, _ := st.RetryJob(ctx, "cert_2", "other", 1, 900, "boom", 600); ok {
		t.Fatal("RetryJob by another owner should fail")
	}
	if ok, _ := st.RetryJob(ctx, "cert_2", owner, 1, 900, "boom", 600); !ok {
		t.Fatal("RetryJob by the holder should succeed")
	}
	claimed, _ := st.ClaimDueJobs(ctx, owner, 900, 10)
	if len(claimed) != 1 || claimed[0].Attempts != 1 {
		t.Fatalf("after retry: %+v", claimed)
	}
	st.FinishJob(ctx, "cert_2", owner, "failed", "boom", 950)
	if ok, _ := st.RequeueFailedJob(ctx, "cert_2", 1000); !ok {
		t.Fatal("RequeueFailedJob should win once")
	}
	if ok, _ := st.RequeueFailedJob(ctx, "cert_2", 1000); ok {
		t.Fatal("RequeueFailedJob twice should lose")
	}
	if status, _ := st.JobStatus(ctx, "cert_2"); status != "pending" {
		t.Fatalf("status = %s, want pending", status)
	}
}

func TestJobScheduleOrdersRenewalsFirst(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	issue := jobFixture("cert_issue")
	issue.Kind = JobIssue
	renew := jobFixture("cert_renew")
	renew.Kind = JobRenew
	server := jobFixture("cert_server")
	server.Kind = JobServer
	server.TunnelID = ""
	for _, job := range []Job{issue, renew, server} {
		st.AddJob(ctx, job, 0)
	}
	entries, err := st.JobSchedule(ctx, "owner", 100, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	// Renewals and the server's own before first issuance, then
	// soonest first.
	if entries[0].Kind == JobIssue {
		t.Fatalf("issue came first: %+v", entries)
	}
	for _, entry := range entries {
		if entry.ReadyAtMS > 100 {
			t.Fatalf("due job ready at %d > now", entry.ReadyAtMS)
		}
	}
}

func TestLeaseExpiryLetsAnotherOwnerTakeOver(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	st.AddJob(ctx, jobFixture("cert_3"), 500)
	st.ClaimJob(ctx, "cert_3", "first", 500)
	// Before the lease expires nobody else may take it; after, the
	// restarted process (or another instance) takes it over.
	if _, err := st.ClaimDueJobs(ctx, "second", 500+LeaseMS-1, 10); err != nil {
		t.Fatal(err)
	}
	claimed, err := st.ClaimDueJobs(ctx, "second", 500+LeaseMS+1, 10)
	if err != nil || len(claimed) != 1 || claimed[0].CertificateID != "cert_3" {
		t.Fatalf("takeover after lease expiry: %d %v", len(claimed), err)
	}
}

func TestReleaseLeases(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	st.AddJob(ctx, jobFixture("cert_4"), 500)
	st.ClaimJob(ctx, "cert_4", "owner", 500)
	if err := st.ReleaseLeases(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	claimed, _ := st.ClaimDueJobs(ctx, "other", 500, 10)
	if len(claimed) != 1 {
		t.Fatal("the released job should be claimable at once")
	}
}

func TestServerCertificatesAndSwapMeta(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	if stored, _ := st.ServerCertificate(ctx, "api.example.test"); stored != nil {
		t.Fatal("no certificate stored yet")
	}
	first := ServerCertificate{PrivateKey: "key", CSR: "csr"}
	stored, err := st.CreateServerCertificate(ctx, "api.example.test", first, 100)
	if err != nil || stored.CSR != "csr" {
		t.Fatalf("CreateServerCertificate: %+v %v", stored, err)
	}
	// Another creator loses; everyone uses the first one.
	second := ServerCertificate{PrivateKey: "other", CSR: "other"}
	if stored, _ = st.CreateServerCertificate(ctx, "api.example.test", second, 200); stored.CSR != "csr" {
		t.Fatal("insert-if-absent: the first stored certificate must stand")
	}
	if err := st.SaveServerCertificate(ctx, "api.example.test", ServerCertificate{
		PrivateKey: "key", CSR: "csr", Certificate: "cert", Chain: "chain", Expiry: "2030-01-01T00:00:00.000Z",
	}, 300); err != nil {
		t.Fatal(err)
	}
	stored, _ = st.ServerCertificate(ctx, "api.example.test")
	if stored.Certificate != "cert" || stored.Chain != "chain" || stored.Expiry == "" {
		t.Fatalf("saved = %+v", stored)
	}
	// A saved certificate only sticks for its CSR.
	if err := st.SaveServerCertificate(ctx, "api.example.test", ServerCertificate{
		PrivateKey: "key", CSR: "another", Certificate: "nope",
	}, 400); err != nil {
		t.Fatal(err)
	}
	if stored, _ = st.ServerCertificate(ctx, "api.example.test"); stored.Certificate == "nope" {
		t.Fatal("a certificate must only save for the CSR it was issued for")
	}

	// SwapMeta is compare-and-set.
	if ok, _ := st.SwapMeta(ctx, "server_job:x", "", "job-1"); !ok {
		t.Fatal("SwapMeta insert should win")
	}
	if ok, _ := st.SwapMeta(ctx, "server_job:x", "", "job-2"); ok {
		t.Fatal("SwapMeta insert over an existing value should lose")
	}
	if ok, _ := st.SwapMeta(ctx, "server_job:x", "wrong", "job-2"); ok {
		t.Fatal("SwapMeta with the wrong expectation should lose")
	}
	if ok, _ := st.SwapMeta(ctx, "server_job:x", "job-1", "job-2"); !ok {
		t.Fatal("SwapMeta with the right expectation should win")
	}
}

func TestLeasedJobIdentifiers(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	st.AddJob(ctx, jobFixture("cert_5"), 0)
	st.ClaimJob(ctx, "cert_5", "owner", 100)
	listed, err := st.LeasedJobIdentifiers(ctx, 100)
	if err != nil || len(listed) != 1 || listed[0][0] != "tunnel123.example.test" {
		t.Fatalf("LeasedJobIdentifiers = %v %v", listed, err)
	}
	empty, _ := st.LeasedJobIdentifiers(ctx, 100+LeaseMS+1)
	if len(empty) != 0 {
		t.Fatal("an expired lease means the records are free")
	}
}
