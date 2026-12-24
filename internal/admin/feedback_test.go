// The certificate flow's feedback surfaces (M10): the jobs table's
// auto-refresh partial, the apply page's progress JSON poller, and
// the wizard's step indicator.
package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/store"
)

func TestJobsRowsPartialReturnsBodyRows(t *testing.T) {
	srv, client, st := newTestServer(t)
	ctx := t.Context()
	if _, err := st.AddJob(ctx, store.Job{
		CertificateID: "cert_rows-1",
		TunnelID:      "rowtunnel",
		Kind:          store.JobIssue,
		Identifiers:   []string{"rowtunnel.localhost"},
		CSR:           "x",
		CreatedAtMS:   time.Now().UnixMilli(),
	}, time.Now().UnixMilli()); err != nil {
		t.Fatalf("add job: %v", err)
	}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/jobs/rows", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /jobs/rows: %v", err)
	}
	body := bodyText(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /jobs/rows = %d", resp.StatusCode)
	}
	// Just the rows fragment: no page shell, the row's data there.
	if strings.Contains(body, "<!doctype") {
		t.Fatalf("/jobs/rows rendered a full page")
	}
	if !strings.Contains(body, "cert_rows-1") || !strings.Contains(body, "等待中") {
		t.Fatalf("/jobs/rows misses the pending row: %s", body)
	}
}

func TestSetupStatusJSONGatedAndShaped(t *testing.T) {
	srv, _, st, _, _ := newWizardServer(t)
	ctx := t.Context()
	// No marker: 404 like the rest of /setup.
	resp, err := http.Get(srv.URL + "/setup/status/json")
	if err != nil {
		t.Fatalf("GET json: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("no marker = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
	if err := st.SetMeta(ctx, setupMarkerKey, setupMarkerValue); err != nil {
		t.Fatalf("set marker: %v", err)
	}
	resp, err = http.Get(srv.URL + "/setup/status/json")
	if err != nil {
		t.Fatalf("GET json: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("with marker = %d, want 200", resp.StatusCode)
	}
	var phase setupPhase
	if err := json.NewDecoder(resp.Body).Decode(&phase); err != nil {
		t.Fatalf("decode phase: %v", err)
	}
	if phase.Phase != "restarting" && phase.Phase != "issuing" {
		t.Fatalf("phase = %q, want restarting or issuing", phase.Phase)
	}
}

func TestApplyPageCarriesTheProgressPoller(t *testing.T) {
	srv, client, _, _, _ := newWizardServer(t)
	runAccountStep(t, srv, client)
	csrf := wizardCSRF(t, client, srv, "/setup/domain")
	resp := form(t, srv, "/setup/domain", url.Values{"csrf": {csrf}, "domain": {"Tunnel.Example.com"}}, client)
	resp.Body.Close()
	csrf = wizardCSRF(t, client, srv, "/setup/dns")
	resp = form(t, srv, "/setup/dns", url.Values{
		"csrf": {csrf}, "dns_provider": {"dnspod"},
		"cred_dnspod_id": {"id-123456"}, "cred_dnspod_key": {"key-123456"},
	}, client)
	resp.Body.Close()
	csrf = wizardCSRF(t, client, srv, "/setup/email")
	resp = form(t, srv, "/setup/email", url.Values{"csrf": {csrf}, "acme_email": {"ops@example.com"}, "ca": {"le_production"}}, client)
	resp.Body.Close()
	resp = form(t, srv, "/setup/apply", url.Values{"csrf": {csrf}}, client)
	body := bodyText(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("apply = %d", resp.StatusCode)
	}
	// The page polls the JSON endpoint and shows the timeline.
	for _, want := range []string{"SETUP_PROGRESS", "setup/status/json", "timeline", "phase_saved", "phase_restarting", "phase_issuing", "phase_ready"} {
		if !strings.Contains(body, want) {
			at := strings.Index(body, "SETUP_PROGRESS")
			t.Fatalf("apply page misses %q; around: %q", want, body[maxInt(at-80, 0):minInt(len(body), at+120)])
		}
	}
}

// getWizardPage fetches a wizard page and returns its body.
func getWizardPage(t *testing.T, client *http.Client, srv *httptest.Server, path string) (*http.Response, string) {
	t.Helper()
	resp, err := client.Get(srv.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	body := bodyText(resp)
	status := resp.StatusCode
	resp.Body.Close()
	if status != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", path, status)
	}
	return resp, body
}

func TestWizardPagesShowTheStepIndicator(t *testing.T) {
	srv, client, _, _, _ := newWizardServer(t)
	runAccountStep(t, srv, client)
	csrf := wizardCSRF(t, client, srv, "/setup/domain")
	resp := form(t, srv, "/setup/domain", url.Values{"csrf": {csrf}, "domain": {"Tunnel.Example.com"}}, client)
	resp.Body.Close()
	csrf = wizardCSRF(t, client, srv, "/setup/dns")
	resp = form(t, srv, "/setup/dns", url.Values{
		"csrf": {csrf}, "dns_provider": {"dnspod"},
		"cred_dnspod_id": {"id-123456"}, "cred_dnspod_key": {"key-123456"},
	}, client)
	resp.Body.Close()
	for path, step := range map[string]string{
		"/setup/domain":  `data-step="1"`,
		"/setup/dns":     `data-step="2"`,
		"/setup/email":   `data-step="3"`,
		"/setup/confirm": `data-step="4"`,
	} {
		_, body := getWizardPage(t, client, srv, path)
		if !strings.Contains(body, step) {
			t.Fatalf("%s misses the step marker %s", path, step)
		}
	}
}
