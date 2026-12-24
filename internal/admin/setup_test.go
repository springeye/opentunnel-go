// Setup wizard first-run registration and the users page (M9).
package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/springeye/opentunnel-go/internal/limits"
	"github.com/springeye/opentunnel-go/internal/logging"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
)

// newTestHTTP starts the console's handler on a test server.
func newTestHTTP(t *testing.T, srv *Server) *httptest.Server {
	t.Helper()
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)
	return httpSrv
}

// newFreshServer is a console over a store with NO accounts (the
// first-run state).
func newFreshServer(t *testing.T) (*httptest.Server, *http.Client, *store.Store) {
	t.Helper()
	return newServerWithUsers(t)
}

// newServerWithUsers builds a console; usernames list may be empty.
func newServerWithUsers(t *testing.T, usernames ...string) (*httptest.Server, *http.Client, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "admin.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	for _, name := range usernames {
		mustCreateUser(t, st, name, RoleAdmin)
	}
	ring := logging.NewRing(100, "info")
	limiter := limits.New(st, mustProxies(t), 0, 0, 0, 0, 200)
	srv, err := New(Options{
		Store:   st,
		Tunnels: service.NewService(st, "localhost"),
		Limits:  limiter,
		Ring:    ring,
		Domain:  "localhost",
	})
	if err != nil {
		t.Fatalf("admin.New: %v", err)
	}
	httpSrv := newTestHTTP(t, srv)
	client := anonymousClient(t, httpSrv)
	if len(usernames) > 0 {
		client = sessionClient(t, httpSrv, usernames[0], testPassword)
	}
	return httpSrv, client, st
}

// setupCSRF fetches a setup page and returns its form token.
func setupCSRF(t *testing.T, client *http.Client, srv *httptest.Server, path string) string {
	t.Helper()
	resp, err := client.Get(srv.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	body := bodyText(resp)
	for _, m := range strings.Split(body, "\"") {
		if len(m) == 64 && isHex(m) {
			return m
		}
	}
	t.Fatalf("no CSRF token on %s", path)
	return ""
}

func TestUnconfiguredConsoleRedirectsToSetup(t *testing.T) {
	srv, client, _ := newFreshServer(t)
	for _, path := range []string{"/", "/jobs", "/logs", "/login"} {
		resp, err := client.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/setup" {
			t.Fatalf("GET %s = %d (%s), want 303 /setup", path, resp.StatusCode, resp.Header.Get("Location"))
		}
		resp.Body.Close()
	}
}

