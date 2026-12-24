// The setup wizard's configuration steps (M9, M10, M11): domain, DNS
// provider with its credentials, ACME email and certificate
// authority, a confirmation summary, then the apply that writes
// data/config.json. They run behind a fresh admin session (created in
// setup.go). The same pages serve the reconfiguration wizard (M11)
// under /reconfigure: there the forms are prefilled from the current
// config file and credential fields may be left empty to keep the
// stored value (wizardState.Existing). The values collected here
// mirror the DNS provider credentials in internal/config one to one.
// Every piece of user-visible text is translated through the i18n
// catalog.
package admin

import (
	"html/template"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/springeye/opentunnel-go/internal/config"
	"github.com/springeye/opentunnel-go/internal/jobs"
)

// The wizard's two modes.
const (
	modeSetup       = "setup"
	modeReconfigure = "reconfigure"
)

// Certificate authority presets (M11): what the CA step's dropdown
// offers and what each writes into the config file. The ACME account
// key is a plain key: registration happens per process against
// whatever directory is configured (newAccount is idempotent per
// key), so switching CAs — say Let's Encrypt to ZeroSSL — registers
// the same key with the new CA; nothing is skipped because a stored
// key exists.
const (
	caLEProduction  = "le_production"
	caLEStaging     = "le_staging"
	caGTSProduction = "gts_production"
	caGTSStaging    = "gts_staging"
	caZeroSSL       = "zerossl"
	caSSLcom        = "sslcom"
	caCustom        = "custom"
)

// zeroSSLDirectory is ZeroSSL's ACME directory URL.
const zeroSSLDirectory = "https://acme.zerossl.com/v2/DigitalCertificateServer"

// gtsProductionDirectory / gtsStagingDirectory are Google Trust
// Services' ACME directory URLs (EAB required, free via gcloud
// publicca); sslcomDirectory is SSL.com's (EAB required, paid).
const (
	gtsProductionDirectory = "https://dv.acme-v02.api.pki.goog/directory"
	gtsStagingDirectory    = "https://dv.acme-v02.test-api.pki.goog/directory"
	sslcomDirectory        = "https://acme.ssl.com/sslcom-dv/directory"
)

// caNeedsEAB lists the presets whose ACME accounts require external
// account binding: both EAB credentials are mandatory.
var caNeedsEAB = map[string]bool{
	caZeroSSL:       true,
	caGTSProduction: true,
	caGTSStaging:    true,
	caSSLcom:        true,
}

// credField is one credential input: the form name, its label key in
// the i18n catalog, and whether it can be left empty. Value holds the
// stashed value when rendering; Label the translated label.
// Configured (reconfigure only) marks a field whose current config
// value exists but is never echoed: the input stays empty and leaving
// it empty keeps the stored value.
type credField struct {
	Form       string
	LabelKey   string
	Label      string
	Value      string
	Optional   bool
	Configured bool
}

// trField translates one credential definition for the viewer.
func (s *Server) trField(r *http.Request, def credField) credField {
	return credField{
		Form:     "cred_" + def.Form,
		LabelKey: def.LabelKey,
		Label:    s.tr(r, def.LabelKey),
		Optional: def.Optional,
	}
}

// providerFields maps each DNS provider to its credential inputs (the
// same fields the environment variables provide); LabelKey indexes
// the i18n catalog.
var providerFields = map[string][]credField{
	"cloudflare": {
		{Form: "cloudflare_zone_id", LabelKey: "cred_cf_zone"},
		{Form: "cloudflare_api_token", LabelKey: "cred_cf_token"},
	},
	"dnspod": {
		{Form: "dnspod_id", LabelKey: "cred_dnspod_id"},
		{Form: "dnspod_key", LabelKey: "cred_dnspod_key"},
	},
	"aliyun": {
		{Form: "aliyun_access_key_id", LabelKey: "cred_aliyun_id"},
		{Form: "aliyun_access_key_secret", LabelKey: "cred_aliyun_secret"},
	},
	"route53": {
		{Form: "aws_access_key_id", LabelKey: "cred_aws_id"},
		{Form: "aws_secret_access_key", LabelKey: "cred_aws_secret"},
		{Form: "aws_session_token", LabelKey: "cred_aws_token", Optional: true},
		{Form: "aws_route53_hosted_zone_id", LabelKey: "cred_aws_zone"},
	},
	"huawei": {
		{Form: "huawei_access_key", LabelKey: "cred_huawei_ak"},
		{Form: "huawei_secret_key", LabelKey: "cred_huawei_sk"},
		{Form: "huawei_zone_id", LabelKey: "cred_huawei_zone", Optional: true},
	},
	"exec": {
		{Form: "dns_hook", LabelKey: "cred_hook"},
	},
}

