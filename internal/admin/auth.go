// Login, sessions and CSRF (M7, accounts in M9): username and
// password against the users table (PBKDF2 in password.go), random
// session IDs in an in-memory table with expiry, a per-session CSRF
// token required by every form, and a login form protected by a
// double-submit cookie (the visitor has no session yet).
package admin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"time"

	"github.com/springeye/opentunnel-go/internal/store"
)

// sessionCookie is the session cookie's name; csrfCookie the login
// form's double-submit cookie.
const (
	sessionCookie = "admin_session"
	csrfCookie    = "admin_csrf"
	// sessionTTL is how long a session lives from its last use.
	sessionTTL = 24 * time.Hour
)

// adminSession is one logged-in browser. Role holds the account's
// role (the permission matrix lives in password.go); wizard carries the
// setup wizard's collected values between its pages (nil once done).
type adminSession struct {
	username string
	role     string
	csrf     string
	expires  time.Time
	wizard   *wizardState
}

// session reads the request's live session, sliding its expiry.
func (s *Server) session(r *http.Request) *adminSession {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	sess, ok := s.sessions[c.Value]
	if !ok {
		return nil
	}
	if time.Now().After(sess.expires) {
		delete(s.sessions, c.Value)
		return nil
	}
	sess.expires = time.Now().Add(sessionTTL)
	return sess
}

// hasUsers reports whether any account exists (the setup wizard's
// gate): zero accounts means the console is unconfigured.
func (s *Server) hasUsers() bool {
	n, err := s.store.CountUsers(context.Background())
	return err == nil && n > 0
}

// startSession issues a session cookie for a freshly authenticated
// user and returns the session.
func (s *Server) startSession(w http.ResponseWriter, u *store.User) *adminSession {
	id := randomHex(32)
	if id == "" {
		return nil
	}
	sess := &adminSession{
		username: u.Username,
		role:     u.Role,
		csrf:     randomHex(32),
		expires:  time.Now().Add(sessionTTL),
	}
	s.sessMu.Lock()
	// Opportunistic cleanup of expired sessions.
	for k, old := range s.sessions {
		if time.Now().After(old.expires) {
			delete(s.sessions, k)
		}
	}
	s.sessions[id] = sess
	s.sessMu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	return sess
}

// randomHex is n crypto-random bytes, hex-encoded.
func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

// handleLoginPage renders the login form, setting the CSRF cookie it
// expects back.
func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if !s.hasUsers() {
		// No accounts yet: the first visitor registers through the
		// setup wizard instead.
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if s.session(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	csrf := s.csrfCookieValue(w, r)
	s.render(w, http.StatusOK, "login.html", map[string]any{
		"Layout": s.base(r, s.tr(r, "title_login"), "/login"),
		"CSRF":   csrf,
		"Error":  r.URL.Query().Get("error") == "1",
	})
}

// csrfCookieValue returns the request's double-submit CSRF cookie,
// setting a fresh one when missing (login and setup forms).
func (s *Server) csrfCookieValue(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(csrfCookie); err == nil && len(c.Value) >= 32 {
		return c.Value
	}
	csrf := randomHex(32)
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookie,
		Value:    csrf,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((24 * time.Hour).Seconds()),
	})
	return csrf
}

// handleLogin checks the CSRF pair and the credentials and issues the
// session cookie.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if err := parseForm(r); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c, err := r.Cookie(csrfCookie)
	if err != nil || c.Value == "" || r.FormValue("csrf") != c.Value {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	user, err := s.store.UserByName(r.Context(), r.FormValue("username"))
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	username := r.FormValue("username")
	attempt := r.FormValue("password")
	ok := false
	if user != nil {
		ok = VerifyPassword(attempt, user.PasswordHash)
	} else {
		// Unknown username: burn the same PBKDF2 work against a dummy
		// hash so response timing does not enumerate accounts.
		VerifyPassword(attempt, dummyHash)
	}
	if !ok {
		s.audit(r.Context(), slog.LevelWarn, "login", username, "-", "failed")
		http.Redirect(w, r, "/login?error=1", http.StatusSeeOther)
		return
	}
	if s.startSession(w, user) == nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.audit(r.Context(), slog.LevelInfo, "login", user.Username, "-", "ok")
	// A sign-in retires the public setup status page.
	s.clearSetupMarker(r)
	// A pending reconfiguration sends the operator back to its
	// progress page (the restart wiped the sessions; M11).
	if marker, found, _ := s.store.GetMeta(r.Context(), reconfigureMarkerKey); found && marker == setupMarkerValue {
		http.Redirect(w, r, "/reconfigure/status", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// dummyHash is a fixed hash for the unknown-username timing path.
var dummyHash = func() string {
	h, err := HashPassword("dummy-passphrase")
	if err != nil {
		return "pbkdf2$sha256$1$x$y"
	}
	return h
}()

// handleLogout drops the session.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.sessMu.Lock()
		delete(s.sessions, c.Value)
		s.sessMu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
