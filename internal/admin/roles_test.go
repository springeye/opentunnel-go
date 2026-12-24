// The console hides what a role cannot do (M10): no "new tunnel"
// button, no renew/delete actions, no users nav entry — instead of
// letting the click answer 403. The routes themselves stay gated.
package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/springeye/opentunnel-go/internal/store"
)

// loginAs registers an account with the given role through the
// console's own create form and returns a logged-in client.
func loginAs(t *testing.T, srv *httptest.Server, st *store.Store, role string) *http.Client {
	t.Helper()
	name := role + "-user"
	mustCreateUser(t, st, name, role)
	client := anonymousClient(t, srv)
	csrf := loginCSRFWith(t, client, srv)
	resp := form(t, srv, "/login", url.Values{
		"csrf": {csrf}, "username": {name}, "password": {testPassword},
	}, client)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login %s = %d, want 303", role, resp.StatusCode)
	}
	return client
}

// bodyFor fetches one page through a client and returns its body.
func bodyFor(t *testing.T, client *http.Client, srv *httptest.Server, path string) string {
	t.Helper()
	resp, err := client.Get(srv.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", path, resp.StatusCode)
	}
	return bodyText(resp)
}

func TestViewerAndOperatorSeeNoForbiddenActions(t *testing.T) {
	srv, adminClient, st := newTestServer(t)
	tunnelID := createTunnelViaService(t, srv, adminClient)

	// operator: may write tunnels, may not manage users.
	op := loginAs(t, srv, st, RoleOperator)
	body := bodyFor(t, op, srv, "/")
	if !strings.Contains(body, "新建隧道") {
		t.Fatalf("dashboard hides the new-tunnel button from the operator")
	}
	if strings.Contains(body, "href=\"/users\"") {
		t.Fatalf("operator sees the users nav entry: %s", body)
	}
	body = bodyFor(t, op, srv, "/tunnel/"+tunnelID)
	if !strings.Contains(body, "立即续期") {
		t.Fatalf("operator misses the renew button")
	}

	// viewer: read-only — no write buttons anywhere.
	viewer := loginAs(t, srv, st, RoleViewer)
	body = bodyFor(t, viewer, srv, "/")
	if strings.Contains(body, "新建隧道") {
		t.Fatalf("viewer sees the new-tunnel button")
	}
	body = bodyFor(t, viewer, srv, "/tunnel/"+tunnelID)
	if strings.Contains(body, "立即续期") || strings.Contains(body, "action=\"/tunnel/") {
		t.Fatalf("viewer sees write actions on the detail page: %s", body)
	}

	// The routes stay gated regardless of what the page hides:
	// a viewer's users request still answers 403.
	resp, err := viewer.Get(srv.URL + "/users")
	if err != nil {
		t.Fatalf("viewer GET /users: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer GET /users = %d, want 403", resp.StatusCode)
	}
}