// providerNames is the dropdown order.
var providerNames = []string{"cloudflare", "dnspod", "aliyun", "route53", "huawei", "exec"}

// letsEncryptStagingDirectory is the ACME directory the wizard writes
// when the operator asks for the test environment.
const letsEncryptStagingDirectory = "https://acme-staging-v02.api.letsencrypt.org/directory"

// wizard returns the session's wizard state, or an empty one.
func (s *Server) wizard(r *http.Request) *wizardState {
	if sess := s.session(r); sess != nil {
		if sess.wizard == nil {
			sess.wizard = &wizardState{Fields: map[string]string{}}
		}
		return sess.wizard
	}
	return &wizardState{Fields: map[string]string{}}
}

// currentFileConfig reads the server's config file (nil when there is
// none): the reconfiguration wizard's prefill source.
func (s *Server) currentFileConfig() *config.FileConfig {
	if s.configFile == "" {
		return nil
	}
	fc, found, err := config.LoadFileConfig(s.configFile)
	if err != nil || !found {
		return nil
	}
	return fc
}

// fileConfigFields flattens a config file into the wizard's form
// field names (without the cred_ prefix), including the CA fields.
func fileConfigFields(fc *config.FileConfig) map[string]string {
	return map[string]string{
		"dns_hook":                   fc.DNSHook,
		"cloudflare_zone_id":         fc.CloudflareZoneID,
		"cloudflare_api_token":       fc.CloudflareAPIToken,
		"dnspod_id":                  fc.DNSPodID,
		"dnspod_key":                 fc.DNSPodKey,
		"aliyun_access_key_id":       fc.AliyunAccessKeyID,
		"aliyun_access_key_secret":   fc.AliyunAccessKeySecret,
		"aws_access_key_id":          fc.AWSAccessKeyID,
		"aws_secret_access_key":      fc.AWSSecretAccessKey,
		"aws_session_token":          fc.AWSSessionToken,
		"aws_route53_hosted_zone_id": fc.AWSRoute53HostedZoneID,
		"huawei_access_key":          fc.HuaweiAccessKey,
		"huawei_secret_key":          fc.HuaweiSecretKey,
		"huawei_zone_id":             fc.HuaweiZoneID,
		"eab_kid":                    fc.ACMEEABKid,
		"eab_hmac_key":               fc.ACMEEABHMACKey,
		"acme_url":                   fc.ACMEURL,
	}
}

// caPresetOf names the CA preset a config file's ACME settings
// correspond to.
func caPresetOf(fc *config.FileConfig) string {
	u := strings.ToLower(fc.ACMEURL)
	switch {
	case fc.ACMEURL == "":
		return caLEProduction
	case strings.Contains(u, "pki.goog") && strings.Contains(u, "test-api"):
		return caGTSStaging
	case strings.Contains(u, "pki.goog"):
		return caGTSProduction
	case strings.Contains(u, "acme.ssl.com"):
		return caSSLcom
	case strings.Contains(u, "staging"):
		return caLEStaging
	case strings.TrimRight(fc.ACMEURL, "/") == strings.TrimRight(zeroSSLDirectory, "/"):
		return caZeroSSL
	default:
		return caCustom
	}
}

