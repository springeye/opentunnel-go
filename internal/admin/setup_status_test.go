// The public post-restart status page (M9).
package admin

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/limits"
	"github.com/springeye/opentunnel-go/internal/logging"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
)

func TestSetupStatusGatedByMarker(t *testing.T) {
	srv, client, st := newTestServer(t)
	// Without the marker the page is 404.
	resp, err := client.Get(srv.URL + "/setup/status")
	if err != nil {
		t.Fatalf("GET /setup/status: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /setup/status without marker = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
	// With the pending marker and accounts present, it reports the
	// certificate state.
	if err := st.SetMeta(t.Context(), setupMarkerKey, setupMarkerValue); err != nil {
		t.Fatalf("set marker: %v", err)
	}
	resp, err = client.Get(srv.URL + "/setup/status")
	if err != nil {
		t.Fatalf("GET /setup/status: %v", err)
	}
	body := bodyText(resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "签发证书") {
		t.Fatalf("GET /setup/status = %d %q, want the issuing state", resp.StatusCode, body)
	}
	// The page must come with the shared stylesheet (M10 regression:
	// the applying page rendered black-and-white after the restart).
	if !strings.Contains(body, `href="/assets/admin.css"`) {
		t.Fatalf("GET /setup/status has no stylesheet link: %q", body)
	}
	// A retired marker closes the page again.
	if err := st.SetMeta(t.Context(), setupMarkerKey, "done"); err != nil {
		t.Fatalf("set marker: %v", err)
	}
	resp, err = client.Get(srv.URL + "/setup/status")
	if err != nil {
		t.Fatalf("GET /setup/status: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /setup/status with a done marker = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
}

// TestSetupStatusDoneMarkerWithReadyCertShowsCompletion: after the
// wizard finishes (marker cleared) and the certificate is ready, the
// page is no longer a bare 404 — it renders the completion state with
// the sign-in link, so a manual reload after apply lands somewhere
// useful. The JSON and logs endpoints stay 404 (the poller reads
// that as completion).
func TestSetupStatusDoneMarkerWithReadyCertShowsCompletion(t *testing.T) {
	srv, client, st := newTestServer(t)
	if err := st.SetMeta(t.Context(), setupMarkerKey, "done"); err != nil {
		t.Fatalf("set marker: %v", err)
	}
	if _, err := st.CreateServerCertificate(t.Context(), "localhost", store.ServerCertificate{
		PrivateKey:  "k",
		CSR:         "csr",
		Certificate: "-----BEGIN CERTIFICATE-----",
		Expiry:      "2027-03-24T00:00:00.000Z",
	}, time.Now().UnixMilli()); err != nil {
		t.Fatalf("create server certificate: %v", err)
	}
	resp, err := client.Get(srv.URL + "/setup/status")
	if err != nil {
		t.Fatalf("GET /setup/status: %v", err)
	}
	body := bodyText(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /setup/status = %d, want 200 after completion", resp.StatusCode)
	}
	if !strings.Contains(body, `href="/login"`) || !strings.Contains(body, "登录") {
		t.Fatalf("completion page %q lacks the sign-in link", body)
	}
	// The companion endpoints stay closed: the 404 is the front end's
	// completion signal.
	for _, path := range []string{"/setup/status/json", "/setup/status/logs"} {
		resp, err := client.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", path, resp.StatusCode)
		}
		resp.Body.Close()
	}
}

// TestSetupStatusLogsGatedAndFiltered covers the progress page's log
// tail: the same marker gate as the page, only issuance-related lines,
// and never a credential-bearing one.
func TestSetupStatusLogsGatedAndFiltered(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mustCreateUser(t, st, testUsername, RoleAdmin)
	ring := logging.NewRing(100, "info")
	logger := slog.New(ring.Fanout(slog.NewTextHandler(io.Discard, nil)))
	limiter := limits.New(st, mustProxies(t), 0, 0, 0, 0, 200)
	srv, err := New(Options{
		Store:   st,
		Tunnels: service.NewService(st, "localhost"),
		Limits:  limiter,
		Ring:    ring,
		Domain:  "localhost",
	})
	if err != nil {
		t.Fatalf("admin.New: %v", err)
	}
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)

	// Feed the ring: two issuance lines, one unrelated, one carrying a
	// credential inside an otherwise issuance-shaped line.
	logger.Info("requested a certificate for the API domain", "domain", "tunnel.example.com")
	logger.Info("DNS challenge record created", "provider", "dnspod")
	logger.Info("unrelated: a visitor connected", "ip", "203.0.113.9")
	logger.Info("DNS challenge record created", "provider", "cloudflare", "api_token", "supersecretvalue")
	logger.Error("certificate issuance failed", "err", "ACME order ended in invalid")

	// Without the marker the endpoint is closed like the page.
	resp, err := http.Get(httpSrv.URL + "/setup/status/logs")
	if err != nil {
		t.Fatalf("GET /setup/status/logs: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("logs without marker = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()

	if err := st.SetMeta(t.Context(), setupMarkerKey, setupMarkerValue); err != nil {
		t.Fatalf("set marker: %v", err)
	}
	resp, err = http.Get(httpSrv.URL + "/setup/status/logs")
	if err != nil {
		t.Fatalf("GET /setup/status/logs: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logs with marker = %d, want 200", resp.StatusCode)
	}
	var payload struct {
		Entries []setupLogEntry `json:"entries"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode logs: %v", err)
	}
	if len(payload.Entries) != 3 {
		t.Fatalf("got %d log entries (%+v), want the 3 issuance-related ones", len(payload.Entries), payload.Entries)
	}
	for _, e := range payload.Entries {
		if strings.Contains(e.Line, "supersecretvalue") || strings.Contains(e.Line, "api_token") {
			t.Fatalf("credential leaked through the log endpoint: %q", e.Line)
		}
		if !strings.Contains(e.Line, "certific") && !strings.Contains(e.Line, "challenge") {
			t.Fatalf("unexpected filtered line: %q", e.Line)
		}
	}
	// The incremental fetch: everything after the first entry's seq.
	after := payload.Entries[0].Seq
	resp2, err := http.Get(httpSrv.URL + "/setup/status/logs?after=" + strconv.FormatInt(after, 10))
	if err != nil {
		t.Fatalf("GET logs?after: %v", err)
	}
	defer resp2.Body.Close()
	var payload2 struct {
		Entries []setupLogEntry `json:"entries"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&payload2); err != nil {
		t.Fatalf("decode logs?after: %v", err)
	}
	if len(payload2.Entries) != 2 || payload2.Entries[0].Seq <= after {
		t.Fatalf("logs?after=%d returned %+v, want the 2 newer entries", after, payload2.Entries)
	}
}

func TestSetupStatusReadyShowsExpiry(t *testing.T) {
	srv, client, st := newTestServer(t)
	if err := st.SetMeta(t.Context(), setupMarkerKey, setupMarkerValue); err != nil {
		t.Fatalf("set marker: %v", err)
	}
	if _, err := st.CreateServerCertificate(t.Context(), "localhost", store.ServerCertificate{
		PrivateKey:  "k",
		CSR:         "csr",
		Certificate: "-----BEGIN CERTIFICATE-----",
		Expiry:      "2027-03-24T00:00:00.000Z",
	}, time.Now().UnixMilli()); err != nil {
		t.Fatalf("create server certificate: %v", err)
	}
	resp, err := client.Get(srv.URL + "/setup/status")
	if err != nil {
		t.Fatalf("GET /setup/status: %v", err)
	}
	body := bodyText(resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "2027-03-24") {
		t.Fatalf("GET /setup/status = %d %q, want the ready state with the expiry", resp.StatusCode, body)
	}
	// The ready render leaves the marker pending only until the
	// operator signs in (clearSetupMarker); the page itself 404s
	// once the marker is retired.
	marker, _, err := st.GetMeta(t.Context(), setupMarkerKey)
	if err != nil || marker != setupMarkerValue {
		t.Fatalf("marker after ready render = %q (%v), want still pending", marker, err)
	}
}

// statusJSON decodes one /setup/status/json answer.
type statusJSON struct {
	Phase       string `json:"phase"`
	Expiry      string `json:"expiry"`
	Attempts    int    `json:"attempts"`
	LastError   string `json:"last_error"`
	NextRetryAt int64  `json:"next_retry_at"`
	Pending     int64  `json:"pending"`
	Failed      int64  `json:"failed"`
	Directory   string `json:"directory"`
}

// newStatusServer is a console configured for ACME against the given
// directory URL, with an anonymous client (the status endpoints are
// public while the marker is set).
func newStatusServer(t *testing.T, acmeURL string) (*httptest.Server, *http.Client, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "status.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mustCreateUser(t, st, testUsername, RoleAdmin)
	ring := logging.NewRing(100, "info")
	limiter := limits.New(st, mustProxies(t), 0, 0, 0, 0, 200)
	srv, err := New(Options{
		Store:   st,
		Tunnels: service.NewService(st, "localhost"),
		Limits:  limiter,
		Ring:    ring,
		Domain:  "localhost",
		Issuer:  "acme",
		ACMEURL: acmeURL,
	})
	if err != nil {
		t.Fatalf("admin.New: %v", err)
	}
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)
	return httpSrv, anonymousClient(t, httpSrv), st
}

// seedServerCertificate stores the API domain's record; withCSR is
// the CSR the stored issuance must match.
func seedServerCertificate(t *testing.T, st *store.Store, withCertificate bool) {
	t.Helper()
	cert, expiry := "", ""
	if withCertificate {
		cert, expiry = "-----BEGIN CERTIFICATE-----", "2027-03-24T00:00:00.000Z"
	}
	if _, err := st.CreateServerCertificate(t.Context(), "localhost", store.ServerCertificate{
		PrivateKey:  "k",
		CSR:         "csr",
		Certificate: cert,
		Expiry:      expiry,
	}, time.Now().UnixMilli()); err != nil {
		t.Fatalf("CreateServerCertificate: %v", err)
	}
}

// TestSetupStatusJSONPhasesIsServerTruth: the JSON's terminal states
// are computed from the store — a pending server job is issuing (with
// its attempts, last error and next run-at), a gave-up one is failed,
// and only a stored certificate is ready. The directory (production
// vs staging) travels along.
func TestSetupStatusJSONPhasesIsServerTruth(t *testing.T) {
	srv, client, st := newStatusServer(t, "https://acme-v02.api.letsencrypt.org/directory")
	if err := st.SetMeta(t.Context(), setupMarkerKey, setupMarkerValue); err != nil {
		t.Fatalf("set marker: %v", err)
	}
	seedServerCertificate(t, st, false)

	getJSON := func() statusJSON {
		t.Helper()
		resp, err := client.Get(srv.URL + "/setup/status/json")
		if err != nil {
			t.Fatalf("GET status/json: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET status/json = %d, want 200", resp.StatusCode)
		}
		var payload statusJSON
		if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
			t.Fatalf("decode status/json: %v", err)
		}
		return payload
	}

	// Issuing: a pending server job that failed twice already, next
	// retry in a minute. The runner records attempts/errors through
	// claim + retry, so seed it the same way.
	runAt := time.Now().Add(time.Minute).UnixMilli()
	if _, err := st.AddJob(t.Context(), store.Job{
		CertificateID: "server_x",
		Kind:          store.JobServer,
		Identifiers:   []string{"localhost"},
		CSR:           "csr",
		CreatedAtMS:   time.Now().UnixMilli(),
	}, time.Now().UnixMilli()); err != nil {
		t.Fatalf("AddJob: %v", err)
	}
	if _, err := st.ClaimJob(t.Context(), "server_x", "test-owner", time.Now().UnixMilli()); err != nil {
		t.Fatalf("ClaimJob: %v", err)
	}
	if ok, err := st.RetryJob(t.Context(), "server_x", "test-owner", 2, runAt,
		"connection reset by the ACME peer", time.Now().UnixMilli()); !ok || err != nil {
		t.Fatalf("RetryJob: %v (%v)", ok, err)
	}
	payload := getJSON()
	if payload.Phase != "issuing" || payload.Attempts != 2 ||
		payload.LastError != "connection reset by the ACME peer" ||
		payload.NextRetryAt != runAt || payload.Directory != "production" {
		t.Fatalf("issuing payload = %+v", payload)
	}

	// Failed: the same job gave up. The retry is in the future; claim
	// from past it.
	if _, err := st.ClaimJob(t.Context(), "server_x", "test-owner", runAt+1); err != nil {
		t.Fatalf("ClaimJob (failed state): %v", err)
	}
	if ok, err := st.FinishJob(t.Context(), "server_x", "test-owner", "failed",
		"gave up after the retry window", time.Now().UnixMilli()); !ok || err != nil {
		t.Fatalf("FinishJob: %v (%v)", ok, err)
	}
	payload = getJSON()
	if payload.Phase != "failed" || payload.LastError != "gave up after the retry window" || payload.Attempts != 2 {
		t.Fatalf("failed payload = %+v", payload)
	}

	// Ready: the certificate lands.
	if err := st.SaveServerCertificate(t.Context(), "localhost", store.ServerCertificate{
		CSR:         "csr",
		Certificate: "-----BEGIN CERTIFICATE-----",
		Expiry:      "2027-03-24T00:00:00.000Z",
	}, time.Now().UnixMilli()); err != nil {
		t.Fatalf("SaveServerCertificate: %v", err)
	}
	payload = getJSON()
	if payload.Phase != "ready" || payload.Expiry == "" || payload.Directory != "production" {
		t.Fatalf("ready payload = %+v", payload)
	}
}

// TestSetupStatusJSONDirectoryStaging reports the staging directory.
func TestSetupStatusJSONDirectoryStaging(t *testing.T) {
	srv, client, st := newStatusServer(t, "https://acme-staging-v02.api.letsencrypt.org/directory")
	if err := st.SetMeta(t.Context(), setupMarkerKey, setupMarkerValue); err != nil {
		t.Fatalf("set marker: %v", err)
	}
	resp, err := client.Get(srv.URL + "/setup/status/json")
	if err != nil {
		t.Fatalf("GET status/json: %v", err)
	}
	defer resp.Body.Close()
	var payload statusJSON
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.Directory != "staging" {
		t.Fatalf("directory = %q, want staging", payload.Directory)
	}
}

// TestSetupMarkerClearedOnLogin: the public status endpoints stay up
// until the operator signs in — the login clears the marker.
func TestSetupMarkerClearedOnLogin(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "login.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mustCreateUser(t, st, testUsername, RoleAdmin)
	ring := logging.NewRing(100, "info")
	limiter := limits.New(st, mustProxies(t), 0, 0, 0, 0, 200)
	srv, err := New(Options{
		Store:   st,
		Tunnels: service.NewService(st, "localhost"),
		Limits:  limiter,
		Ring:    ring,
		Domain:  "localhost",
	})
	if err != nil {
		t.Fatalf("admin.New: %v", err)
	}
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)
	client := anonymousClient(t, httpSrv)

	if err := st.SetMeta(t.Context(), setupMarkerKey, setupMarkerValue); err != nil {
		t.Fatalf("set marker: %v", err)
	}
	// The JSON endpoint answers while the marker is pending.
	resp, err := client.Get(httpSrv.URL + "/setup/status/json")
	if err != nil {
		t.Fatalf("GET status/json: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status/json with the marker = %d, want 200", resp.StatusCode)
	}

	// Sign in through the real form.
	csrf := setupCSRF(t, client, httpSrv, "/login")
	resp = form(t, httpSrv, "/login", url.Values{
		"csrf": {csrf}, "username": {testUsername}, "password": {testPassword},
	}, client)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login = %d, want 303", resp.StatusCode)
	}
	marker, _, err := st.GetMeta(t.Context(), setupMarkerKey)
	if err != nil || marker != "done" {
		t.Fatalf("marker after login = %q (%v), want done", marker, err)
	}
	// And the endpoint is closed again.
	resp, err = client.Get(httpSrv.URL + "/setup/status/json")
	if err != nil {
		t.Fatalf("GET status/json after login: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status/json after login = %d, want 404", resp.StatusCode)
	}
}
