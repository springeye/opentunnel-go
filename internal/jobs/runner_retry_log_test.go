// The retry log must carry the failure cause (the setup progress
// page's log panel and the operator's terminal both read it), and the
// first failure of a job is worth a louder level.
package jobs

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/acme"
	"github.com/springeye/opentunnel-go/internal/cert"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
)

// recordHandler captures log records for assertions.
type recordHandler struct {
	records []slog.Record
}

func (h *recordHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }
func (h *recordHandler) Handle(_ context.Context, r slog.Record) error {
	h.records = append(h.records, r.Clone())
	return nil
}
func (h *recordHandler) WithAttrs([]slog.Attr) slog.Handler  { return h }
func (h *recordHandler) WithGroup(string) slog.Handler       { return h }

// failingIssuer always fails the attempt with the given cause.
type failingIssuer struct{ err error }

func (f *failingIssuer) Issue(context.Context, []string, string, acme.ChallengeFunc) (*cert.Issued, error) {
	return nil, f.err
}

// TestFailedRetryLogCarriesCause: a transient failure is retried, the
// retry log line carries the cause in its err attribute, the first
// failure logs at WARN and later ones at INFO, and the stored job
// records the same reason.
func TestFailedRetryLogCarriesCause(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	svc := service.NewService(st, "api.example.test")
	cause := &acme.Transient{Message: "connection reset by the ACME peer"}
	r := NewRunner(st, svc, &failingIssuer{err: cause}, 1, 15_000, "api.example.test")

	if _, err := st.CreateServerCertificate(ctx, "api.example.test", store.ServerCertificate{
		PrivateKey: "key",
		CSR:        "csr",
	}, time.Now().UnixMilli()); err != nil {
		t.Fatalf("CreateServerCertificate: %v", err)
	}
	if err := NewServerCertificates(st, "api.example.test", &cert.ServerCertificate{}).Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	claim := func(now int64) *store.Job {
		t.Helper()
		ids, err := st.DueJobIDs(ctx, r.owner, now, 10)
		if err != nil {
			t.Fatalf("DueJobIDs: %v", err)
		}
		if len(ids) != 1 {
			t.Fatalf("due jobs = %v, want the one server job", ids)
		}
		job, err := st.ClaimJob(ctx, ids[0], r.owner, now)
		if err != nil || job == nil {
			t.Fatalf("ClaimJob: %v (%v)", job, err)
		}
		return job
	}

	// First failure: WARN, with the cause.
	h := &recordHandler{}
	old := slog.Default()
	slog.SetDefault(slog.New(h))
	defer slog.SetDefault(old)

	now := time.Now().UnixMilli()
	job := claim(now)
	if err := r.failed(ctx, job, cause, now); err != nil {
		t.Fatalf("failed: %v", err)
	}
	rec, ok := h.find("retrying certificate issuance")
	if !ok {
		t.Fatalf("no retry log line recorded")
	}
	if rec.Level != slog.LevelWarn {
		t.Fatalf("first retry log level = %s, want WARN", rec.Level)
	}
	if got, ok := h.attr(rec, "err"); !ok || got != cause.Error() {
		t.Fatalf("retry log err = %q (%v), want %q", got, ok, cause.Error())
	}
	if reason, err := st.JobLastError(ctx, job.CertificateID); err != nil || reason != cause.Error() {
		t.Fatalf("stored last_error = %q (%v), want %q", reason, err, cause.Error())
	}

	// A second failure of the same job logs at INFO (routine retry).
	// The retry lands in the backoff future; claim it from there.
	now += 120_000 // past the 15-30s backoff
	job = claim(now)
	h.records = nil
	if err := r.failed(ctx, job, cause, now); err != nil {
		t.Fatalf("second failed: %v", err)
	}
	rec, ok = h.find("retrying certificate issuance")
	if !ok {
		t.Fatalf("no second retry log line recorded")
	}
	if rec.Level != slog.LevelInfo {
		t.Fatalf("second retry log level = %s, want INFO", rec.Level)
	}
}

func (h *recordHandler) find(msg string) (slog.Record, bool) {
	for _, r := range h.records {
		if r.Message == msg {
			return r, true
		}
	}
	return slog.Record{}, false
}

func (h *recordHandler) attr(r slog.Record, key string) (string, bool) {
	var got string
	var found bool
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == key {
			got, found = a.Value.String(), true
			return false
		}
		return true
	})
	return got, found
}
