// Admin action audit logging (M10): every console write action —
// login, tunnel create/delete/renew, user create/delete, the setup
// wizard's account registration and apply, the self-restart and the
// records export — writes one record with the fixed fields actor,
// target and result. Records go to stderr through slog's default
// handler and into the memory ring (main wires the ring as a fanout;
// the ring's default info level keeps them). Credentials, tokens and
// DNS credential values are never logged.
package admin

import (
	"context"
	"log/slog"
	"net/http"
)

// audit writes one admin audit record. action is the verb ("tunnel
// create"), actor the signed-in username (or the attempted one on a
// failed login), target the object acted on ("-" when there is none)
// and result "ok"/"failed"/"not found". attrs carry extra context
// (role, provider, err) — never credential values.
func (s *Server) audit(ctx context.Context, level slog.Level, action, actor, target, result string, attrs ...any) {
	args := append([]any{"actor", actor, "target", target, "result", result}, attrs...)
	slog.Log(ctx, level, "admin audit: "+action, args...)
}

// actorName is the signed-in username for audit records, "-" when the
// request carries no live session.
func (s *Server) actorName(r *http.Request) string {
	if sess := s.session(r); sess != nil {
		return sess.username
	}
	return "-"
}
