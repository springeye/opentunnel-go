// The settings page (M11): the server configuration's summary, the
// manual certificate reissue button and the entry into the
// reconfiguration wizard. Admin-only (CapSettings). The summary reads
// the effective configuration the console was built with plus the
// stored server certificate; the reissue goes through
// jobs.ServerCertificates.RequestRenewal and the reconfiguration
// through the setup wizard's pages under /reconfigure (reconfigure.go).
package admin

import (
	"log/slog"
	"net/http"
	"net/url"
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
		"Layout":         s.baseFor(r, tr("title_settings"), "/settings"),
		"Rows":           rows,
		"CSRF":           s.session(r).csrf,
		"CanReissue":     s.reissue != nil && s.issuer == "acme",
		"ReissueOK":      r.URL.Query().Get("reissue") == "ok",
		"ReissuePending": r.URL.Query().Get("reissue") == "pending",
		"ReissueErr":     r.URL.Query().Get("reissue") == "err",
		"ReissueRaw":     r.URL.Query().Get("raw"),
	})
}

// fmtExpiry renders the stored certificate's expiry for the summary.
func fmtExpiry(iso string) string {
	if iso == "" {
		return "-"
	}
	return fmtTime(iso)
}

// handleSettingsReissue is POST /settings/reissue: request an
// immediate reissue of the API domain's certificate. The result lands
// back on the page as a toast (ok / forced retry) or an error alert
// with the cause; a running attempt answers "already pending".
func (s *Server) handleSettingsReissue(w http.ResponseWriter, r *http.Request) {
	const back = "/settings"
	if s.reissue == nil || s.issuer != "acme" {
		s.audit(r.Context(), slog.LevelWarn, "server cert reissue", s.actorName(r), s.domain, "failed", "err", "reissue requires an ACME issuer")
		http.Redirect(w, r, back+"?reissue=err&raw="+url.QueryEscape("reissue requires an ACME issuer"), http.StatusSeeOther)
		return
	}
	result, err := s.reissue()
	if err != nil {
		s.audit(r.Context(), slog.LevelWarn, "server cert reissue", s.actorName(r), s.domain, "failed", "err", err)
		http.Redirect(w, r, back+"?reissue=err&raw="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	switch result {
	case "pending":
		// An attempt is executing right now: not an error, but worth
		// saying instead of a bare success.
		s.audit(r.Context(), slog.LevelInfo, "server cert reissue", s.actorName(r), s.domain, "already running")
		http.Redirect(w, r, back+"?reissue=pending", http.StatusSeeOther)
	case "forced":
		s.audit(r.Context(), slog.LevelInfo, "server cert reissue", s.actorName(r), s.domain, "forced retry")
		http.Redirect(w, r, back+"?reissue=forced", http.StatusSeeOther)
	default:
		s.audit(r.Context(), slog.LevelInfo, "server cert reissue", s.actorName(r), s.domain, "ok")
		http.Redirect(w, r, back+"?reissue=ok", http.StatusSeeOther)
	}
}