// setCredentialField writes one wizard credential field into the
// config file structure (the mirror of fileConfigFields).
func setCredentialField(fc *config.FileConfig, form, value string) {
	switch form {
	case "cloudflare_zone_id":
		fc.CloudflareZoneID = value
	case "cloudflare_api_token":
		fc.CloudflareAPIToken = value
	case "dnspod_id":
		fc.DNSPodID = value
	case "dnspod_key":
		fc.DNSPodKey = value
	case "aliyun_access_key_id":
		fc.AliyunAccessKeyID = value
	case "aliyun_access_key_secret":
		fc.AliyunAccessKeySecret = value
	case "aws_access_key_id":
		fc.AWSAccessKeyID = value
	case "aws_secret_access_key":
		fc.AWSSecretAccessKey = value
	case "aws_session_token":
		fc.AWSSessionToken = value
	case "aws_route53_hosted_zone_id":
		fc.AWSRoute53HostedZoneID = value
	case "huawei_access_key":
		fc.HuaweiAccessKey = value
	case "huawei_secret_key":
		fc.HuaweiSecretKey = value
	case "huawei_zone_id":
		fc.HuaweiZoneID = value
	case "dns_hook":
		fc.DNSHook = value
	}
}

// applyCAChoice writes the CA preset's fields into the config file:
// the directory URL and the EAB credentials, clearing whatever a
// previous preset left behind.
func applyCAChoice(fc *config.FileConfig, wiz *wizardState) {
	// Merge the EAB credentials first: an empty form value kept the
	// current file's value (wiz.EABKid/EABHMACKey were merged at the
	// CA step for reconfigure; for setup there is nothing to keep).
	switch wiz.CA {
	case caLEStaging:
		fc.ACMEURL = letsEncryptStagingDirectory
		fc.ACMEEABKid, fc.ACMEEABHMACKey = "", ""
	case caGTSProduction:
		fc.ACMEURL = gtsProductionDirectory
		fc.ACMEEABKid, fc.ACMEEABHMACKey = wiz.EABKid, wiz.EABHMACKey
	case caGTSStaging:
		fc.ACMEURL = gtsStagingDirectory
		fc.ACMEEABKid, fc.ACMEEABHMACKey = wiz.EABKid, wiz.EABHMACKey
	case caZeroSSL:
		fc.ACMEURL = zeroSSLDirectory
		fc.ACMEEABKid, fc.ACMEEABHMACKey = wiz.EABKid, wiz.EABHMACKey
	case caSSLcom:
		fc.ACMEURL = sslcomDirectory
		fc.ACMEEABKid, fc.ACMEEABHMACKey = wiz.EABKid, wiz.EABHMACKey
	case caCustom:
		fc.ACMEURL = wiz.CustomURL
		fc.ACMEEABKid, fc.ACMEEABHMACKey = wiz.EABKid, wiz.EABHMACKey
	default: // caLEProduction
		fc.ACMEURL = ""
		fc.ACMEEABKid, fc.ACMEEABHMACKey = "", ""
	}
}

// handleReconfigureStart is GET /reconfigure: build a prefilled
// wizard state from the current config file and enter the domain
// step. Admin-gated (CapSettings).
func (s *Server) handleReconfigureStart(w http.ResponseWriter, r *http.Request) {
	wiz := &wizardState{
		Mode:     modeReconfigure,
		Fields:   map[string]string{},
		Existing: map[string]string{},
	}
	if fc := s.currentFileConfig(); fc != nil {
		wiz.Existing = fileConfigFields(fc)
		wiz.Provider = fc.DNSProvider
		wiz.Email = fc.ACMEEmail
		wiz.CA = caPresetOf(fc)
		wiz.CustomURL = fc.ACMEURL
		if wiz.CA == "" {
			wiz.CA = caLEProduction
		}
	}
	if wiz.Domain == "" {
		wiz.Domain = s.domain
	}
	if wiz.Email == "" {
		wiz.Email = s.acmeEmail
	}
	if wiz.CA == "" {
		wiz.CA = caLEProduction
	}
	if sess := s.session(r); sess != nil {
		sess.wizard = wiz
	}
	http.Redirect(w, r, "/reconfigure/domain", http.StatusSeeOther)
}

