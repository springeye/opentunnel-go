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
		"Layout": s.baseFor(r, "Users", "/users"),
		"Rows":   rows,
		"CSRF":   sess.csrf,
		"Error":  r.URL.Query().Get("error"),
	})
}

// handleUserCreate is POST /users/new.
func (s *Server) handleUserCreate(w http.ResponseWriter, r *http.Request) {
	username := strings.TrimSpace(r.FormValue("username"))
	role := r.FormValue("role")
	hash, err := HashPassword(r.FormValue("password"))
	if err != nil {
		s.redirectUsers(w, r, "the password must be at least 8 characters")
		return
	}
	switch role {
	case RoleAdmin, RoleOperator, RoleViewer:
	default:
		s.redirectUsers(w, r, "pick a role")
		return
	}
	if username == "" || len(username) > 64 || strings.ContainsAny(username, " \t\r\n") {
		s.redirectUsers(w, r, "the username must be 1-64 characters without spaces")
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
		s.redirectUsers(w, r, err.Error())
		return
	}
	s.audit(r.Context(), slog.LevelInfo, "user create", s.actorName(r), username, "ok", "role", role)
	http.Redirect(w, r, "/users", http.StatusSeeOther)
}

// redirectUsers sends the browser back to the accounts page with an
// error message (a redirect, so a refresh does not resubmit).
func (s *Server) redirectUsers(w http.ResponseWriter, r *http.Request, message string) {
	http.Redirect(w, r, "/users?error="+url.QueryEscape(message), http.StatusSeeOther)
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
			s.redirectUsers(w, r, "you cannot delete your own account")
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
