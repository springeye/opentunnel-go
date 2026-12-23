// Login, sessions and CSRF (M7): one ADMIN_TOKEN compared in constant
// time, random session IDs in an in-memory table with expiry, a
// per-session CSRF token required by every form, and a login form
// protected by a double-submit cookie (the visitor has no session
// yet).
package admin

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"time"
)

// sessionCookie is the session cookie's name; csrfCookie the login
// form's double-submit cookie.
const (
	sessionCookie = "admin_session"
	csrfCookie    = "admin_csrf"
	// sessionTTL is how long a session lives from its last use.
	sessionTTL = 24 * time.Hour
)

// adminSession is one logged-in browser.
type adminSession struct {
	csrf    string
	expires time.Time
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
	if s.session(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	csrf := ""
	if c, err := r.Cookie(csrfCookie); err == nil && len(c.Value) >= 32 {
		csrf = c.Value
	} else {
		csrf = randomHex(32)
		http.SetCookie(w, &http.Cookie{
			Name:     csrfCookie,
			Value:    csrf,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   int((24 * time.Hour).Seconds()),
		})
	}
	s.render(w, http.StatusOK, "login.html", map[string]any{
		"Layout": s.base("Sign in", "/login"),
		"CSRF":   csrf,
		"Error":  r.URL.Query().Get("error") == "1",
	})
}

// handleLogin checks the CSRF pair and the token (constant time) and
// issues the session cookie.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c, err := r.Cookie(csrfCookie)
	if err != nil || c.Value == "" || r.FormValue("csrf") != c.Value {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.FormValue("token")), []byte(s.token)) != 1 {
		http.Redirect(w, r, "/login?error=1", http.StatusSeeOther)
		return
	}
	id := randomHex(32)
	if id == "" {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.sessMu.Lock()
	// Opportunistic cleanup of expired sessions.
	for k, sess := range s.sessions {
		if time.Now().After(sess.expires) {
			delete(s.sessions, k)
		}
	}
	s.sessions[id] = &adminSession{csrf: randomHex(32), expires: time.Now().Add(sessionTTL)}
	s.sessMu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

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