// handleSetupDomain is GET /setup/domain: step 1, the public domain.
func (s *Server) handleSetupDomain(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	s.render(w, http.StatusOK, "setup_domain.html", map[string]any{
		"Layout":      s.baseFor(r, s.tr(r, "setup_domain_h"), wiz.base()+"/domain"),
		"Step":        1,
		"CSRF":        s.session(r).csrf,
		"Action":      wiz.base(),
		"Domain":      wiz.Domain,
		"Current":     s.domain,
		"Reconfigure": wiz.Mode == modeReconfigure,
		"Error":       s.trSafe(r, r.URL.Query().Get("error")),
	})
}

// handleSetupDomainPost is POST /setup/domain. skip=1 keeps the
// local issuer (zero configuration) and closes the wizard.
func (s *Server) handleSetupDomainPost(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("skip") == "1" {
		wiz := s.wizard(r)
		wiz.Skipped = true
		if wiz.Mode == modeReconfigure {
			http.Redirect(w, r, "/settings", http.StatusSeeOther)
		} else {
			http.Redirect(w, r, "/", http.StatusSeeOther)
		}
		return
	}
	wiz := s.wizard(r)
	domain := strings.ToLower(strings.TrimSpace(r.FormValue("domain")))
	if domain == "" || strings.ContainsAny(domain, " \t/") {
		http.Redirect(w, r, wiz.base()+"/domain?error=err_domain", http.StatusSeeOther)
		return
	}
	wiz.Domain = domain
	http.Redirect(w, r, wiz.base()+"/dns", http.StatusSeeOther)
}

// handleSetupDNS is GET /setup/dns: step 2, provider and its
// credentials. The page's small script shows the chosen provider's
// fields. In reconfigure mode the fields configured in the current
// config file render empty with a "configured" note and may be left
// empty to keep the stored value.
func (s *Server) handleSetupDNS(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	if wiz.Domain == "" {
		http.Redirect(w, r, wiz.base()+"/domain", http.StatusSeeOther)
		return
	}
	provider := wiz.Provider
	if provider == "" {
		provider = "cloudflare"
	}
	fields := map[string][]credField{}
	for name, defs := range providerFields {
		shown := make([]credField, len(defs))
		for i, def := range defs {
			shown[i] = s.trField(r, def)
			if wiz.Fields != nil {
				shown[i].Value = wiz.Fields[def.Form]
			}
			if wiz.Mode == modeReconfigure && wiz.Existing[def.Form] != "" {
				shown[i].Configured = true
			}
		}
		fields[name] = shown
	}
	// The template iterates the dropdown order and looks the fields up.
	type providerView struct {
		Name     string
		Selected bool
		Fields   []credField
	}
	var providers []providerView
	for _, name := range providerNames {
		providers = append(providers, providerView{
			Name:     name,
			Selected: name == provider,
			Fields:   fields[name],
		})
	}
	s.render(w, http.StatusOK, "setup_dns.html", map[string]any{
		"Layout":    s.baseFor(r, s.tr(r, "setup_dns_h"), wiz.base()+"/dns"),
		"Step":      2,
		"CSRF":      s.session(r).csrf,
		"Action":    wiz.base(),
		"Providers": providers,
		"Provider":  provider,
		"Domain":    wiz.Domain,
		"Error":     s.trSafe(r, r.URL.Query().Get("error")),
	})
}

// handleSetupDNSPost is POST /setup/dns: validate and stash. In
// reconfigure mode an empty field falls back to the current config
// file's value (leave empty to keep).
func (s *Server) handleSetupDNSPost(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	provider := r.FormValue("dns_provider")
	defs, ok := providerFields[provider]
	if !ok {
		http.Redirect(w, r, wiz.base()+"/dns?error=err_pick_provider", http.StatusSeeOther)
		return
	}
	fields := map[string]string{}
	for _, def := range defs {
		value := strings.TrimSpace(r.FormValue("cred_" + def.Form))
		if value == "" {
			// Keep the stored value when there is one (reconfigure).
			value = wiz.Existing[def.Form]
		}
		if value == "" && !def.Optional {
			http.Redirect(w, r, wiz.base()+"/dns?error=err_fill&arg="+def.LabelKey, http.StatusSeeOther)
			return
		}
		fields[def.Form] = value
	}
	wiz.Provider = provider
	wiz.Fields = fields
	http.Redirect(w, r, wiz.base()+"/email", http.StatusSeeOther)
}

