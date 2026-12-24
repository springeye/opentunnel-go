// The public post-restart status page (M9).
package admin

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
