// The settings page and the reconfiguration wizard (M11): the
// settings summary and its role gate, the manual server certificate
// reissue, the reconfigure wizard's prefill and keep-empty merge, and
// the reconfigure status page's admin gating.
package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/config"
	"github.com/springeye/opentunnel-go/internal/jobs"
	"github.com/springeye/opentunnel-go/internal/limits"
	"github.com/springeye/opentunnel-go/internal/logging"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
)

// newSettingsServer builds a console with an ACME issuer, a config
// file path and a real reissue hook (jobs.ServerCertificates), with
// an admin, an operator and a viewer ready to log in.
func newSettingsServer(t *testing.T, mut func(*Options)) (*httptest.Server, *store.Store, string, *logging.Ring, *atomic.Bool) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "admin.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	ring := logging.NewRing(200, "info")
	limiter := limits.New(st, mustProxies(t), 0, 0, 0, 0, 200)
	configPath := filepath.Join(t.TempDir(), "sub", "config.json")
	var restarted atomic.Bool
	serverCerts := jobs.NewServerCertificates(st, "tunnel.example.com", nil)
	opts := Options{
		Store:        st,
		Tunnels:      service.NewService(st, "tunnel.example.com"),
		Limits:       limiter,
		Ring:         ring,
		Domain:       "tunnel.example.com",
		ConfigFile:   configPath,
		Issuer:       "acme",
		ACMEURL:      "",
		DNSProvider:  "dnspod",
		ACMEEmail:    "ops@example.com",
		ConfigLoaded: true,
		Reissue: func() (string, error) {
			return serverCerts.RequestRenewal()
		},
		Restart: func() { restarted.Store(true) },
	}
	if mut != nil {
		mut(&opts)
	}
	srv, err := New(opts)
	if err != nil {
		t.Fatalf("admin.New: %v", err)
	}
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)
	mustCreateUser(t, st, testUsername, RoleAdmin)
	return httpSrv, st, configPath, ring, &restarted
}

