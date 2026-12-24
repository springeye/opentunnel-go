// Audit log tests (M10): the admin write actions must land in the
// log stream (stderr handler + ring via the fanout) with the
// "admin audit:" prefix and the actor/target/result fields.
package admin

import (
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/springeye/opentunnel-go/internal/logging"
)

// withAuditRing installs a slog default logger fanned out into the
// returned ring (the wiring main.go does in production) and restores
// the previous default when the test ends.
func withAuditRing(t *testing.T) *logging.Ring {
	t.Helper()
	ring := logging.NewRing(200, "info")
	prev := slog.Default()
	slog.SetDefault(logging.NewWithRing("info", "text", ring))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return ring
}

// auditTexts is every remembered ring entry as one string, so tests
// can assert on msg and attrs together.
func auditTexts(ring *logging.Ring) string {
	var b strings.Builder
	for _, e := range ring.All() {
		b.WriteString(e.Level)
		b.WriteString(" ")
		b.WriteString(e.Msg)
		b.WriteString(" ")
		b.WriteString(e.Attrs)
		b.WriteString("\n")
	}
	return b.String()
}

func TestAuditLoginSuccessAndFailure(t *testing.T) {
	ring := withAuditRing(t)
	srv, _, _ := newTestServer(t) // logs in once, successfully
	// A failed login (wrong password) must audit at warn with the username.
	client := anonymousClient(t, srv)
	csrf := loginCSRFWith(t, client, srv)
	resp := form(t, srv, "/login", url.Values{"csrf": {csrf}, "username": {testUsername}, "password": {"wrong"}}, client)
	resp.Body.Close()
	// And a successful one.
	resp = form(t, srv, "/login", url.Values{"csrf": {csrf}, "username": {testUsername}, "password": {testPassword}}, client)
	resp.Body.Close()

	logs := auditTexts(ring)
	if !strings.Contains(logs, `admin audit: login actor=admin target=- result=failed`) {
		t.Fatalf("no failed-login audit record in:\n%s", logs)
	}
	if !strings.Contains(logs, `admin audit: login actor=admin target=- result=ok`) {
		t.Fatalf("no successful-login audit record in:\n%s", logs)
	}
	if strings.Contains(logs, testPassword) {
		t.Fatalf("the password leaked into the audit log:\n%s", logs)
	}
	if !strings.Contains(logs, "WARN admin audit: login") {
		t.Fatalf("the failed login is not at warn level:\n%s", logs)
	}
}

func TestAuditTunnelCreateAndDelete(t *testing.T) {
	ring := withAuditRing(t)
	srv, client, _ := newTestServer(t)
	id := createTunnelViaService(t, srv, client)
	resp := form(t, srv, "/tunnel/"+id+"/delete", url.Values{"csrf": {csrfFor(t, srv, client)}}, client)
	resp.Body.Close()

	logs := auditTexts(ring)
	if !strings.Contains(logs, "admin audit: tunnel create") || !strings.Contains(logs, "target="+id) {
		t.Fatalf("no tunnel create audit record for %s in:\n%s", id, logs)
	}
	if !strings.Contains(logs, "admin audit: tunnel delete actor=admin target="+id+" result=ok") {
		t.Fatalf("no tunnel delete audit record for %s in:\n%s", id, logs)
	}
	if !strings.Contains(logs, "actor=admin") {
		t.Fatalf("audit records miss the actor field:\n%s", logs)
	}
}
