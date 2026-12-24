// The setup wizard's configuration steps (M9).
package admin

import (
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
	"github.com/springeye/opentunnel-go/internal/limits"
	"github.com/springeye/opentunnel-go/internal/logging"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
)

// newWizardServer is a fresh console with the wizard wired to a temp
// config file path and a restart callback.
func newWizardServer(t *testing.T) (*httptest.Server, *http.Client, *store.Store, string, *atomic.Bool) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "admin.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	ring := logging.NewRing(100, "info")
	limiter := limits.New(st, mustProxies(t), 0, 0, 0, 0, 200)
	configPath := filepath.Join(t.TempDir(), "sub", "config.json")
	var restarted atomic.Bool
	srv, err := New(Options{
		Store:      st,
		Tunnels:    service.NewService(st, "localhost"),
		Limits:     limiter,
		Ring:       ring,
		Domain:     "localhost",
		ConfigFile: configPath,
		Restart:    func() { restarted.Store(true) },
	})
	if err != nil {
		t.Fatalf("admin.New: %v", err)
	}
	httpSrv := newTestHTTP(t, srv)
	client := anonymousClient(t, httpSrv)
	return httpSrv, client, st, configPath, &restarted
}

// wizardCSRF fetches a wizard page and returns its form token.
func wizardCSRF(t *testing.T, client *http.Client, srv *httptest.Server, path string) string {
	t.Helper()
	return setupCSRF(t, client, srv, path)
}