func TestSettingsPageRoleGating(t *testing.T) {
	srv, st, _, _, _ := newSettingsServer(t, nil)

	// The admin sees the summary; operator and viewer get 403.
	admin := loginAs(t, srv, st, RoleAdmin)
	resp, err := admin.Get(srv.URL + "/settings")
	if err != nil {
		t.Fatal(err)
	}
	body := bodyText(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /settings (admin) = %d, want 200", resp.StatusCode)
	}
	for _, want := range []string{"tunnel.example.com", "dnspod", `href="/reconfigure"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("settings page %q misses %q", body, want)
		}
	}
	for _, role := range []string{RoleOperator, RoleViewer} {
		client := loginAs(t, srv, st, role)
		resp, err := client.Get(srv.URL + "/settings")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("GET /settings (%s) = %d, want 403", role, resp.StatusCode)
		}
		if role != RoleOperator {
			continue
		}
		// The sidebar hides the nav item from the operator.
		resp2, err := client.Get(srv.URL + "/")
		if err != nil {
			t.Fatal(err)
		}
		body2 := bodyText(resp2)
		resp2.Body.Close()
		if strings.Contains(body2, `href="/settings"`) {
			t.Fatal("the operator's sidebar shows the settings link")
		}
	}
}

// TestSettingsCertStatusFragment: the status fragment is gated like
// the settings page itself and reflects the certificate's actual
// state (none → issuing → ready with the expiry, failed with the
// cause).
func TestSettingsCertStatusFragment(t *testing.T) {
	srv, st, _, _, _ := newSettingsServer(t, nil)
	ctx := context.Background()

	// Gating: anonymous → login redirect, operator/viewer → 403.
	anon := anonymousClient(t, srv)
	resp, err := anon.Get(srv.URL + "/settings/status/fragment")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("anon fragment = %d (%s), want 303 /login", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, role := range []string{RoleOperator, RoleViewer} {
		client := loginAs(t, srv, st, role)
		resp, err := client.Get(srv.URL + "/settings/status/fragment")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("fragment (%s) = %d, want 403", role, resp.StatusCode)
		}
	}

	admin := loginAs(t, srv, st, RoleAdmin)
	get := func() string {
		t.Helper()
		resp, err := admin.Get(srv.URL + "/settings/status/fragment")
		if err != nil {
			t.Fatal(err)
		}
		body := bodyText(resp)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("fragment = %d", resp.StatusCode)
		}
		return body
	}

	// No certificate yet, no job: issuing, and the page itself ships
	// the block with the polling hook.
	body := get()
	if !strings.Contains(body, `data-cert-state="issuing"`) || !strings.Contains(body, zhCatalog["phase_issuing"]) {
		t.Fatalf("fragment without a certificate = %q, want the issuing state", body)
	}
	page, err := admin.Get(srv.URL + "/settings")
	if err != nil {
		t.Fatal(err)
	}
	pageBody := bodyText(page)
	page.Body.Close()
	if !strings.Contains(pageBody, `id="cert-status"`) || !strings.Contains(pageBody, `data-cert-state="issuing"`) {
		t.Fatalf("settings page %q lacks the certificate status block", pageBody)
	}

	// A failed server job shows the recorded cause in a red alert.
	if _, err := st.AddJob(ctx, store.Job{
		CertificateID: "server_x",
		Kind:          store.JobServer,
		Identifiers:   []string{"tunnel.example.com"},
		CSR:           "csr",
		CreatedAtMS:   100,
	}, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimJob(ctx, "server_x", "worker", 150); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.FinishJob(ctx, "server_x", "worker", "failed", "rate limited", 200); !ok || err != nil {
		t.Fatalf("FinishJob: %v %v", ok, err)
	}
	if !strings.Contains(get(), zhCatalog["phase_failed"]) {
		t.Fatal("fragment does not show the failed state")
	}
	if !strings.Contains(get(), "rate limited") {
		t.Fatal("fragment misses the failure cause")
	}

	// A stored certificate is the ready terminal state, with expiry.
	expiry := time.Now().Add(60 * 24 * time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	if _, err := st.CreateServerCertificate(ctx, "tunnel.example.com", store.ServerCertificate{
		PrivateKey: "key", CSR: "csr", Certificate: "cert", Chain: "chain",
		Expiry: expiry,
	}, 300); err != nil {
		t.Fatal(err)
	}
	ready := get()
	if !strings.Contains(ready, `data-cert-state="ready"`) {
		t.Fatalf("fragment = %q, want the ready state", ready)
	}
	parsed, err := time.Parse("2006-01-02T15:04:05.000Z", expiry)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ready, parsed.Local().Format("2006-01-02 15:04:05")) {
		t.Fatalf("ready fragment %q misses the expiry", ready)
	}

	// Without an ACME issuer there is nothing to follow: the none
	// state.
	local, stLocal, _, _, _ := newSettingsServer(t, func(o *Options) { o.Issuer = "local" })
	_ = stLocal
	localAdmin := loginAs(t, local, stLocal, RoleAdmin)
	resp, err = localAdmin.Get(local.URL + "/settings/status/fragment")
	if err != nil {
		t.Fatal(err)
	}
	body = bodyText(resp)
	resp.Body.Close()
	if !strings.Contains(body, zhCatalog["cert_none"]) {
		t.Fatalf("local-issuer fragment %q lacks the none state", body)
	}
}

func TestSettingsReissueEnqueuesJobAndIsIdempotent(t *testing.T) {
	auditRing := withAuditRing(t)
	srv, st, _, _, _ := newSettingsServer(t, nil)
	ctx := context.Background()
	// A stored certificate so RequestRenewal takes the clear-and-
	// requeue branch (not Ensure's no-certificate path).
	if _, err := st.CreateServerCertificate(ctx, "tunnel.example.com", store.ServerCertificate{
		PrivateKey: "key", CSR: "csr",
		Certificate: "cert", Chain: "chain", Expiry: "2099-01-01T00:00:00.000Z",
	}, 100); err != nil {
		t.Fatalf("CreateServerCertificate: %v", err)
	}
	admin := loginAs(t, srv, st, RoleAdmin)
	csrf := setupCSRF(t, admin, srv, "/settings")

	resp := form(t, srv, "/settings/reissue", url.Values{"csrf": {csrf}}, admin)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/settings?reissue=ok" {
		t.Fatalf("reissue = %d (%s), want 303 ok", resp.StatusCode, resp.Header.Get("Location"))
	}
	n, err := st.PendingJobCount(ctx)
	if err != nil || n != 1 {
		t.Fatalf("pending jobs after reissue: %d %v", n, err)
	}
	// The stored certificate state was cleared, key and CSR kept.
	stored, err := st.ServerCertificate(ctx, "tunnel.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Certificate != "" || stored.CSR != "csr" {
		t.Fatalf("stored certificate not cleared for reissue: %+v", stored)
	}

	// A second call while the job is pending forces the retry: the
	// waiting job's run_at resets to now instead of being refused.
	resp = form(t, srv, "/settings/reissue", url.Values{"csrf": {csrf}}, admin)
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || loc != "/settings?reissue=forced" {
		t.Fatalf("second reissue = %d (%s), want 303 forced", resp.StatusCode, loc)
	}
	if n, _ := st.PendingJobCount(ctx); n != 1 {
		t.Fatalf("pending jobs after the forced retry: %d", n)
	}
	schedule, err := st.JobSchedule(ctx, "other-owner", time.Now().UnixMilli(), 10)
	if err != nil || len(schedule) != 1 {
		t.Fatalf("job schedule after the forced retry: %+v %v", schedule, err)
	}
	if schedule[0].ReadyAtMS > time.Now().UnixMilli() {
		t.Fatalf("the forced retry did not reset run_at: %d", schedule[0].ReadyAtMS)
	}
	// The audit log recorded both attempts with the actor.
	logs := auditTexts(auditRing)
	if !strings.Contains(logs, "admin audit: server cert reissue") || !strings.Contains(logs, "actor=admin-user") {
		t.Fatalf("audit ring %q misses the reissue record", logs)
	}
}

// TestJobsPageShowsServerJobs: the API domain's own job rows are
// visible on the jobs page with the server badge (a pending job must
// never be invisible to the operator).
func TestJobsPageShowsServerJobs(t *testing.T) {
	srv, st, _, _, _ := newSettingsServer(t, nil)
	ctx := context.Background()
	if ok, err := st.AddJob(ctx, store.Job{
		CertificateID: "server_x",
		Kind:          store.JobServer,
		Identifiers:   []string{"tunnel.example.com"},
		CSR:           "csr",
		CreatedAtMS:   100,
	}, time.Now().Add(24*time.Hour).UnixMilli()); err != nil || !ok {
		t.Fatalf("AddJob: %v %v", ok, err)
	}
	admin := loginAs(t, srv, st, RoleAdmin)
	resp, err := admin.Get(srv.URL + "/jobs")
	if err != nil {
		t.Fatal(err)
	}
	body := bodyText(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /jobs = %d", resp.StatusCode)
	}
	if !strings.Contains(body, "server_x") || !strings.Contains(body, zhCatalog["em_server"]) {
		t.Fatalf("jobs page %q lacks the pending server job row", body)
	}
}

func TestSettingsReissueUnavailableWithoutReissueHook(t *testing.T) {
	srv, st, _, _, _ := newSettingsServer(t, func(o *Options) {
		o.Issuer = "local"
		o.Reissue = nil
	})
	admin := loginAs(t, srv, st, RoleAdmin)
	resp, err := admin.Get(srv.URL + "/settings")
	if err != nil {
		t.Fatal(err)
	}
	body := bodyText(resp)
	resp.Body.Close()
	if !strings.Contains(body, `type="submit" disabled`) {
		t.Fatalf("local-issuer settings page %q lacks the disabled reissue button", body)
	}
	csrf := setupCSRF(t, admin, srv, "/settings")
	resp = form(t, srv, "/settings/reissue", url.Values{"csrf": {csrf}}, admin)
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, "/settings?reissue=err") {
		t.Fatalf("reissue without a hook = %d (%s), want an error redirect", resp.StatusCode, loc)
	}
}

func TestReconfigureWizardPrefillsAndMerges(t *testing.T) {
	auditRing := withAuditRing(t)
	srv, st, configPath, _, restarted := newSettingsServer(t, nil)
	ctx := context.Background()
	// The current config file: dnspod with credentials, production
	// LE, an ACME email.
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	old := config.FileConfig{
		Issuer: "acme", Domain: "tunnel.example.com",
		ACMEEmail: "ops@example.com", DNSProvider: "dnspod",
		DNSPodID: "old-id-123", DNSPodKey: "old-key-456",
	}
	if err := config.WriteFileConfig(configPath, &old); err != nil {
		t.Fatal(err)
	}

	admin := loginAs(t, srv, st, RoleAdmin)
	// Entering the wizard resets the state and prefills.
	resp, err := admin.Get(srv.URL + "/reconfigure")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/reconfigure/domain" {
		t.Fatalf("GET /reconfigure = %d (%s)", resp.StatusCode, resp.Header.Get("Location"))
	}
	_, body := getWizardPage(t, admin, srv, "/reconfigure/domain")
	if !strings.Contains(body, `value="tunnel.example.com"`) {
		t.Fatalf("domain step %q is not prefilled", body)
	}
	_, body = getWizardPage(t, admin, srv, "/reconfigure/dns")
	if !strings.Contains(body, `data-provider="dnspod" >`) {
		t.Fatalf("dns step %q does not select dnspod", body)
	}
	// The configured credentials render empty with the keep note.
	if !strings.Contains(body, `name="cred_dnspod_id" value=""`) {
		t.Fatalf("dns step %q echoes a credential value", body)
	}
	if !strings.Contains(body, zhCatalog["cred_configured"]) {
		t.Fatalf("dns step %q lacks the configured note", body)
	}
	// Leaving every credential empty keeps the stored values.
	csrf := setupCSRF(t, admin, srv, "/reconfigure/dns")
	resp = form(t, srv, "/reconfigure/dns", url.Values{
		"csrf": {csrf}, "dns_provider": {"dnspod"},
	}, admin)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/reconfigure/email" {
		t.Fatalf("dns step with empty creds = %d (%s), want 303 /reconfigure/email",
			resp.StatusCode, resp.Header.Get("Location"))
	}
	// The email step shows the CA dropdown with the current preset
	// selected and the email prefilled.
	_, body = getWizardPage(t, admin, srv, "/reconfigure/email")
	if !strings.Contains(body, `value="le_production" selected`) {
		t.Fatalf("email step %q does not preselect the current CA", body)
	}
	if !strings.Contains(body, `value="ops@example.com"`) {
		t.Fatalf("email step %q is not prefilled", body)
	}
	// Switching to ZeroSSL requires both EAB credentials.
	csrf = setupCSRF(t, admin, srv, "/reconfigure/email")
	resp = form(t, srv, "/reconfigure/email", url.Values{
		"csrf": {csrf}, "acme_email": {"ops@example.com"}, "ca": {"zerossl"},
	}, admin)
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "err_ca_eab") {
		t.Fatalf("zerossl without EAB = %d (%s)", resp.StatusCode, loc)
	}
	resp = form(t, srv, "/reconfigure/email", url.Values{
		"csrf": {csrf}, "acme_email": {"new@example.com"}, "ca": {"zerossl"},
		"eab_kid": {"kid-abc"}, "eab_hmac_key": {"hmac-def"},
	}, admin)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/reconfigure/confirm" {
		t.Fatalf("email step = %d (%s)", resp.StatusCode, resp.Header.Get("Location"))
	}
	// The confirm page shows the CA name.
	_, body = getWizardPage(t, admin, srv, "/reconfigure/confirm")
	if !strings.Contains(body, "ZeroSSL") {
		t.Fatalf("confirm page %q lacks the CA name", body)
	}
	// A server job waiting out its old backoff must not block the new
	// configuration: apply resets it to run now.
	tomorrow := time.Now().Add(24 * time.Hour).UnixMilli()
	if ok, err := st.SwapMeta(ctx, "server_job:tunnel.example.com", "", "server_x"); err != nil || !ok {
		t.Fatalf("SwapMeta: %v %v", ok, err)
	}
	if _, err := st.AddJob(ctx, store.Job{
		CertificateID: "server_x",
		Kind:          store.JobServer,
		Identifiers:   []string{"tunnel.example.com"},
		CSR:           "csr",
		CreatedAtMS:   100,
	}, tomorrow); err != nil {
		t.Fatalf("AddJob: %v", err)
	}
	csrf = setupCSRF(t, admin, srv, "/reconfigure/confirm")
	resp = form(t, srv, "/reconfigure/apply", url.Values{"csrf": {csrf}}, admin)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("apply = %d, want the restarting page", resp.StatusCode)
	}
	// The written config merges: old credentials kept, ACME fields
	// switched to ZeroSSL, email updated.
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var fc config.FileConfig
	if err := json.Unmarshal(raw, &fc); err != nil {
		t.Fatal(err)
	}
	if fc.DNSPodID != "old-id-123" || fc.DNSPodKey != "old-key-456" {
		t.Fatalf("config file lost the stored credentials: %+v", fc)
	}
	if fc.ACMEURL != "https://acme.zerossl.com/v2/DigitalCertificateServer" ||
		fc.ACMEEABKid != "kid-abc" || fc.ACMEEABHMACKey != "hmac-def" {
		t.Fatalf("config file zerossl fields = %q/%q/%q", fc.ACMEURL, fc.ACMEEABKid, fc.ACMEEABHMACKey)
	}
	if fc.ACMEEmail != "new@example.com" || fc.Domain != "tunnel.example.com" {
		t.Fatalf("config file email/domain = %q/%q", fc.ACMEEmail, fc.Domain)
	}
	if !restarted.Load() {
		// The hook fires in a goroutine after the response; wait briefly.
		deadline := time.Now().Add(2 * time.Second)
		for !restarted.Load() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if !restarted.Load() {
			t.Fatal("the restart hook did not fire")
		}
	}
	// The pending server job was rescheduled to run now.
	schedule, err := st.JobSchedule(ctx, "other-owner", time.Now().UnixMilli(), 10)
	if err != nil || len(schedule) != 1 {
		t.Fatalf("job schedule after reconfigure apply: %+v %v", schedule, err)
	}
	if schedule[0].ReadyAtMS > time.Now().UnixMilli() {
		t.Fatalf("reconfigure apply did not reset the server job's run_at: %d", schedule[0].ReadyAtMS)
	}
	// The audit log carries the reconfigure apply with the actor.
	logs := auditTexts(auditRing)
	if !strings.Contains(logs, "admin audit: reconfigure apply") || !strings.Contains(logs, "actor=admin-user") {
		t.Fatalf("audit ring %q misses the reconfigure apply", logs)
	}
	if !strings.Contains(logs, "server_job=rescheduled") {
		t.Fatalf("audit ring %q misses the forced server-job retry", logs)
	}
}

// TestReconfigureKeepsStoredEAB: switching away from and back to
// ZeroSSL with empty EAB fields keeps the stored EAB credentials.
func TestReconfigureKeepsStoredEAB(t *testing.T) {
	srv, st, configPath, _, _ := newSettingsServer(t, nil)
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	old := config.FileConfig{
		Issuer: "acme", Domain: "tunnel.example.com",
		ACMEEmail: "ops@example.com", DNSProvider: "dnspod",
		DNSPodID: "old-id-123", DNSPodKey: "old-key-456",
		ACMEURL:    "https://acme.zerossl.com/v2/DigitalCertificateServer",
		ACMEEABKid: "stored-kid", ACMEEABHMACKey: "stored-hmac",
	}
	if err := config.WriteFileConfig(configPath, &old); err != nil {
		t.Fatal(err)
	}
	admin := loginAs(t, srv, st, RoleAdmin)
	resp, err := admin.Get(srv.URL + "/reconfigure")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	csrf := setupCSRF(t, admin, srv, "/reconfigure/dns")
	form(t, srv, "/reconfigure/dns", url.Values{"csrf": {csrf}, "dns_provider": {"dnspod"}}, admin).Body.Close()
	// The zerossl preset is preselected and its fields show the
	// configured note.
	_, body := getWizardPage(t, admin, srv, "/reconfigure/email")
	if !strings.Contains(body, `value="zerossl" selected`) {
		t.Fatalf("email step %q does not preselect zerossl", body)
	}
	if !strings.Contains(body, zhCatalog["cred_configured"]) {
		t.Fatalf("email step %q lacks the configured EAB note", body)
	}
	csrf = setupCSRF(t, admin, srv, "/reconfigure/email")
	resp = form(t, srv, "/reconfigure/email", url.Values{
		"csrf": {csrf}, "acme_email": {"ops@example.com"}, "ca": {"zerossl"},
	}, admin)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/reconfigure/confirm" {
		t.Fatalf("zerossl with empty (stored) EAB = %d (%s)", resp.StatusCode, resp.Header.Get("Location"))
	}
	csrf = setupCSRF(t, admin, srv, "/reconfigure/confirm")
	form(t, srv, "/reconfigure/apply", url.Values{"csrf": {csrf}}, admin).Body.Close()
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var fc config.FileConfig
	if err := json.Unmarshal(raw, &fc); err != nil {
		t.Fatal(err)
	}
	if fc.ACMEEABKid != "stored-kid" || fc.ACMEEABHMACKey != "stored-hmac" {
		t.Fatalf("config file eab = %q/%q, want the stored values", fc.ACMEEABKid, fc.ACMEEABHMACKey)
	}
}

func TestReconfigureStatusPageGating(t *testing.T) {
	srv, st, _, _, _ := newSettingsServer(t, nil)
	ctx := context.Background()
	if err := st.SetMeta(ctx, reconfigureMarkerKey, setupMarkerValue); err != nil {
		t.Fatal(err)
	}
	// Anonymous: the page redirects to /login, the JSON 404s.
	anon := anonymousClient(t, srv)
	resp, err := anon.Get(srv.URL + "/reconfigure/status")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("anon status page = %d (%s), want 303 /login", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, err = anon.Get(srv.URL + "/reconfigure/status/json")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("anon status json = %d, want 404", resp.StatusCode)
	}
	// An operator is also refused (the wizard is admin-only).
	ops := loginAs(t, srv, st, RoleOperator)
	resp, err = ops.Get(srv.URL + "/reconfigure/status")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("operator status page = %d, want 403", resp.StatusCode)
	}
	// The admin sees the page with the progress wiring.
	admin := loginAs(t, srv, st, RoleAdmin)
	resp, err = admin.Get(srv.URL + "/reconfigure/status")
	if err != nil {
		t.Fatal(err)
	}
	body := bodyText(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin status page = %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(body, "reconfigure/status/logs") {
		t.Fatalf("status page %q lacks the progress wiring", body)
	}
}