// handleSetupEmail is GET /setup/email: step 3, the ACME contact and
// the certificate authority (M11 CA presets; the old staging checkbox
// is the le_staging preset now).
func (s *Server) handleSetupEmail(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	if wiz.Domain == "" || wiz.Provider == "" {
		http.Redirect(w, r, wiz.base()+"/domain", http.StatusSeeOther)
		return
	}
	ca := wiz.CA
	if ca == "" {
		ca = caLEProduction
	}
	eabKid := credField{Form: "cred_eab_kid", Label: s.tr(r, "cred_eab_kid")}
	eabKey := credField{Form: "cred_eab_hmac_key", Label: s.tr(r, "cred_eab_hmac")}
	if wiz.EABKid != "" {
		eabKid.Value = wiz.EABKid
	}
	if wiz.EABHMACKey != "" {
		eabKey.Value = wiz.EABHMACKey
	}
	if wiz.Mode == modeReconfigure {
		eabKid.Configured = wiz.Existing["eab_kid"] != ""
		eabKey.Configured = wiz.Existing["eab_hmac_key"] != ""
	}
	customURL := wiz.CustomURL
	if customURL == "" && wiz.CA == caCustom {
		customURL = wiz.Existing["acme_url"]
	}
	type caView struct {
		Name     string
		Selected bool
	}
	var cas []caView
	for _, name := range []string{caLEProduction, caLEStaging, caGTSProduction, caGTSStaging, caZeroSSL, caSSLcom, caCustom} {
		cas = append(cas, caView{Name: name, Selected: name == ca})
	}
	// The EAB fieldset serves every preset that needs external account
	// binding (ZeroSSL, both GTS, SSL.com); each shows its own hint.
	type caHint struct {
		CA       string
		Hint     string
		Selected bool
	}
	var hints []caHint
	for _, name := range []string{caZeroSSL, caGTSProduction, caGTSStaging, caSSLcom} {
		key := "ca_" + name + "_hint"
		if name == caZeroSSL {
			key = "ca_zerossl_hint" // existing key
		}
		hints = append(hints, caHint{CA: name, Hint: s.tr(r, key), Selected: name == ca})
	}
	s.render(w, http.StatusOK, "setup_email.html", map[string]any{
		"Layout":     s.baseFor(r, s.tr(r, "email_ca_h"), wiz.base()+"/email"),
		"Step":       3,
		"CSRF":       s.session(r).csrf,
		"Action":     wiz.base(),
		"Email":      wiz.Email,
		"CAs":        cas,
		"CA":         ca,
		"EABKid":     eabKid,
		"EABKey":     eabKey,
		"EABShown":   caNeedsEAB[ca],
		"EABName":    s.tr(r, caDisplayName(ca)),
		"EABHints":   hints,
		"CustomURL":  customURL,
		"Error":      s.trSafe(r, r.URL.Query().Get("error")),
	})
}

