// Package admin serves the web management console (M7): server-side
// rendered pages over html/template (embedded, zero new dependencies)
// on its own ADMIN_LISTEN port, behind a token login with cookie
// sessions and per-session CSRF tokens. Off by default: with
// ADMIN_LISTEN=off the console does not exist at all.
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
// limits may be nil (then the live figures show zeros).
type Options struct {
	Store   *store.Store
	Tunnels *service.Service
	Bridges *bridge.Manager
	Limits  *limits.Limits
	Ring    *logging.Ring
	Domain  string
	Token   string
}

// Server is the admin console.
type Server struct {
	store    *store.Store
	tunnels  *service.Service
	bridges  *bridge.Manager
	limits   *limits.Limits
	ring     *logging.Ring
	domain   string
	token    string
	tmpl     *template.Template
	sessions map[string]*adminSession
	sessMu   sync.Mutex
}

// New builds the console and parses its embedded templates.
func New(opts Options) (*Server, error) {
	tmpl, err := template.ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	return &Server{
		store:    opts.Store,
		tunnels:  opts.Tunnels,
		bridges:  opts.Bridges,
		limits:   opts.Limits,
		ring:     opts.Ring,
		domain:   strings.ToLower(opts.Domain),
		token:    opts.Token,
		tmpl:     tmpl,
		sessions: make(map[string]*adminSession),
	}, nil
}

// Handler returns the console's routes. Mount on its own port: the
// middleware adds the security headers and the login gate.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /assets/", s.handleAsset)
	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.handleLogin)
	mux.HandleFunc("GET /logout", s.handleLogout)
	mux.Handle("GET /{$}", s.auth(s.handleDashboard))
	mux.Handle("GET /tunnels/new", s.auth(s.handleTunnelNew))
	mux.Handle("POST /tunnels/new", s.auth(s.handleTunnelCreate))
	mux.Handle("GET /tunnel/{id}", s.auth(s.handleTunnelDetail))
	mux.Handle("GET /tunnel/{id}/delete", s.auth(s.handleTunnelDeleteConfirm))
	mux.Handle("POST /tunnel/{id}/delete", s.auth(s.handleTunnelDelete))
	mux.Handle("POST /tunnel/{id}/renew", s.auth(s.handleTunnelRenew))
	mux.Handle("GET /jobs", s.auth(s.handleJobs))
	mux.Handle("GET /export", s.auth(s.handleExport))
	mux.Handle("GET /logs", s.auth(s.handleLogs))
	mux.Handle("GET /logs/tail", s.auth(s.handleLogsTail))
	mux.Handle("GET /live", s.auth(s.handleLive))
	mux.Handle("GET /live/stats", s.auth(s.handleLiveStats))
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

// auth gates a page behind the session cookie and, for writes, the
// session's CSRF token; an anonymous visitor is sent to /login.
func (s *Server) auth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := s.session(r)
		if sess == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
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

// layout is the data every template receives on top of its own.
type layout struct {
	Title  string
	Path   string
	Logout bool
}

func (s *Server) base(title, path string) layout {
	return layout{Title: title, Path: path, Logout: true}
}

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
