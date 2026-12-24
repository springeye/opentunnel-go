// The setup wizard (M9). With zero accounts the console is
// unconfigured: every page redirects here, the first registration
// becomes the admin, and afterwards /setup is permanently closed (it
// answers 404). The configuration steps live in setup_wizard.go.
package admin

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/springeye/opentunnel-go/internal/store"
)

// wizardState carries the setup wizard's collected values between its
// pages (stored on the logged-in admin session). Mode selects the
// flow: the first-run setup ("setup") or the reconfiguration wizard
// ("reconfigure", M11) — the same pages under /reconfigure, prefilled
// with the current config file and gated to admins. Existing holds
// the current config file's values (by form field name) so credential
// inputs can be left empty to keep the stored secret; it is never
// rendered back into a form.
type wizardState struct {
	Skipped  bool
	Mode     string
	Domain   string
	Provider string
	Fields   map[string]string
	Email    string
	// Staging issues against Let's Encrypt's staging directory
	// (written as acme_url in the config file). Deprecated by the CA
	// presets (M11): CA carries the choice now.
	Staging bool
	// CA is one of the ca* presets (le_production, le_staging,
	// zerossl, custom); CustomURL is the preset's own directory,
	// EABKid/EABHMACKey the ZeroSSL (or custom CA) EAB credentials.
	CA         string
	CustomURL  string
	EABKid     string
	EABHMACKey string
	// Existing mirrors the current config file's values (field name →
	// value), used for the "leave empty to keep" merge.
	Existing map[string]string
}

// wizardBase is the URL prefix of the wizard's pages for its mode.
func (w *wizardState) base() string {
	if w != nil && w.Mode == modeReconfigure {
		return "/reconfigure"
	}
	return "/setup"
}

// setupClosed answers 404 once any account exists: /setup is a
// first-run page, not a feature.
func (s *Server) setupClosed(w http.ResponseWriter, r *http.Request) bool {
	if s.hasUsers() {
		http.NotFound(w, r)
		return true
	}
	return false
}

// handleSetup is GET /setup: the first-run page, creating the initial
// admin account (step 1 of the wizard).
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if s.setupClosed(w, r) {
		return
	}
	csrf := s.csrfCookieValue(w, r)
	s.render(w, http.StatusOK, "setup_account.html", map[string]any{
		"Layout": s.base(r, s.tr(r, "setup_title"), "/setup"),
		"CSRF":   csrf,
		"Error":  s.trSafe(r, r.URL.Query().Get("error")),
		"Raw":    r.URL.Query().Get("raw"),
	})
}

// handleSetupAccount is POST /setup/account: creates the first
// account, always as admin, and signs the browser in.
func (s *Server) handleSetupAccount(w http.ResponseWriter, r *http.Request) {
	if s.setupClosed(w, r) {
		return
	}
	if err := parseForm(r); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c, err := r.Cookie(csrfCookie)
	if err != nil || c.Value == "" || r.FormValue("csrf") != c.Value {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	hash, err := HashPassword(r.FormValue("password"))
	if err != nil {
		http.Redirect(w, r, "/setup?error=err_pw_short", http.StatusSeeOther)
		return
	}
	if username == "" || len(username) > 64 || strings.ContainsAny(username, " \t\r\n") {
		http.Redirect(w, r, "/setup?error=err_username_invalid", http.StatusSeeOther)
		return
	}
	if confirm := r.FormValue("confirm"); confirm != r.FormValue("password") {
		http.Redirect(w, r, "/setup?error=err_pw_mismatch", http.StatusSeeOther)
		return
	}
	user := store.User{
		ID:           randomHex(16),
		Username:     username,
		PasswordHash: hash,
		Role:         RoleAdmin,
		CreatedAt:    time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	if err := s.store.CreateUser(r.Context(), user); err != nil {
		http.Redirect(w, r, "/setup?raw="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	sess := s.startSession(w, &user)
	if sess == nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Fresh wizard state; the config steps follow (setup_wizard.go).
	sess.wizard = &wizardState{Fields: map[string]string{}}
	s.audit(r.Context(), slog.LevelInfo, "setup account", user.Username, user.Username, "ok", "role", RoleAdmin)
	http.Redirect(w, r, "/setup/domain", http.StatusSeeOther)
}