// handleSetupEmailPost is POST /setup/email: validate and stash the
// contact and the CA choice. ZeroSSL requires both EAB credentials;
// a custom CA requires its directory URL. Empty EAB fields keep the
// current config file's values in reconfigure mode.
func (s *Server) handleSetupEmailPost(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	email := strings.TrimSpace(r.FormValue("acme_email"))
	if email == "" || !strings.Contains(email, "@") {
		http.Redirect(w, r, wiz.base()+"/email?error=err_email", http.StatusSeeOther)
		return
	}
	ca := r.FormValue("ca")
	switch ca {
	case caLEProduction, caLEStaging, caGTSProduction, caGTSStaging, caZeroSSL, caSSLcom, caCustom:
	default:
		http.Redirect(w, r, wiz.base()+"/email?error=err_pick_ca", http.StatusSeeOther)
		return
	}
	eabKid := strings.TrimSpace(r.FormValue("eab_kid"))
	if eabKid == "" {
		eabKid = wiz.Existing["eab_kid"]
	}
	eabKey := strings.TrimSpace(r.FormValue("eab_hmac_key"))
	if eabKey == "" {
		eabKey = wiz.Existing["eab_hmac_key"]
	}
	customURL := strings.TrimSpace(r.FormValue("acme_url"))
	switch ca {
	case caCustom:
		if customURL == "" || !strings.HasPrefix(customURL, "https://") {
			http.Redirect(w, r, wiz.base()+"/email?error=err_ca_url", http.StatusSeeOther)
			return
		}
	}
	if caNeedsEAB[ca] && (eabKid == "" || eabKey == "") {
		http.Redirect(w, r, wiz.base()+"/email?error=err_ca_eab", http.StatusSeeOther)
		return
	}
	wiz.Email = email
	wiz.CA = ca
	wiz.Staging = ca == caLEStaging // legacy field, kept in sync
	wiz.EABKid, wiz.EABHMACKey = eabKid, eabKey
	wiz.CustomURL = customURL
	http.Redirect(w, r, wiz.base()+"/confirm", http.StatusSeeOther)
}

// caDisplayName is the i18n key naming a CA preset.
func caDisplayName(ca string) string {
	switch ca {
	case caLEStaging:
		return "ca_le_staging"
	case caGTSProduction:
		return "ca_gts_production"
	case caGTSStaging:
		return "ca_gts_staging"
	case caZeroSSL:
		return "ca_zerossl"
	case caSSLcom:
		return "ca_sslcom"
	case caCustom:
		return "ca_custom"
	default:
		return "ca_le_production"
	}
}

// handleSetupConfirm is GET /setup/confirm: step 4, the summary.
func (s *Server) handleSetupConfirm(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	if wiz.Domain == "" || wiz.Provider == "" {
		http.Redirect(w, r, wiz.base()+"/domain", http.StatusSeeOther)
		return
	}
	type summaryRow struct {
		Label string
		Value string
	}
	ca := wiz.CA
	if ca == "" {
		ca = caLEProduction
	}
	rows := []summaryRow{
		{s.tr(r, "sum_domain"), wiz.Domain},
		{s.tr(r, "sum_issuer"), s.tr(r, "issuer_acme")},
		{s.tr(r, "ca_label"), s.tr(r, caDisplayName(ca))},
		{s.tr(r, "sum_dns"), wiz.Provider},
		{s.tr(r, "sum_email"), wiz.Email},
	}
	if wiz.CustomURL != "" && ca == caCustom {
		rows[2].Value = s.tr(r, "ca_custom") + " — " + wiz.CustomURL
	}
	// The credential fields in a stable order, values masked.
	defs := append([]credField{}, providerFields[wiz.Provider]...)
	sort.Slice(defs, func(i, j int) bool { return defs[i].Form < defs[j].Form })
	for _, def := range defs {
		value := wiz.Fields[def.Form]
		display := s.tr(r, "set")
		if value == "" {
			display = s.tr(r, "unset")
		} else if def.Form != "dns_hook" && def.Form != "aws_route53_hosted_zone_id" && def.Form != "huawei_zone_id" {
			// Mask secret-looking values except for hook/zone identifiers.
			if len(value) > 6 {
				display = value[:3] + "…" + value[len(value)-3:]
			}
		} else {
			display = value
		}
		rows = append(rows, summaryRow{Label: s.tr(r, def.LabelKey), Value: display})
	}
	if caNeedsEAB[ca] {
		for label, value := range map[string]string{
			s.tr(r, "cred_eab_kid"):  wiz.EABKid,
			s.tr(r, "cred_eab_hmac"): wiz.EABHMACKey,
		} {
			display := s.tr(r, "set")
			if value == "" {
				display = s.tr(r, "unset")
			} else if len(value) > 6 {
				display = value[:3] + "…" + value[len(value)-3:]
			}
			rows = append(rows, summaryRow{Label: label, Value: display})
		}
	}
	// The reconfiguration's one-way door: changing the domain
	// invalidates every existing tunnel hostname.
	data := map[string]any{
		"Layout": s.baseFor(r, s.tr(r, "setup_confirm_h"), wiz.base()+"/confirm"),
		"Step":   4,
		"CSRF":   s.session(r).csrf,
		"Action": wiz.base(),
		"Rows":   rows,
	}
	if wiz.Mode == modeReconfigure && wiz.Domain != strings.ToLower(s.domain) {
		data["DomainChanged"] = true
	}
	s.render(w, http.StatusOK, "setup_confirm.html", data)
}

