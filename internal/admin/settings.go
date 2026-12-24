// The settings page (M11): the server configuration's summary, with
// the entry into the reconfiguration wizard (the manual certificate
// reissue lands with its own commit). Admin-only (CapSettings). The
// summary reads the effective configuration the console was built
// with plus the stored server certificate.
package admin

import (
	"net/http"
	"strings"
)

// settingsRow is one summary line of the settings page.
type settingsRow struct {
	Label string
	Value string
	// Badge, when set, renders the value as a highlighted badge
	// (production/staging, the certificate state).
	Badge  string
	IsWarn bool
}

// handleSettings is GET /settings.
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	tr := func(key string) string { return s.tr(r, key) }
	rows := []settingsRow{
		{Label: tr("sum_domain"), Value: s.domain},
	}
	// Issuer and certificate authority: the badge names the ACME
	// directory (production/staging); under ISSUER=local there is
	// nothing to badge.
	if s.issuer == "acme" {
		rows = append(rows, settingsRow{Label: tr("sum_issuer"), Value: tr("issuer_acme_mode")})
		dir := tr("directory_production")
		badge := "production"
		if s.acmeDirectory() == "staging" {
			dir = tr("directory_staging")
			badge = "staging"
		}
		rows = append(rows, settingsRow{Label: tr("sum_directory"), Value: dir, Badge: badge, IsWarn: badge == "staging"})
		if s.dnsProvider != "" {
			rows = append(rows, settingsRow{Label: tr("sum_dns"), Value: s.dnsProvider})
		}
	} else {
		rows = append(rows, settingsRow{Label: tr("sum_issuer"), Value: tr("issuer_local_mode")})
	}
	// The API domain certificate's stored state.
	certRow := settingsRow{Label: tr("set_certificate"), Value: tr("cert_none")}
	if stored, err := s.store.ServerCertificate(r.Context(), strings.ToLower(s.domain)); err == nil && stored != nil && stored.Certificate != "" {
		certRow = settingsRow{Label: tr("set_certificate"), Value: fmtExpiry(stored.Expiry), Badge: tr("cert_state_ready")}
	}
	rows = append(rows, certRow)
	// Whether the config file was applied at startup.
	configValue := tr("config_file_off")
	if s.configLoaded {
		configValue = tr("config_file_on")
	}
	rows = append(rows, settingsRow{Label: tr("set_config_file"), Value: configValue})

	s.render(w, http.StatusOK, "settings.html", map[string]any{
		"Layout": s.baseFor(r, tr("title_settings"), "/settings"),
		"Rows":   rows,
	})
}

// fmtExpiry renders the stored certificate's expiry for the summary.
func fmtExpiry(iso string) string {
	if iso == "" {
		return "-"
	}
	return fmtTime(iso)
}
