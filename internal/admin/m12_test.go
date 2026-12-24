// M12: the enriched jobs page (domain column, CA badges, expandable
// details, relative-time fields, always-on polling) and the tunnel
// detail page's matching certificate info.
package admin

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
)

func m12Job(t *testing.T, st *store.Store, certID, tunnelID, directory string, runAt int64, lastError string) {
	t.Helper()
	job := store.Job{
		CertificateID: certID,
		TunnelID:      tunnelID,
		Kind:          store.JobIssue,
		Directory:     directory,
		Identifiers:   []string{"m12tunnel.localhost", "*.m12tunnel.localhost"},
		CSR:           "x",
		CreatedAtMS:   time.Now().UnixMilli(),
	}
	if _, err := st.AddJob(t.Context(), job, runAt); err != nil {
		t.Fatalf("AddJob %s: %v", certID, err)
	}
	if lastError != "" {
		// Claim (the run_at must have passed) and retry so the row
		// carries the recorded error, like a real failed attempt.
		if _, err := st.ClaimJob(t.Context(), certID, "owner", runAt+10_000); err != nil {
			t.Fatalf("ClaimJob %s: %v", certID, err)
		}
		if _, err := st.RetryJob(t.Context(), certID, "owner", 1, runAt, lastError, time.Now().UnixMilli()); err != nil {
			t.Fatalf("RetryJob %s: %v", certID, err)
		}
	}
}

func TestJobsPageDomainColumnAndBadges(t *testing.T) {
	srv, client, st := newTestServer(t)
	m12Job(t, st, "cert_stg", "m12tunnel", "https://acme-staging-v02.api.letsencrypt.org/directory",
		time.Now().Add(3*time.Hour).UnixMilli(), "dns error: timeout")
	resp, err := client.Get(srv.URL + "/jobs")
	if err != nil {
		t.Fatalf("GET /jobs: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	text := string(body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /jobs = %d", resp.StatusCode)
	}
	// First column: the identifiers, not the internal certificate ID
	// (that moved to the expandable detail).
	for _, want := range []string{
		"m12tunnel.localhost", "*.m12tunnel.localhost",
		"ca-staging",           // CA badge class (staging directory)
		`class="rel" data-ms=`, // relative-time field present
		"job-detail",           // expandable detail row
		"cert_stg",             // the certificate ID lives in the detail
		"dns error: timeout",   // the full error is in the detail
		"data-autorefresh=\"3000\"",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("jobs page misses %q", want)
		}
	}
}

func TestJobsPageCABadgeThreeStates(t *testing.T) {
	srv, client, st := newTestServer(t)
	m12Job(t, st, "cert_prod", "m12tunnel", "https://acme-v02.api.letsencrypt.org/directory", 0, "")
	m12Job(t, st, "cert_stg2", "m12tunnel", "https://acme-staging-v02.api.letsencrypt.org/directory", 0, "")
	m12Job(t, st, "cert_zero", "m12tunnel", "https://acme.zerossl.com/v2/DigitalCertificateServer", 0, "")
	m12Job(t, st, "cert_custom", "m12tunnel", "https://acme.example.internal/directory", 0, "")
	m12Job(t, st, "cert_none", "m12tunnel", "", 0, "")
	resp, err := client.Get(srv.URL + "/jobs")
	if err != nil {
		t.Fatalf("GET /jobs: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	text := string(body)
	for _, want := range []string{"ca-production", "ca-staging", "ca-zerossl", "ca-custom", "ca-unknown"} {
		if !strings.Contains(text, want) {
			t.Fatalf("jobs page misses the %s badge", want)
		}
	}
}

func TestJobsRowsRequiresAuth(t *testing.T) {
	srv, _, st := newTestServer(t)
	m12Job(t, st, "cert_auth", "m12tunnel", "", 0, "")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Get(srv.URL + "/jobs/rows")
	if err != nil {
		t.Fatalf("GET /jobs/rows: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("anonymous /jobs/rows = %d, want 303 (login redirect)", resp.StatusCode)
	}
}

func TestTunnelDetailShowsJobInfo(t *testing.T) {
	srv, client, st := newTestServer(t)
	// A real tunnel, then its pending job.
	svc := service.NewService(st, "localhost")
	created, err := svc.Create(t.Context())
	if err != nil {
		t.Fatalf("create tunnel: %v", err)
	}
	tunnelID := created.Info.ID
	job := store.Job{
		CertificateID: "cert_td1",
		TunnelID:      tunnelID,
		Kind:          store.JobIssue,
		Directory:     "https://acme-staging-v02.api.letsencrypt.org/directory",
		Identifiers:   []string{created.Info.Hostname, "*." + created.Info.Hostname},
		CSR:           "x",
		CreatedAtMS:   time.Now().UnixMilli(),
	}
	runAt := time.Now().Add(2 * time.Hour).UnixMilli()
	if _, err := st.AddJob(t.Context(), job, runAt); err != nil {
		t.Fatalf("AddJob: %v", err)
	}
	resp, err := client.Get(srv.URL + "/tunnel/" + tunnelID)
	if err != nil {
		t.Fatalf("GET tunnel: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	text := string(body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET tunnel = %d", resp.StatusCode)
	}
	for _, want := range []string{
		"ca-staging", // the CA badge, same rule as the jobs page
		"job-detail", // the shared detail block
		"cert_td1",   // the job's certificate ID
		`class="rel" data-ms=`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("tunnel detail misses %q", want)
		}
	}
}
