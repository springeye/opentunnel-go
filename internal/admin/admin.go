// Package admin serves the web management console (M7): server-side
// rendered pages over html/template (embedded, zero new dependencies)
// on its own ADMIN_LISTEN port, behind an account login with cookie
// sessions and per-session CSRF tokens (M9: three roles and a setup
// wizard). Off by default: with ADMIN_LISTEN=off the console does not
// exist at all.
package admin

import (
	"embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/springeye/opentunnel-go/internal/bridge"
	"github.com/springeye/opentunnel-go/internal/limits"
	"github.com/springeye/opentunnel-go/internal/logging"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed assets/*
var assetFS embed.FS

// Options wires the console to the server's components. Bridges and
// limits may be nil (then the live figures show zeros). Restart, when
// set, is called by the setup wizard after it writes the config file
// so the server process re-execs itself with the new configuration.
type Options struct {
	Store      *store.Store
	Tunnels    *service.Service
	Bridges    *bridge.Manager
	Limits     *limits.Limits
	Ring       *logging.Ring
	Domain     string
	ConfigFile string
	// DatabaseFile is the SQLite database's path: the backup page
	// derives its data/backups directory from it.
	DatabaseFile string
	// Version is the server binary's version string (the release
	// build stamps it via -ldflags -X main.version); "dev" otherwise.
	Version string
	// Issuer is the effective ISSUER ("local" or "acme") and ACMEURL
	// the effective ACME_URL: the setup status page reports which
	// directory the certificate comes from (staging or production).
	Issuer  string
	ACMEURL string
	// DNSProvider and ACMEEmail are the effective DNS_PROVIDER and
	// ACME_EMAIL: the settings summary shows the provider and the
	// reconfigure wizard prefills the contact (M11). ConfigLoaded
	// reports whether a config file was applied at startup.
	DNSProvider  string
	ACMEEmail    string
	ConfigLoaded bool
	// Reissue, when set, requests an immediate reissue of the API
	// domain's certificate (jobs.ServerCertificates.RequestRenewal);
	// it answers "ok" (a new order), "forced" (the waiting job was
	// rescheduled to run now) or "pending" (an attempt is running);
	// nil under ISSUER=local or explicit certificate files, where
	// there is nothing to reissue through the jobs.
	Reissue func() (string, error)
	Restart func()
}

// Server is the admin console.
type Server struct {
	store        *store.Store
	tunnels      *service.Service
	bridges      *bridge.Manager
	limits       *limits.Limits
	ring         *logging.Ring
	domain       string
	configFile   string
	dbFile       string
	version      string
	issuer       string
	acmeURL      string
	dnsProvider  string
	acmeEmail    string
	configLoaded bool
	reissue      func() (string, error)
	restart      func()
	tmpl         *template.Template
	sessions     map[string]*adminSession
	sessMu       sync.Mutex
}

// New builds the console and parses its embedded templates.
func New(opts Options) (*Server, error) {
	tmpl, err := template.ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	return &Server{
		store:        opts.Store,
		tunnels:      opts.Tunnels,
		bridges:      opts.Bridges,
		limits:       opts.Limits,
		ring:         opts.Ring,
		domain:       strings.ToLower(opts.Domain),
		configFile:   opts.ConfigFile,
		dbFile:       opts.DatabaseFile,
		version:      opts.Version,
		issuer:       opts.Issuer,
		acmeURL:      opts.ACMEURL,
		dnsProvider:  opts.DNSProvider,
		acmeEmail:    opts.ACMEEmail,
		configLoaded: opts.ConfigLoaded,
		reissue:      opts.Reissue,
		restart:      opts.Restart,
		tmpl:         tmpl,
		sessions:     make(map[string]*adminSession),
	}, nil
}

// Handler returns the console's routes. Mount on its own port: the
// middleware adds the security headers and the login gate.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /assets/", s.handleAsset)
	mux.HandleFunc("GET /lang/{code}", s.handleLang)
	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.handleLogin)
	mux.HandleFunc("GET /logout", s.handleLogout)
	// Setup wizard (M9): reachable without an account while none
	// exists; /setup/status stays up after the restart it triggers.
	mux.HandleFunc("GET /setup", s.handleSetup)
	mux.HandleFunc("POST /setup/account", s.handleSetupAccount)
	mux.Handle("GET /setup/domain", s.auth(CapDashboard, http.HandlerFunc(s.handleSetupDomain)))
	mux.Handle("POST /setup/domain", s.auth(CapDashboard, http.HandlerFunc(s.handleSetupDomainPost)))
	mux.Handle("GET /setup/dns", s.auth(CapDashboard, http.HandlerFunc(s.handleSetupDNS)))
	mux.Handle("POST /setup/dns", s.auth(CapDashboard, http.HandlerFunc(s.handleSetupDNSPost)))
	mux.Handle("GET /setup/email", s.auth(CapDashboard, http.HandlerFunc(s.handleSetupEmail)))
	mux.Handle("POST /setup/email", s.auth(CapDashboard, http.HandlerFunc(s.handleSetupEmailPost)))
	mux.Handle("GET /setup/confirm", s.auth(CapDashboard, http.HandlerFunc(s.handleSetupConfirm)))
	mux.Handle("POST /setup/apply", s.auth(CapDashboard, http.HandlerFunc(s.handleSetupApply)))
	mux.HandleFunc("GET /setup/status", s.handleSetupStatus)
	mux.HandleFunc("GET /setup/status/json", s.handleSetupStatusJSON)
	mux.HandleFunc("GET /setup/status/logs", s.handleSetupStatusLogs)
	// Reconfiguration wizard (M11): admin only, reusing the setup
	// wizard's templates and the same status endpoints.
	mux.Handle("GET /reconfigure", s.auth(CapSettings, http.HandlerFunc(s.handleReconfigureStart)))
	mux.Handle("GET /reconfigure/domain", s.auth(CapSettings, http.HandlerFunc(s.handleSetupDomain)))
	mux.Handle("POST /reconfigure/domain", s.auth(CapSettings, http.HandlerFunc(s.handleSetupDomainPost)))
	mux.Handle("GET /reconfigure/dns", s.auth(CapSettings, http.HandlerFunc(s.handleSetupDNS)))
	mux.Handle("POST /reconfigure/dns", s.auth(CapSettings, http.HandlerFunc(s.handleSetupDNSPost)))
	mux.Handle("GET /reconfigure/email", s.auth(CapSettings, http.HandlerFunc(s.handleSetupEmail)))
	mux.Handle("POST /reconfigure/email", s.auth(CapSettings, http.HandlerFunc(s.handleSetupEmailPost)))
	mux.Handle("GET /reconfigure/confirm", s.auth(CapSettings, http.HandlerFunc(s.handleSetupConfirm)))
	mux.Handle("POST /reconfigure/apply", s.auth(CapSettings, http.HandlerFunc(s.handleSetupApply)))
	mux.HandleFunc("GET /reconfigure/status", s.handleSetupStatus)
	mux.HandleFunc("GET /reconfigure/status/json", s.handleSetupStatusJSON)
	mux.HandleFunc("GET /reconfigure/status/logs", s.handleSetupStatusLogs)
	// Settings (M11): the config summary, the manual certificate
	// reissue and the reconfiguration entry; admin only.
	mux.Handle("GET /settings", s.auth(CapSettings, http.HandlerFunc(s.handleSettings)))
	mux.Handle("GET /settings/status/fragment", s.auth(CapSettings, http.HandlerFunc(s.handleSettingsCertFragment)))
	mux.Handle("POST /settings/reissue", s.auth(CapSettings, http.HandlerFunc(s.handleSettingsReissue)))
	// Backups (admin only): the snapshot list, the create action and
	// the per-file download.
	mux.Handle("GET /backups", s.auth(CapSettings, http.HandlerFunc(s.handleBackups)))
	mux.Handle("POST /backups/create", s.auth(CapSettings, http.HandlerFunc(s.handleBackupsCreate)))
	mux.Handle("GET /backups/download", s.auth(CapSettings, http.HandlerFunc(s.handleBackupsDownload)))
	// The update check answers JSON through the same gate.
	mux.Handle("POST /settings/update-check", s.auth(CapSettings, http.HandlerFunc(s.handleUpdateCheck)))
	// User management (M9): admin only.
	mux.Handle("GET /users", s.auth(CapUsersManage, http.HandlerFunc(s.handleUsers)))
	mux.Handle("POST /users/new", s.auth(CapUsersManage, http.HandlerFunc(s.handleUserCreate)))
	mux.Handle("POST /users/{id}/delete", s.auth(CapUsersManage, http.HandlerFunc(s.handleUserDelete)))
	mux.Handle("GET /{$}", s.auth(CapDashboard, http.HandlerFunc(s.handleDashboard)))
	mux.Handle("GET /tunnels/new", s.auth(CapTunnelWrite, http.HandlerFunc(s.handleTunnelNew)))
	mux.Handle("POST /tunnels/new", s.auth(CapTunnelWrite, http.HandlerFunc(s.handleTunnelCreate)))
	mux.Handle("GET /tunnel/{id}", s.auth(CapDashboard, http.HandlerFunc(s.handleTunnelDetail)))
	mux.Handle("GET /tunnel/{id}/delete", s.auth(CapTunnelWrite, http.HandlerFunc(s.handleTunnelDeleteConfirm)))
	mux.Handle("POST /tunnel/{id}/delete", s.auth(CapTunnelWrite, http.HandlerFunc(s.handleTunnelDelete)))
	mux.Handle("POST /tunnel/{id}/renew", s.auth(CapTunnelWrite, http.HandlerFunc(s.handleTunnelRenew)))
	mux.Handle("GET /jobs", s.auth(CapJobs, http.HandlerFunc(s.handleJobs)))
	mux.Handle("GET /jobs/rows", s.auth(CapJobs, http.HandlerFunc(s.handleJobsRows)))
	mux.Handle("GET /export", s.auth(CapExport, http.HandlerFunc(s.handleExport)))
	mux.Handle("GET /logs", s.auth(CapLogs, http.HandlerFunc(s.handleLogs)))
	mux.Handle("GET /logs/tail", s.auth(CapLogs, http.HandlerFunc(s.handleLogsTail)))
	mux.Handle("GET /live", s.auth(CapLive, http.HandlerFunc(s.handleLive)))
	mux.Handle("GET /live/stats", s.auth(CapLive, http.HandlerFunc(s.handleLiveStats)))
	return s.securityHeaders(mux)
}

// handleAsset serves the embedded CSS/JS.
func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/assets/")
	if strings.Contains(name, "..") || name == "" {
		http.NotFound(w, r)
		return
	}
	b, err := assetFS.ReadFile("assets/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(name, ".js"):
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Write(b)
}

// securityHeaders sets the console's hardening headers on every
// response (including the login page and static assets).
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// auth gates a page behind the session cookie and the role's
// capability; an anonymous visitor is sent to /login and a session
// without the capability gets the 403 page. When no account exists at
// all, everything redirects to the setup wizard instead.
func (s *Server) auth(capability string, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hasUsers() {
			// Unconfigured console: the first visitor registers through
			// /setup (the wizard pages themselves are registered
			// outside this middleware).
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		sess := s.session(r)
		if sess == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if !roleAllows(sess.role, capability) {
			s.render(w, http.StatusForbidden, "forbidden.html", map[string]any{
				"Layout": s.baseFor(r, s.tr(r, "forbidden_h"), ""),
				"Role":   sess.role,
			})
			return
		}
		if r.Method == http.MethodPost {
			if err := parseForm(r); err != nil || r.FormValue("csrf") != sess.csrf {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		next(w, r)
	})
}

// parseForm parses the request's body, urlencoded and multipart
// alike: ParseMultipartForm runs ParseForm first, so the values are
// in r.Form either way — for a urlencoded body it answers
// http.ErrNotMultipart, which is not an error here. Plain ParseForm
// would leave a multipart body unparsed and every FormValue empty
// (FormValue only parses the body itself when r.Form is still nil).
func parseForm(r *http.Request) error {
	if err := r.ParseMultipartForm(8 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return err
	}
	return nil
}

// render executes one page template with the shared layout data.
func (s *Server) render(w http.ResponseWriter, status int, page string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.tmpl.ExecuteTemplate(w, page, data); err != nil {
		slog.Error("admin template", "page", page, "err", err)
	}
}

// layout is the data every template receives on top of its own. Tr is
// the page's translation lookup bound to the viewer's language (Tr2
// for the one-argument messages — html/template cannot call variadic
// func fields); I18N is the script-side string table
// (window.ADMIN_I18N).
type layout struct {
	Title       string
	Path        string
	Logout      bool
	Role        string
	User        string
	Lang        string
	Tr          func(string) string
	Tr2         func(string, any) string
	I18N        map[string]string
	CanWrite    bool
	CanUsers    bool
	CanSettings bool
}

// base renders a signed-out page shell (login, setup, status).
func (s *Server) base(r *http.Request, title, path string) layout {
	lang := langFromRequest(r)
	return layout{
		Title: title, Path: path, Lang: lang,
		Tr:   func(key string) string { return translate(lang, key) },
		Tr2:  func(key string, arg any) string { return translate(lang, key, arg) },
		I18N: jsI18N(lang),
	}
}

// baseFor renders the shared layout with the viewer's session: role,
// username, and which actions the role may see (so the templates hide
// what the role cannot do instead of answering 403).
func (s *Server) baseFor(r *http.Request, title, path string) layout {
	l := s.base(r, title, path)
	if sess := s.session(r); sess != nil {
		l.Logout = true
		l.Role = sess.role
		l.User = sess.username
		l.CanWrite = roleAllows(sess.role, CapTunnelWrite)
		l.CanUsers = roleAllows(sess.role, CapUsersManage)
		l.CanSettings = roleAllows(sess.role, CapSettings)
	}
	return l
}

// handleLang is registered in Handler().

// fmtTime renders a record timestamp (or "-") in the viewer's zone.
func fmtTime(v string) string {
	if v == "" {
		return "-"
	}
	at, err := time.Parse("2006-01-02T15:04:05.000Z", v)
	if err != nil {
		return v
	}
	return at.Local().Format("2006-01-02 15:04:05")
}

// fmtMS renders a Unix-ms timestamp (or "-").
func fmtMS(ms int64) string {
	if ms <= 0 {
		return "-"
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04:05")
}