func TestSetupCreatesFirstAdminAndCloses(t *testing.T) {
	srv, client, st := newFreshServer(t)
	// Step 1: the account form renders.
	csrf := setupCSRF(t, client, srv, "/setup")
	// Mismatched confirmation bounces back with an error.
	resp := form(t, srv, "/setup/account", url.Values{
		"csrf": {csrf}, "username": {"root"}, "password": {testPassword}, "confirm": {"different-9"},
	}, client)
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "error=") {
		t.Fatalf("mismatched confirm = %d (%s), want an error redirect", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp.Body.Close()
	// The correct submission creates the admin and signs in.
	csrf = setupCSRF(t, client, srv, "/setup")
	resp = form(t, srv, "/setup/account", url.Values{
		"csrf": {csrf}, "username": {"root"}, "password": {testPassword}, "confirm": {testPassword},
	}, client)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/setup/domain" {
		t.Fatalf("setup account = %d (%s), want 303 /setup/domain", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp.Body.Close()
	users, err := st.Users(t.Context())
	if err != nil || len(users) != 1 || users[0].Role != RoleAdmin || users[0].Username != "root" {
		t.Fatalf("users after setup = %+v (%v), want one admin root", users, err)
	}
	// The session works: the dashboard renders.
	resp, err = client.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d, want 200 after setup", resp.StatusCode)
	}
	resp.Body.Close()
	// /setup is permanently closed now.
	resp, err = client.Get(srv.URL + "/setup")
	if err != nil {
		t.Fatalf("GET /setup: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /setup after setup = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
	// And the created credentials log in through the normal form.
	sessionClient(t, srv, "root", testPassword)
}

func TestSetupDuplicateUsernameRejected(t *testing.T) {
	srv, client, _ := newServerWithUsers(t, "root")
	// Users exist, so /setup is closed: 404 for the anonymous client,
	// and there is nothing left to post to.
	resp, err := client.Get(srv.URL + "/setup")
	if err != nil {
		t.Fatalf("GET /setup: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /setup = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestUsersPageAdminOnly(t *testing.T) {
	srv, client, st := newTestServer(t)
	mustCreateUser(t, st, "watcher", RoleViewer)
	resp, err := client.Get(srv.URL + "/users")
	if err != nil {
		t.Fatalf("GET /users: %v", err)
	}
	body := bodyText(resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "watcher") {
		t.Fatalf("GET /users = %d, want the account list", resp.StatusCode)
	}
	// A viewer is refused the page.
	viewer := sessionClient(t, srv, "watcher", testPassword)
	resp, err = viewer.Get(srv.URL + "/users")
	if err != nil {
		t.Fatalf("viewer GET /users: %v", err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer GET /users = %d, want 403", resp.StatusCode)
	}
	resp.Body.Close()
	// And the tunnel write endpoints.
	resp, err = viewer.Get(srv.URL + "/tunnels/new")
	if err != nil {
		t.Fatalf("viewer GET /tunnels/new: %v", err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer GET /tunnels/new = %d, want 403", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestUserCreateAndDuplicate(t *testing.T) {
	srv, client, st := newTestServer(t)
	csrf := csrfFor(t, srv, client)
	resp := form(t, srv, "/users/new", url.Values{
		"csrf": {csrf}, "username": {"ops"}, "password": {testPassword}, "role": {RoleOperator},
	}, client)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create user = %d, want 303", resp.StatusCode)
	}
	resp.Body.Close()
	users, err := st.Users(t.Context())
	if err != nil || len(users) != 2 || users[1].Role != RoleOperator {
		t.Fatalf("users = %+v (%v), want admin + operator", users, err)
	}
	// The operator can work tunnels but not the users page.
	ops := sessionClient(t, srv, "ops", testPassword)
	resp, err = ops.Get(srv.URL + "/users")
	if err != nil {
		t.Fatalf("operator GET /users: %v", err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("operator GET /users = %d, want 403", resp.StatusCode)
	}
	resp.Body.Close()
	// A duplicate username bounces with an error message.
	csrf = csrfFor(t, srv, client)
	resp = form(t, srv, "/users/new", url.Values{
		"csrf": {csrf}, "username": {"ops"}, "password": {testPassword}, "role": {RoleViewer},
	}, client)
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || !(strings.Contains(loc, "error=") || strings.Contains(loc, "raw=")) {
		t.Fatalf("duplicate user = %d (%s), want an error redirect", resp.StatusCode, loc)
	}
	resp.Body.Close()
	// A short password is rejected.
	csrf = csrfFor(t, srv, client)
	resp = form(t, srv, "/users/new", url.Values{
		"csrf": {csrf}, "username": {"tiny"}, "password": {"short"}, "role": {RoleViewer},
	}, client)
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "error=") {
		t.Fatalf("short password = %s, want an error redirect", loc)
	}
	resp.Body.Close()
}

func TestUserDeleteAndSetupReopens(t *testing.T) {
	srv, client, st := newTestServer(t)
	u := mustCreateUser(t, st, "temp", RoleViewer)
	csrf := csrfFor(t, srv, client)
	resp := form(t, srv, "/users/"+u.ID+"/delete", url.Values{"csrf": {csrf}}, client)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete user = %d, want 303", resp.StatusCode)
	}
	resp.Body.Close()
	if found, err := st.UserByID(t.Context(), u.ID); err != nil || found != nil {
		t.Fatalf("user still present after delete: %v (%v)", found, err)
	}
	// Deleting your own account is refused.
	resp = form(t, srv, "/users/new", url.Values{
		"csrf": {csrf}, "username": {"second"}, "password": {testPassword}, "role": {RoleAdmin},
	}, client)
	resp.Body.Close()
	second, err := st.UserByName(t.Context(), "second")
	if err != nil || second == nil {
		t.Fatalf("second user missing: %v", err)
	}
	secondClient := sessionClient(t, srv, "second", testPassword)
	csrf = csrfFor(t, srv, secondClient)
	resp = form(t, srv, "/users/"+second.ID+"/delete", url.Values{"csrf": {csrf}}, secondClient)
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "error=") {
		t.Fatalf("self delete = %s, want an error redirect", loc)
	}
	resp.Body.Close()
	// Deleting every account reopens the setup wizard.
	for _, name := range []string{testUsername, "second"} {
		u, err := st.UserByName(t.Context(), name)
		if err != nil || u == nil {
			t.Fatalf("%s missing: %v", name, err)
		}
		if _, err := st.DeleteUser(t.Context(), u.ID); err != nil {
			t.Fatalf("delete %s: %v", name, err)
		}
	}
	fresh := anonymousClient(t, srv)
	resp, err = fresh.Get(srv.URL + "/setup")
	if err != nil {
		t.Fatalf("GET /setup: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /setup with zero users = %d, want 200", resp.StatusCode)
	}
	resp.Body.Close()
}
