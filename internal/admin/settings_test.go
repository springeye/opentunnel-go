// The settings page and the reconfiguration wizard (M11): the
// settings summary and its role gate, the manual server certificate
// reissue, the reconfigure wizard's prefill and keep-empty merge, and
// the reconfigure status page's admin gating.
package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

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
		Reissue: func() (bool, error) {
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

	// A second call while the job is pending answers "pending".
	resp = form(t, srv, "/settings/reissue", url.Values{"csrf": {csrf}}, admin)
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || loc != "/settings?reissue=pending" {
		t.Fatalf("second reissue = %d (%s), want 303 pending", resp.StatusCode, loc)
	}
	if n, _ := st.PendingJobCount(ctx); n != 1 {
		t.Fatalf("pending jobs after the second reissue: %d", n)
	}
	// The audit log recorded both attempts with the actor.
	logs := auditTexts(auditRing)
	if !strings.Contains(logs, "admin audit: server cert reissue") || !strings.Contains(logs, "actor=admin-user") {
		t.Fatalf("audit ring %q misses the reissue record", logs)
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
