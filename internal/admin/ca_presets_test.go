// The extended CA presets (GTS production / GTS staging / SSL.com):
// preset recognition from a config file, the fields each preset
// writes (with EAB residue cleanup), the form validation, and the
// dropdown rendering.
package admin

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/springeye/opentunnel-go/internal/config"
)

func TestCAPresetOfRecognizesThePresets(t *testing.T) {
	cases := []struct {
		url  string
		want string
	}{
		{"", caLEProduction},
		{"https://acme-staging-v02.api.letsencrypt.org/directory", caLEStaging},
		{"https://dv.acme-v02.api.pki.goog/directory", caGTSProduction},
		{"https://dv.acme-v02.test-api.pki.goog/directory", caGTSStaging},
		{"https://acme.ssl.com/sslcom-dv/directory", caSSLcom},
		{"https://acme.zerossl.com/v2/DigitalCertificateServer", caZeroSSL},
		{"https://acme.example.internal/directory", caCustom},
		// Mixed case in a stored URL still recognizes the preset.
		{"https://DV.ACME-V02.API.PKI.GOOG/directory", caGTSProduction},
	}
	for _, c := range cases {
		if got := caPresetOf(&config.FileConfig{ACMEURL: c.url}); got != c.want {
			t.Fatalf("caPresetOf(%q) = %q, want %q", c.url, got, c.want)
		}
	}
}

func TestApplyCAChoiceWritesTheNewPresets(t *testing.T) {
	cases := []struct {
		ca  string
		url string
	}{
		{caGTSProduction, gtsProductionDirectory},
		{caGTSStaging, gtsStagingDirectory},
		{caSSLcom, sslcomDirectory},
	}
	for _, c := range cases {
		fc := &config.FileConfig{
			ACMEURL:        zeroSSLDirectory, // a previous preset's residue
			ACMEEABKid:     "old-kid",
			ACMEEABHMACKey: "old-hmac",
		}
		wiz := &wizardState{CA: c.ca, EABKid: "kid-1", EABHMACKey: "hmac-1"}
		applyCAChoice(fc, wiz)
		if fc.ACMEURL != c.url {
			t.Fatalf("%s: acme_url = %q, want %q", c.ca, fc.ACMEURL, c.url)
		}
		if fc.ACMEEABKid != "kid-1" || fc.ACMEEABHMACKey != "hmac-1" {
			t.Fatalf("%s: eab = %q/%q, want the new credentials", c.ca, fc.ACMEEABKid, fc.ACMEEABHMACKey)
		}
	}
}

func TestApplyCAChoiceClearsEABResidue(t *testing.T) {
	for _, ca := range []string{caLEProduction, caLEStaging} {
		fc := &config.FileConfig{
			ACMEURL:        zeroSSLDirectory,
			ACMEEABKid:     "residue-kid",
			ACMEEABHMACKey: "residue-hmac",
		}
		applyCAChoice(fc, &wizardState{CA: ca})
		if fc.ACMEEABKid != "" || fc.ACMEEABHMACKey != "" {
			t.Fatalf("%s: eab = %q/%q, want cleared", ca, fc.ACMEEABKid, fc.ACMEEABHMACKey)
		}
	}
}

func TestSetupEmailValidatesTheNewPresetsAndRendersSevenOptions(t *testing.T) {
	srv, client, _, configPath, _ := newWizardServer(t)
	runAccountStep(t, srv, client)

	csrf := wizardCSRF(t, client, srv, "/setup/domain")
	form(t, srv, "/setup/domain", url.Values{"csrf": {csrf}, "domain": {"tunnel.example.com"}}, client).Body.Close()

	csrf = wizardCSRF(t, client, srv, "/setup/dns")
	form(t, srv, "/setup/dns", url.Values{
		"csrf": {csrf}, "dns_provider": {"dnspod"},
		"cred_dnspod_id": {"id-123456"}, "cred_dnspod_key": {"key-123456"},
	}, client).Body.Close()

	// The dropdown lists all seven presets, in order.
	csrf = wizardCSRF(t, client, srv, "/setup/email")
	page, err := client.Get(srv.URL + "/setup/email")
	if err != nil {
		t.Fatal(err)
	}
	body := bodyText(page)
	page.Body.Close()
	order := []string{"le_production", "le_staging", "gts_production", "gts_staging", "zerossl", "sslcom", "custom"}
	last := -1
	for _, name := range order {
		want := `value="` + name + `"`
		at := strings.Index(body, want)
		if at < 0 {
			t.Fatalf("email step misses the %s option", name)
		}
		if at <= last {
			t.Fatalf("dropdown order broken at %s", name)
		}
		last = at
	}
	// Each EAB preset renders its own hint.
	for _, hint := range []string{"data-hint-for=\"zerossl\"", "data-hint-for=\"gts_production\"", "data-hint-for=\"gts_staging\"", "data-hint-for=\"sslcom\""} {
		if !strings.Contains(body, hint) {
			t.Fatalf("email step misses %s", hint)
		}
	}

	// Each new preset requires both EAB credentials; without them the
	// form bounces back with the EAB error.
	for _, ca := range []string{"gts_production", "gts_staging", "sslcom"} {
		resp := form(t, srv, "/setup/email", url.Values{
			"csrf": {csrf}, "acme_email": {"ops@example.com"}, "ca": {ca},
		}, client)
		loc := resp.Header.Get("Location")
		resp.Body.Close()
		if resp.StatusCode != http.StatusSeeOther || !strings.Contains(loc, "err_ca_eab") {
			t.Fatalf("%s without EAB = %d (%s), want an error redirect", ca, resp.StatusCode, loc)
		}
	}

	// With EAB the gts_production preset goes through and applies.
	resp := form(t, srv, "/setup/email", url.Values{
		"csrf": {csrf}, "acme_email": {"ops@example.com"}, "ca": {"gts_production"},
		"eab_kid": {"gts-kid-1"}, "eab_hmac_key": {"gts-hmac-1"},
	}, client)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/setup/confirm" {
		t.Fatalf("gts_production email step = %d (%s)", resp.StatusCode, resp.Header.Get("Location"))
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
	if fc.ACMEURL != gtsProductionDirectory {
		t.Fatalf("config file acme_url = %q, want the GTS production directory", fc.ACMEURL)
	}
	if fc.ACMEEABKid != "gts-kid-1" || fc.ACMEEABHMACKey != "gts-hmac-1" {
		t.Fatalf("config file eab = %q/%q", fc.ACMEEABKid, fc.ACMEEABHMACKey)
	}
}
