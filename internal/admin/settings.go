// The settings page (M11): the server configuration's summary, the
// manual certificate reissue button and the entry into the
// reconfiguration wizard. Admin-only (CapSettings). The summary reads
// the effective configuration the console was built with plus the
// stored server certificate; the reissue goes through
// jobs.ServerCertificates.RequestRenewal and the reconfiguration
// through the setup wizard's pages under /reconfigure (reconfigure.go).
package admin

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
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

// certView is the API domain certificate's state as the settings
// page shows it — and what the status fragment endpoint re-renders:
// none (no certificate and no ACME), issuing, ready (with the
// expiry), or failed (with the job's recorded cause).
type certView struct {
	State     string // none | issuing | ready | failed
	Expiry    string
	LastError string
}

// certState reads the stored certificate and the server job's state.
func (s *Server) certState(ctx context.Context) certView {
	view := certView{State: "none"}
	if s.issuer != "acme" {
		// The local CA signs in-process; there is no job to follow.
		return view
	}
	stored, err := s.store.ServerCertificate(ctx, strings.ToLower(s.domain))
	if err == nil && stored != nil && stored.Certificate != "" {
		return certView{State: "ready", Expiry: fmtExpiry(stored.Expiry)}
	}
	job, err := s.store.LatestServerJob(ctx)
	if err == nil && job != nil && job.Status == "failed" {
		return certView{State: "failed", LastError: job.LastError}
	}
	return certView{State: "issuing"}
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
	}
	rows = append(rows, settingsRow{Label: tr("set_config_file"), Value: func() string {
		if s.configLoaded {
			return tr("config_file_on")
		}
		return tr("config_file_off")
	}()})

	s.render(w, http.StatusOK, "settings.html", map[string]any{
		"Layout":         s.baseFor(r, tr("title_settings"), "/settings"),
		"Rows":           rows,
		"Cert":           s.certState(r.Context()),
		"CSRF":           s.session(r).csrf,
		"CanReissue":     s.reissue != nil && s.issuer == "acme",
		"ReissueOK":      r.URL.Query().Get("reissue") == "ok",
		"ReissuePending": r.URL.Query().Get("reissue") == "pending",
		"ReissueErr":     r.URL.Query().Get("reissue") == "err",
		"ReissueRaw":     r.URL.Query().Get("raw"),
		// About block: the binary's version and the schema version.
		"Version": func() string {
			if s.version == "" {
				return "dev"
			}
			return s.version
		}(),
		"SchemaVersion": func() string {
			v, err := s.store.Version(r.Context())
			if err != nil {
				return "-"
			}
			return strconv.Itoa(v)
		}(),
	})
}

// fmtExpiry renders the stored certificate's expiry for the summary.
func fmtExpiry(iso string) string {
	if iso == "" {
		return "-"
	}
	return fmtTime(iso)
}

// handleSettingsCertFragment is GET /settings/status/fragment: just
// the certificate status block, server-rendered like the jobs page's
// rows — the page's script polls it every 3 s while the certificate
// is not in its final state (same admin gate as the page itself).
func (s *Server) handleSettingsCertFragment(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	s.render(w, http.StatusOK, "settings_cert", map[string]any{
		"Layout": s.baseFor(r, s.tr(r, "title_settings"), "/settings"),
		"Cert":   s.certState(r.Context()),
	})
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
