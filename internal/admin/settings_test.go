// The settings page (M11): the config summary and its role gate
// (operator and viewer never see the page or the nav item).
package admin

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/springeye/opentunnel-go/internal/limits"
	"github.com/springeye/opentunnel-go/internal/logging"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
)

// newSettingsServer builds a console with an ACME issuer and a config
// file path, with an admin, an operator and a viewer ready to log in.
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
		Restart:      func() { restarted.Store(true) },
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