// runAccountStep registers the first admin through the wizard.
func runAccountStep(t *testing.T, srv *httptest.Server, client *http.Client) {
	t.Helper()
	csrf := wizardCSRF(t, client, srv, "/setup")
	resp := form(t, srv, "/setup/account", url.Values{
		"csrf": {csrf}, "username": {"root"}, "password": {testPassword}, "confirm": {testPassword},
	}, client)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/setup/domain" {
		t.Fatalf("setup account = %d (%s), want 303 /setup/domain", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestWizardSkipKeepsLocalIssuer(t *testing.T) {
	srv, client, _, _, _ := newWizardServer(t)
	runAccountStep(t, srv, client)
	csrf := wizardCSRF(t, client, srv, "/setup/domain")
	resp := form(t, srv, "/setup/domain", url.Values{"csrf": {csrf}, "skip": {"1"}}, client)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("skip = %d (%s), want 303 /", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// TestWizardDNSStepHiddenProvidersDisabled checks the DNS step renders
// only the selected provider's credential inputs as submittable:
// non-selected providers' fields must be disabled (and required-free
// in the DOM after the page's script toggles them), otherwise the
// browser's native validation blocks submission by trying to focus
// hidden required inputs.
func TestWizardDNSStepHiddenProvidersDisabled(t *testing.T) {
	srv, client, _, _, _ := newWizardServer(t)
	runAccountStep(t, srv, client)

	csrf := wizardCSRF(t, client, srv, "/setup/domain")
	resp := form(t, srv, "/setup/domain", url.Values{"csrf": {csrf}, "domain": {"tunnel.example.com"}}, client)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("domain step = %d", resp.StatusCode)
	}

	resp, err := client.Get(srv.URL + "/setup/dns")
	if err != nil {
		t.Fatal(err)
	}
	body := bodyText(resp)
	resp.Body.Close()

	// The selected provider's fields are enabled and required.
	if !strings.Contains(body, `<fieldset class="provider-fields" data-provider="cloudflare" >`) {
		t.Fatal("cloudflare fieldset not rendered unhidden")
	}
	if !strings.Contains(body, `id="cred_cloudflare_zone_id" name="cred_cloudflare_zone_id" value="" required data-required="1" >`) {
		t.Fatal("selected provider's required field not rendered enabled")
	}
	// Every other provider's fields are hidden AND disabled, with no
	// required attribute the browser would trip over.
	for _, frag := range []string{
		`data-provider="dnspod" hidden>`,
		`id="cred_dnspod_id" name="cred_dnspod_id" value="" required data-required="1" disabled>`,
		`id="cred_dnspod_key" name="cred_dnspod_key" value="" required data-required="1" disabled>`,
	} {
		if !strings.Contains(body, frag) {
			t.Fatalf("hidden provider markup missing %q", frag)
		}
	}
}

func TestWizardFullFlowWritesConfigFile(t *testing.T) {
	srv, client, _, configPath, restarted := newWizardServer(t)
	runAccountStep(t, srv, client)

	// Step: domain.
	csrf := wizardCSRF(t, client, srv, "/setup/domain")
	resp := form(t, srv, "/setup/domain", url.Values{"csrf": {csrf}, "domain": {"Tunnel.Example.com"}}, client)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/setup/dns" {
		t.Fatalf("domain step = %d (%s)", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Step: provider and credentials (the dnspod branch) → the email
	// step follows.
	csrf = wizardCSRF(t, client, srv, "/setup/dns")
	resp = form(t, srv, "/setup/dns", url.Values{
		"csrf":            {csrf},
		"dns_provider":    {"dnspod"},
		"cred_dnspod_id":  {"id-123456"},
		"cred_dnspod_key": {"key-123456"},
	}, client)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/setup/email" {
		t.Fatalf("dns step = %d (%s), want 303 /setup/email", resp.StatusCode, resp.Header.Get("Location"))
	}

	// A missing required credential bounces back with an error.
	csrf = wizardCSRF(t, client, srv, "/setup/dns")
	resp = form(t, srv, "/setup/dns", url.Values{
		"csrf": {csrf}, "dns_provider": {"cloudflare"},
		"cred_cloudflare_zone_id": {"zone-123456"},
	}, client)
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || !strings.Contains(loc, "error=") {
		t.Fatalf("incomplete creds = %d (%s), want an error redirect", resp.StatusCode, loc)
	}
	resp.Body.Close()

	// Step: the ACME contact email.
	csrf = wizardCSRF(t, client, srv, "/setup/email")
	resp = form(t, srv, "/setup/email", url.Values{
		"csrf": {csrf}, "acme_email": {"ops@example.com"}, "ca": {"le_production"},
	}, client)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/setup/confirm" {
		t.Fatalf("email step = %d (%s), want 303 /setup/confirm", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Step: confirm renders the summary.
	csrf = wizardCSRF(t, client, srv, "/setup/confirm")

	// Step: apply — the config file is written and the restart hook fires.
	csrf = wizardCSRF(t, client, srv, "/setup/confirm")
	resp = form(t, srv, "/setup/apply", url.Values{"csrf": {csrf}}, client)
	body := bodyText(resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "restarting") {
		t.Fatalf("apply = %d, want the restarting page", resp.StatusCode)
	}
	// The applying page must carry the shared stylesheet and script
	// (M10 regression: it rendered black-and-white when the restart
	// raced the browser's asset fetches).
	if !strings.Contains(body, `href="/assets/admin.css"`) || !strings.Contains(body, `src="/assets/admin.js"`) {
		t.Fatalf("apply page missing asset links: %q", body)
	}
	if !restarted.Load() {
		// The hook fires in a goroutine after the response; wait briefly.
		deadline := time.Now().Add(2 * time.Second)
		for !restarted.Load() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if !restarted.Load() {
			t.Fatalf("the restart hook did not fire")
		}
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("config file missing: %v", err)
	}
	var fc config.FileConfig
	if err := json.Unmarshal(raw, &fc); err != nil {
		t.Fatalf("config file is not valid JSON: %v", err)
	}
	if fc.Issuer != "acme" || fc.Domain != "tunnel.example.com" {
		t.Fatalf("config file issuer/domain = %s/%s", fc.Issuer, fc.Domain)
	}
	if fc.ACMEEmail != "ops@example.com" || fc.DNSProvider != "dnspod" {
		t.Fatalf("config file acme = %s/%s", fc.ACMEEmail, fc.DNSProvider)
	}
	if fc.DNSPodID != "id-123456" || fc.DNSPodKey != "key-123456" {
		t.Fatalf("config file dnspod = %s/%s", fc.DNSPodID, fc.DNSPodKey)
	}
	if info, err := os.Stat(configPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config file mode = %v (%v), want 600", info.Mode(), err)
	}
	// Without the staging checkbox the production directory applies
	// (no acme_url override in the file).
	if fc.ACMEURL != "" {
		t.Fatalf("config file acme_url = %q, want empty (production)", fc.ACMEURL)
	}
}

// TestWizardCAPresetsWriteACMEFields: the CA step's presets write the
// matching acme_url / EAB fields into the config file (M11; the old
// staging checkbox is the le_staging preset now).
func TestWizardCAPresetsWriteACMEFields(t *testing.T) {
	t.Run("staging preset", func(t *testing.T) {
		srv, client, _, configPath, _ := newWizardServer(t)
		runAccountStep(t, srv, client)

		csrf := wizardCSRF(t, client, srv, "/setup/domain")
		resp := form(t, srv, "/setup/domain", url.Values{"csrf": {csrf}, "domain": {"tunnel.example.com"}}, client)
		resp.Body.Close()

		csrf = wizardCSRF(t, client, srv, "/setup/dns")
		resp = form(t, srv, "/setup/dns", url.Values{
			"csrf":                      {csrf},
			"dns_provider":              {"cloudflare"},
			"cred_cloudflare_zone_id":   {"zone-123456"},
			"cred_cloudflare_api_token": {"token-123456"},
		}, client)
		resp.Body.Close()

		// The email step renders the CA dropdown with the presets.
		csrf = wizardCSRF(t, client, srv, "/setup/email")
		page, err := client.Get(srv.URL + "/setup/email")
		if err != nil {
			t.Fatal(err)
		}
		body := bodyText(page)
		page.Body.Close()
		if !strings.Contains(body, `name="ca"`) || !strings.Contains(body, `value="le_staging"`) {
			t.Fatalf("email step %q lacks the CA dropdown", body)
		}
		resp = form(t, srv, "/setup/email", url.Values{
			"csrf": {csrf}, "acme_email": {"ops@example.com"}, "ca": {"le_staging"},
		}, client)
		resp.Body.Close()
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/setup/confirm" {
			t.Fatalf("email step = %d (%s)", resp.StatusCode, resp.Header.Get("Location"))
		}

		// The review shows the staging directory.
		csrf = wizardCSRF(t, client, srv, "/setup/confirm")
		confirm, err := client.Get(srv.URL + "/setup/confirm")
		if err != nil {
			t.Fatal(err)
		}
		confirmBody := bodyText(confirm)
		confirm.Body.Close()
		if !strings.Contains(confirmBody, "staging") {
			t.Fatalf("confirm page %q lacks the staging directory", confirmBody)
		}

		// Apply: the config file carries the staging acme_url and no
		// EAB credentials.
		csrf = wizardCSRF(t, client, srv, "/setup/confirm")
		resp = form(t, srv, "/setup/apply", url.Values{"csrf": {csrf}}, client)
		resp.Body.Close()
		raw, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatalf("config file missing: %v", err)
		}
		var fc config.FileConfig
		if err := json.Unmarshal(raw, &fc); err != nil {
			t.Fatalf("config file is not valid JSON: %v", err)
		}
		if fc.ACMEURL != "https://acme-staging-v02.api.letsencrypt.org/directory" {
			t.Fatalf("config file acme_url = %q, want the staging directory", fc.ACMEURL)
		}
		if fc.ACMEEABKid != "" || fc.ACMEEABHMACKey != "" {
			t.Fatalf("config file eab = %q/%q, want empty", fc.ACMEEABKid, fc.ACMEEABHMACKey)
		}
	})

	t.Run("zerossl preset requires and writes EAB", func(t *testing.T) {
		srv, client, _, configPath, _ := newWizardServer(t)
		runAccountStep(t, srv, client)

		csrf := wizardCSRF(t, client, srv, "/setup/domain")
		form(t, srv, "/setup/domain", url.Values{"csrf": {csrf}, "domain": {"tunnel.example.com"}}, client).Body.Close()

		csrf = wizardCSRF(t, client, srv, "/setup/dns")
		form(t, srv, "/setup/dns", url.Values{
			"csrf": {csrf}, "dns_provider": {"dnspod"},
			"cred_dnspod_id": {"id-123456"}, "cred_dnspod_key": {"key-123456"},
		}, client).Body.Close()

		csrf = wizardCSRF(t, client, srv, "/setup/email")
		// Missing EAB credentials bounce back with an error.
		resp := form(t, srv, "/setup/email", url.Values{
			"csrf": {csrf}, "acme_email": {"ops@example.com"}, "ca": {"zerossl"},
		}, client)
		if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || !strings.Contains(loc, "err_ca_eab") {
			t.Fatalf("zerossl without EAB = %d (%s), want an error redirect", resp.StatusCode, loc)
		}
		resp.Body.Close()

		resp = form(t, srv, "/setup/email", url.Values{
			"csrf": {csrf}, "acme_email": {"ops@example.com"}, "ca": {"zerossl"},
			"eab_kid": {"kid-abc123"}, "eab_hmac_key": {"hmac-def456"},
		}, client)
		resp.Body.Close()
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/setup/confirm" {
			t.Fatalf("zerossl email step = %d (%s)", resp.StatusCode, resp.Header.Get("Location"))
		}
		csrf = wizardCSRF(t, client, srv, "/setup/confirm")
		form(t, srv, "/setup/apply", url.Values{"csrf": {csrf}}, client).Body.Close()
		raw, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatalf("config file missing: %v", err)
		}
		var fc config.FileConfig
		if err := json.Unmarshal(raw, &fc); err != nil {
			t.Fatalf("config file is not valid JSON: %v", err)
		}
		if fc.ACMEURL != "https://acme.zerossl.com/v2/DigitalCertificateServer" {
			t.Fatalf("config file acme_url = %q, want the ZeroSSL directory", fc.ACMEURL)
		}
		if fc.ACMEEABKid != "kid-abc123" || fc.ACMEEABHMACKey != "hmac-def456" {
			t.Fatalf("config file eab = %q/%q", fc.ACMEEABKid, fc.ACMEEABHMACKey)
		}
	})
}