// handleSetupApply is POST /setup/apply: write data/config.json and
// ask the server process to restart itself so the new configuration
// takes effect. The reconfigure variant starts from the current file
// so values the wizard left empty (and the fields it never collects,
// like admin_listen) survive; credentials from the form override.
func (s *Server) handleSetupApply(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	if wiz.Domain == "" || wiz.Provider == "" || wiz.Email == "" {
		http.Redirect(w, r, wiz.base()+"/domain", http.StatusSeeOther)
		return
	}
	fc := &config.FileConfig{}
	if wiz.Mode == modeReconfigure {
		if old := s.currentFileConfig(); old != nil {
			fc = old
		}
	}
	fc.Issuer = "acme"
	fc.Domain = wiz.Domain
	fc.ACMEEmail = wiz.Email
	fc.DNSProvider = wiz.Provider
	for form, value := range wiz.Fields {
		setCredentialField(fc, form, value)
	}
	applyCAChoice(fc, wiz)
	if s.configFile == "" {
		http.Error(w, "no config file path configured", http.StatusInternalServerError)
		return
	}
	if err := config.WriteFileConfig(s.configFile, fc); err != nil {
		http.Error(w, "writing the config file failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	// Audit the apply without any credential value: provider name and
	// domain only.
	action := "setup apply"
	if wiz.Mode == modeReconfigure {
		action = "reconfigure apply"
	}
	attrs := []any{"provider", wiz.Provider}
	// A reconfiguration (a CA, credential or domain switch) must not
	// be blocked by the old server job's retry backoff: reset it to
	// run now; the restarted runner picks it up at once and builds
	// its order against the new configuration.
	if wiz.Mode == modeReconfigure && jobs.ForcePendingServerJob(s.store, s.domain, time.Now().UnixMilli()) {
		attrs = append(attrs, "server_job", "rescheduled")
	}
	s.audit(r.Context(), slog.LevelInfo, action, s.actorName(r), wiz.Domain, "ok", attrs...)
	// The status page (gated by its marker) survives the restart:
	// sessions are in-memory and the new process will ask for a fresh
	// sign-in (the reconfigure status page then wants one).
	markerKey := setupMarkerKey
	if wiz.Mode == modeReconfigure {
		markerKey = reconfigureMarkerKey
	}
	if err := s.store.SetMeta(r.Context(), markerKey, setupMarkerValue); err != nil {
		slog.Error("setup marker", "err", err)
	}
	s.render(w, http.StatusOK, "setup_restarting.html", map[string]any{
		"Layout":      s.baseFor(r, s.tr(r, "applying_title"), wiz.base()+"/apply"),
		"ConfigPath":  s.configFile,
		"WillRestart": s.restart != nil,
		"StatusPath":  template.JS(strconv.Quote(wiz.base() + "/status/json")),
	})
	if f, ok := w.(http.Flusher); ok {
		// Push the page out now: the browser still has to fetch this
		// page's stylesheet and script (assets are no-store), and a
		// restart that races the fetch leaves a black-and-white page.
		f.Flush()
	}
	if s.restart != nil {
		s.audit(r.Context(), slog.LevelInfo, action+" restart", s.actorName(r), wiz.Domain, "triggered")
		// Re-exec the server with the new configuration, but give the
		// browser a moment to pull the page's assets first — killing
		// the process the instant the response is written loses the
		// CSS/JS requests and renders the applying page unstyled.
		go func() {
			time.Sleep(1500 * time.Millisecond)
			s.restart()
		}()
	}
}
