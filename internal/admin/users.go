// User management (M9): the accounts page and its create/delete
// actions, admin-only (the routes are gated by CapUsersManage).
package admin

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/springeye/opentunnel-go/internal/store"
)

// userRow is one row of the accounts page.
type userRow struct {
	ID        string
	Username  string
	Role      string
	CreatedAt string
	Self      bool
}

// handleUsers is GET /users.
func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	sess := s.session(r)
	users, err := s.store.Users(r.Context())
	if err != nil {
		http.Error(w, "listing users failed", http.StatusInternalServerError)
		return
	}
	var rows []userRow
	for _, u := range users {
		rows = append(rows, userRow{
			ID:        u.ID,
			Username:  u.Username,
			Role:      u.Role,
			CreatedAt: fmtTime(u.CreatedAt),
			Self:      sess != nil && sess.username == u.Username,
		})
	}
	s.render(w, http.StatusOK, "users.html", map[string]any{
		"Layout": s.baseFor(r, s.tr(r, "title_users"), "/users"),
		"Rows":   rows,
		"CSRF":   sess.csrf,
		"Error":  s.trSafe(r, r.URL.Query().Get("error")),
		"Raw":    r.URL.Query().Get("raw"),
		"Saved":  r.URL.Query().Get("saved") == "1",
	})
}

// handleUserCreate is POST /users/new.
func (s *Server) handleUserCreate(w http.ResponseWriter, r *http.Request) {
	username := strings.TrimSpace(r.FormValue("username"))
	role := r.FormValue("role")
	hash, err := HashPassword(r.FormValue("password"))
	if err != nil {
		s.redirectUsers(w, r, "err_pw_short")
		return
	}
	switch role {
	case RoleAdmin, RoleOperator, RoleViewer:
	default:
		s.redirectUsers(w, r, "err_pick_role")
		return
	}
	if username == "" || len(username) > 64 || strings.ContainsAny(username, " \t\r\n") {
		s.redirectUsers(w, r, "err_username_invalid")
		return
	}
	err = s.store.CreateUser(r.Context(), store.User{
		ID:           randomHex(16),
		Username:     username,
		PasswordHash: hash,
		Role:         role,
		CreatedAt:    time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
	})
	if err != nil {
		// A store error (e.g. a duplicate name) has no catalog key:
		// pass it through as a raw message.
		s.redirectUsers(w, r, "", err.Error())
		return
	}
	s.audit(r.Context(), slog.LevelInfo, "user create", s.actorName(r), username, "ok", "role", role)
	http.Redirect(w, r, "/users?saved=1", http.StatusSeeOther)
}

// redirectUsers sends the browser back to the accounts page with an
// error message (a redirect, so a refresh does not resubmit): key is
// a catalog key, raw (optional) a literal fallback.
func (s *Server) redirectUsers(w http.ResponseWriter, r *http.Request, key string, raw ...string) {
	dest := "/users"
	if key != "" {
		dest += "?error=" + url.QueryEscape(key)
	} else if len(raw) > 0 && raw[0] != "" {
		dest += "?raw=" + url.QueryEscape(raw[0])
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

// handleUserDelete is POST /users/{id}/delete. Deleting the last
// account reopens the setup wizard (the next registration is the new
// admin).
func (s *Server) handleUserDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess := s.session(r)
	target, _ := s.store.UserByID(r.Context(), id)
	targetName := id
	if target != nil {
		targetName = target.Username
	}
	if sess != nil {
		if target != nil && target.Username == sess.username {
			s.redirectUsers(w, r, "err_delete_self")
			return
		}
	}
	if _, err := s.store.DeleteUser(r.Context(), id); err != nil {
		http.Error(w, "delete failed", http.StatusInternalServerError)
		return
	}
	s.audit(r.Context(), slog.LevelInfo, "user delete", s.actorName(r), targetName, "ok")
	http.Redirect(w, r, "/users", http.StatusSeeOther)
}
