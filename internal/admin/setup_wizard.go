// The setup wizard's configuration steps (M9, M10): domain, DNS
// provider with its credentials, ACME email, a confirmation summary,
// then the apply that writes data/config.json. They run behind a
// fresh admin session (created in setup.go). The values collected
// here mirror the DNS provider credentials in internal/config one to
// one. Every piece of user-visible text is translated through the
// i18n catalog.
package admin

import (
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/springeye/opentunnel-go/internal/config"
)

// credField is one credential input: the form name, its label key in
// the i18n catalog, and whether it can be left empty. Value holds the
// stashed value when rendering; Label the translated label.
type credField struct {
	Form     string
	LabelKey string
	Label    string
	Value    string
	Optional bool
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

// handleSetupDomain is GET /setup/domain: step 1, the public domain.
func (s *Server) handleSetupDomain(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	s.render(w, http.StatusOK, "setup_domain.html", map[string]any{
		"Layout": s.baseFor(r, s.tr(r, "setup_domain_h"), "/setup/domain"),
		"Step":   1,
		"CSRF":   s.session(r).csrf,
		"Domain": wiz.Domain,
		"Error":  s.trSafe(r, r.URL.Query().Get("error")),
	})
}

// handleSetupDomainPost is POST /setup/domain. skip=1 keeps the
// local issuer (zero configuration) and closes the wizard.
func (s *Server) handleSetupDomainPost(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("skip") == "1" {
		s.wizard(r).Skipped = true
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	domain := strings.ToLower(strings.TrimSpace(r.FormValue("domain")))
	if domain == "" || strings.ContainsAny(domain, " \t/") {
		http.Redirect(w, r, "/setup/domain?error=err_domain", http.StatusSeeOther)
		return
	}
	s.wizard(r).Domain = domain
	http.Redirect(w, r, "/setup/dns", http.StatusSeeOther)
}

// handleSetupDNS is GET /setup/dns: step 2, provider and its
// credentials. The page's small script shows the chosen provider's
// fields.
func (s *Server) handleSetupDNS(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	if wiz.Domain == "" {
		http.Redirect(w, r, "/setup/domain", http.StatusSeeOther)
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
		"Layout":    s.baseFor(r, s.tr(r, "setup_dns_h"), "/setup/dns"),
		"Step":      2,
		"CSRF":      s.session(r).csrf,
		"Providers": providers,
		"Provider":  provider,
		"Domain":    wiz.Domain,
		"Error":     s.trSafe(r, r.URL.Query().Get("error")),
	})
}

// handleSetupDNSPost is POST /setup/dns: validate and stash.
func (s *Server) handleSetupDNSPost(w http.ResponseWriter, r *http.Request) {
	provider := r.FormValue("dns_provider")
	defs, ok := providerFields[provider]
	if !ok {
		http.Redirect(w, r, "/setup/dns?error=err_pick_provider", http.StatusSeeOther)
		return
	}
	fields := map[string]string{}
	for _, def := range defs {
		value := strings.TrimSpace(r.FormValue("cred_" + def.Form))
		if value == "" && !def.Optional {
			http.Redirect(w, r, "/setup/dns?error=err_fill&arg="+def.LabelKey, http.StatusSeeOther)
			return
		}
		fields[def.Form] = value
	}
	wiz := s.wizard(r)
	wiz.Provider = provider
	wiz.Fields = fields
	http.Redirect(w, r, "/setup/email", http.StatusSeeOther)
}

// handleSetupEmail is GET /setup/email: step 3, the ACME contact.
func (s *Server) handleSetupEmail(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	if wiz.Domain == "" || wiz.Provider == "" {
		http.Redirect(w, r, "/setup/domain", http.StatusSeeOther)
		return
	}
	s.render(w, http.StatusOK, "setup_email.html", map[string]any{
		"Layout":  s.baseFor(r, s.tr(r, "setup_email_h"), "/setup/email"),
		"Step":    3,
		"CSRF":    s.session(r).csrf,
		"Email":   wiz.Email,
		"Staging": wiz.Staging,
		"Error":   s.trSafe(r, r.URL.Query().Get("error")),
	})
}

// handleSetupEmailPost is POST /setup/email: validate and stash.
func (s *Server) handleSetupEmailPost(w http.ResponseWriter, r *http.Request) {
	email := strings.TrimSpace(r.FormValue("acme_email"))
	if email == "" || !strings.Contains(email, "@") {
		http.Redirect(w, r, "/setup/email?error=err_email", http.StatusSeeOther)
		return
	}
	wiz := s.wizard(r)
	wiz.Email = email
	wiz.Staging = r.FormValue("staging") == "1"
	http.Redirect(w, r, "/setup/confirm", http.StatusSeeOther)
}

// handleSetupConfirm is GET /setup/confirm: step 4, the summary.
func (s *Server) handleSetupConfirm(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	if wiz.Domain == "" || wiz.Provider == "" {
		http.Redirect(w, r, "/setup/domain", http.StatusSeeOther)
		return
	}
	type summaryRow struct {
		Label string
		Value string
	}
	rows := []summaryRow{
		{s.tr(r, "sum_domain"), wiz.Domain},
		{s.tr(r, "sum_issuer"), s.tr(r, "issuer_acme")},
		{s.tr(r, "sum_directory"), s.tr(r, "directory_production")},
		{s.tr(r, "sum_dns"), wiz.Provider},
		{s.tr(r, "sum_email"), wiz.Email},
	}
	if wiz.Staging {
		rows[2].Value = s.tr(r, "directory_staging")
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
	s.render(w, http.StatusOK, "setup_confirm.html", map[string]any{
		"Layout": s.baseFor(r, s.tr(r, "setup_confirm_h"), "/setup/confirm"),
		"Step":   4,
		"CSRF":   s.session(r).csrf,
		"Rows":   rows,
	})
}

// handleSetupApply is POST /setup/apply: write data/config.json and
// ask the server process to restart itself so the new configuration
// takes effect.
func (s *Server) handleSetupApply(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	if wiz.Domain == "" || wiz.Provider == "" || wiz.Email == "" {
		http.Redirect(w, r, "/setup/domain", http.StatusSeeOther)
		return
	}
	fc := &config.FileConfig{
		Issuer:      "acme",
		Domain:      wiz.Domain,
		ACMEEmail:   wiz.Email,
		DNSProvider: wiz.Provider,
	}
	if wiz.Staging {
		// Let's Encrypt's staging directory: generous rate limits, but
		// the certificates are not browser-trusted (debugging only).
		fc.ACMEURL = letsEncryptStagingDirectory
	}
	for _, def := range providerFields[wiz.Provider] {
		value := wiz.Fields[def.Form]
		switch def.Form {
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
	s.audit(r.Context(), slog.LevelInfo, "setup apply", s.actorName(r), wiz.Domain, "ok", "provider", wiz.Provider)
	// The status page (public, marker-gated) survives the restart:
	// sessions are in-memory and the new process will ask for a fresh
	// sign-in.
	if err := s.store.SetMeta(r.Context(), setupMarkerKey, setupMarkerValue); err != nil {
		slog.Error("setup marker", "err", err)
	}
	s.render(w, http.StatusOK, "setup_restarting.html", map[string]any{
		"Layout":      s.baseFor(r, s.tr(r, "applying_title"), "/setup/apply"),
		"ConfigPath":  s.configFile,
		"WillRestart": s.restart != nil,
	})
	if f, ok := w.(http.Flusher); ok {
		// Push the page out now: the browser still has to fetch this
		// page's stylesheet and script (assets are no-store), and a
		// restart that races the fetch leaves a black-and-white page.
		f.Flush()
	}
	if s.restart != nil {
		s.audit(r.Context(), slog.LevelInfo, "setup restart", s.actorName(r), wiz.Domain, "triggered")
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
