// The setup wizard's configuration steps (M9): domain, DNS provider
// with its credentials, ACME email, a confirmation summary, then the
// apply that writes data/config.json. They run behind a fresh admin
// session (created in setup.go). The values collected here mirror the
// DNS provider credentials in internal/config one to one.
package admin

import (
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/springeye/opentunnel-go/internal/config"
)

// credField is one credential input: the form name, its label, and
// whether it can be left empty. Value holds the stashed value when
// rendering.
type credField struct {
	Form     string
	Label    string
	Value    string
	Optional bool
}

// providerFields maps each DNS provider to its credential inputs (the
// same fields the environment variables provide).
var providerFields = map[string][]credField{
	"cloudflare": {
		{"cloudflare_zone_id", "Zone ID", "cloudflare_zone_id", false},
		{"cloudflare_api_token", "API token (Zone:DNS:Edit)", "cloudflare_api_token", false},
	},
	"dnspod": {
		{"dnspod_id", "Token ID", "dnspod_id", false},
		{"dnspod_key", "Token key", "dnspod_key", false},
	},
	"aliyun": {
		{"aliyun_access_key_id", "AccessKey ID", "aliyun_access_key_id", false},
		{"aliyun_access_key_secret", "AccessKey secret", "aliyun_access_key_secret", false},
	},
	"route53": {
		{"aws_access_key_id", "AccessKey ID", "aws_access_key_id", false},
		{"aws_secret_access_key", "Secret access key", "aws_secret_access_key", false},
		{"aws_session_token", "Session token", "aws_session_token", true},
		{"aws_route53_hosted_zone_id", "Hosted zone ID", "aws_route53_hosted_zone_id", false},
	},
	"huawei": {
		{"huawei_access_key", "Access key (AK)", "huawei_access_key", false},
		{"huawei_secret_key", "Secret key (SK)", "huawei_secret_key", false},
		{"huawei_zone_id", "Zone ID", "huawei_zone_id", true},
	},
	"exec": {
		{"dns_hook", "Hook executable (runs as <hook> create|delete <name> <value>)", "dns_hook", false},
	},
}

// providerNames is the dropdown order.
var providerNames = []string{"cloudflare", "dnspod", "aliyun", "route53", "huawei", "exec"}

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

// handleSetupDomain is GET /setup/domain: step 2, the public domain.
func (s *Server) handleSetupDomain(w http.ResponseWriter, r *http.Request) {
	wiz := s.wizard(r)
	s.render(w, http.StatusOK, "setup_domain.html", map[string]any{
		"Layout": s.baseFor(r, "Setup: domain", "/setup/domain"),
		"CSRF":   s.session(r).csrf,
		"Domain": wiz.Domain,
		"Error":  r.URL.Query().Get("error"),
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
		http.Redirect(w, r, "/setup/domain?error="+url.QueryEscape("enter the server's public domain"), http.StatusSeeOther)
		return
	}
	s.wizard(r).Domain = domain
	http.Redirect(w, r, "/setup/dns", http.StatusSeeOther)
}

// handleSetupDNS is GET /setup/dns: step 3, provider, credentials,
// email. The page's small script shows the chosen provider's fields.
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
		copy(shown, defs)
		for i := range shown {
			shown[i].Form = "cred_" + shown[i].Form
			if wiz.Fields != nil {
				shown[i].Value = wiz.Fields[strings.TrimPrefix(shown[i].Form, "cred_")]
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
		"Layout":    s.baseFor(r, "Setup: certificate issuance", "/setup/dns"),
		"CSRF":      s.session(r).csrf,
		"Providers": providers,
		"Provider":  provider,
		"Email":     wiz.Email,
		"Error":     r.URL.Query().Get("error"),
	})
}

// handleSetupDNSPost is POST /setup/dns: validate and stash.
func (s *Server) handleSetupDNSPost(w http.ResponseWriter, r *http.Request) {
	provider := r.FormValue("dns_provider")
	if _, ok := providerFields[provider]; !ok {
		http.Redirect(w, r, "/setup/dns?error="+url.QueryEscape("pick a DNS provider"), http.StatusSeeOther)
		return
	}
	fields := map[string]string{}
	for _, def := range providerFields[provider] {
		value := strings.TrimSpace(r.FormValue("cred_" + def.Form))
		if value == "" && !def.Optional {
			http.Redirect(w, r, "/setup/dns?error="+url.QueryEscape("fill in "+def.Label), http.StatusSeeOther)
			return
		}
		fields[def.Form] = value
	}
	email := strings.TrimSpace(r.FormValue("acme_email"))
	if email == "" || !strings.Contains(email, "@") {
		http.Redirect(w, r, "/setup/dns?error="+url.QueryEscape("enter the ACME contact email"), http.StatusSeeOther)
		return
	}
	wiz := s.wizard(r)
	wiz.Provider = provider
	wiz.Fields = fields
	wiz.Email = email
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
		{"Domain", wiz.Domain},
		{"Issuer", "acme (Let's Encrypt by default)"},
		{"DNS provider", wiz.Provider},
		{"ACME email", wiz.Email},
	}
	// The credential fields in a stable order, values masked.
	defs := append([]credField{}, providerFields[wiz.Provider]...)
	sort.Slice(defs, func(i, j int) bool { return defs[i].Form < defs[j].Form })
	for _, def := range defs {
		value := wiz.Fields[def.Form]
		display := "set"
		if value == "" {
			display = "(empty)"
		} else if def.Form != "dns_hook" && def.Form != "aws_route53_hosted_zone_id" && def.Form != "huawei_zone_id" {
			// Mask secret-looking values except for hook/zone identifiers.
			if len(value) > 6 {
				display = value[:3] + "…" + value[len(value)-3:]
			}
		} else {
			display = value
		}
		rows = append(rows, summaryRow{Label: def.Label, Value: display})
	}
	s.render(w, http.StatusOK, "setup_confirm.html", map[string]any{
		"Layout": s.baseFor(r, "Setup: confirm", "/setup/confirm"),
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
		"Layout":      s.baseFor(r, "Setup: applying", "/setup/apply"),
		"ConfigPath":  s.configFile,
		"WillRestart": s.restart != nil,
	})
	if s.restart != nil {
		// The response is out; re-exec the server with the new
		// configuration (the restart hook shuts down gracefully
		// first, so this must run after the response is written).
		s.audit(r.Context(), slog.LevelInfo, "setup restart", s.actorName(r), wiz.Domain, "triggered")
		go s.restart()
	}
}
