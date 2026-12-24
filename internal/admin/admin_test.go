package admin

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/limits"
	"github.com/springeye/opentunnel-go/internal/logging"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

const (
	testUsername = "admin"
	testPassword = "correct-horse-8"
)

// mustProxies trusts no proxies (tests use the TCP peer address).
func mustProxies(t *testing.T) limits.TrustedProxies {
	t.Helper()
	p, err := limits.ParseTrustedProxies("")
	if err != nil {
		t.Fatalf("parse proxies: %v", err)
	}
	return p
}

// mustHash hashes a password or fails the test.
func mustHash(t *testing.T, pass string) string {
	t.Helper()
	h, err := HashPassword(pass)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	return h
}

// mustCreateUser inserts an account directly (the store path).
func mustCreateUser(t *testing.T, st *store.Store, username, role string) *store.User {
	t.Helper()
	u := store.User{
		ID:           randomHex(16),
		Username:     username,
		PasswordHash: mustHash(t, testPassword),
		Role:         role,
		CreatedAt:    time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	if err := st.CreateUser(t.Context(), u); err != nil {
		t.Fatalf("create user %s: %v", username, err)
	}
	return &u
}

// newTestServer builds the console over a fresh store with one admin
// account, logs in once and returns the server plus a client carrying
// the session cookie.
func newTestServer(t *testing.T) (*httptest.Server, *http.Client, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "admin.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mustCreateUser(t, st, testUsername, RoleAdmin)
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
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)
	return httpSrv, sessionClient(t, httpSrv, testUsername, testPassword), st
}

func isHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// sessionClient is a client holding a logged-in session cookie: it
// logs in through the real form flow once with the given account.
func sessionClient(t *testing.T, srv *httptest.Server, username, pass string) *http.Client {
	t.Helper()
	client := anonymousClient(t, srv)
	csrf := loginCSRFWith(t, client, srv)
	resp := form(t, srv, "/login", url.Values{"csrf": {csrf}, "username": {username}, "password": {pass}}, client)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login = %d, want 303", resp.StatusCode)
	}
	return client
}

func form(t *testing.T, srv *httptest.Server, path string, values url.Values, client *http.Client) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(values.Encode()))
	if err != nil {
		t.Fatalf("build %s: %v", path, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	return resp
}

// --- auth ---

func TestUnauthenticatedRedirectsToLogin(t *testing.T) {
	srv, _, _ := newTestServer(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("GET / = %d, want 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/login" {
		t.Fatalf("Location = %q, want /login", loc)
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	srv, _, _ := newTestServer(t)
	for _, path := range []string{"/login", "/assets/admin.css"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		resp.Body.Close()
		if got := resp.Header.Get("X-Frame-Options"); got != "DENY" {
			t.Fatalf("%s X-Frame-Options = %q, want DENY", path, got)
		}
		if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s X-Content-Type-Options = %q, want nosniff", path, got)
		}
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s Cache-Control = %q, want no-store", path, got)
		}
	}
}

// postMultipart POSTs the fields as a multipart/form-data body (what
// curl -F and <form enctype="multipart/form-data"> send).
func postMultipart(t *testing.T, srv *httptest.Server, path string, fields map[string]string, client *http.Client) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatalf("write field %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, srv.URL+path, &buf)
	if err != nil {
		t.Fatalf("build %s: %v", path, err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	return resp
}

func TestLoginAcceptsMultipartForm(t *testing.T) {
	srv, _, _ := newTestServer(t)
	client := anonymousClient(t, srv)
	csrf := loginCSRFWith(t, client, srv)
	resp := postMultipart(t, srv, "/login", map[string]string{"csrf": csrf, "username": testUsername, "password": testPassword}, client)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("multipart login = %d, want 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/" {
		t.Fatalf("Location = %q, want /", loc)
	}
}

func TestAdminPostsAcceptMultipartForm(t *testing.T) {
	srv, client, st := newTestServer(t)
	// The auth middleware's CSRF gate must accept a multipart body:
	// create a tunnel with one (the middleware previously read the
	// csrf field as empty and answered 403).
	resp := postMultipart(t, srv, "/tunnels/new", map[string]string{"csrf": csrfFor(t, srv, client)}, client)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("multipart create = %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(bodyText(resp), "one-time") {
		t.Fatalf("multipart create did not reach the token page")
	}
	_ = st
}

// bodyText reads and drains a response body.
func bodyText(resp *http.Response) string {
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func TestLoginRejectsWrongPassword(t *testing.T) {
	srv, _, _ := newTestServer(t)
	client := anonymousClient(t, srv)
	csrf := loginCSRFWith(t, client, srv)
	resp := form(t, srv, "/login", url.Values{"csrf": {csrf}, "username": {testUsername}, "password": {"wrong"}}, client)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("wrong-token login = %d, want 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/login?error=1" {
		t.Fatalf("Location = %q, want /login?error=1", loc)
	}
}

// anonymousClient is a cookie-jar client with no session: it fetches
// the login page's CSRF cookie itself.
func anonymousClient(t *testing.T, srv *httptest.Server) *http.Client {
	t.Helper()
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Jar:           &cookieJar{cookies: map[string][]*http.Cookie{}},
	}
}

// loginCSRFWith fetches a fresh login page through the client (so its
// CSRF cookie is stored) and returns the form token.
func loginCSRFWith(t *testing.T, client *http.Client, srv *httptest.Server) string {
	t.Helper()
	resp, err := client.Get(srv.URL + "/login")
	if err != nil {
		t.Fatalf("GET /login: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	for _, m := range strings.Split(string(body), "\"") {
		if len(m) == 64 && isHex(m) {
			return m
		}
	}
	t.Fatalf("no CSRF token in the login page")
	return ""
}

func TestPostWithoutCSRFIsForbidden(t *testing.T) {
	srv, client, _ := newTestServer(t)
	created := createTunnelViaService(t, srv, client)
	resp := form(t, srv, "/tunnel/"+created+"/renew", url.Values{"csrf": {"nope"}}, client)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("renew without CSRF = %d, want 403", resp.StatusCode)
	}
}

// --- pages ---

// createTunnelViaService makes a tunnel directly through the store
// path the console reads.
func createTunnelViaService(t *testing.T, srv *httptest.Server, client *http.Client) string {
	t.Helper()
	resp := form(t, srv, "/tunnels/new", url.Values{"csrf": {csrfFor(t, srv, client)}}, client)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /tunnels/new = %d, body %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "one-time") && !strings.Contains(string(body), "only") {
		t.Fatalf("token page misses the warning: %s", body)
	}
	id := tunnelIDFromTokenPage(t, string(body))
	if id == "" {
		t.Fatalf("no tunnel id in the token page")
	}
	return id
}

func tunnelIDFromTokenPage(t *testing.T, body string) string {
	t.Helper()
	marker := "/tunnel/"
	at := strings.Index(body, marker)
	if at < 0 {
		return ""
	}
	rest := body[at+len(marker):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func csrfFor(t *testing.T, srv *httptest.Server, client *http.Client) string {
	t.Helper()
	resp, err := client.Get(srv.URL + "/tunnels/new")
	if err != nil {
		t.Fatalf("GET /tunnels/new: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	for _, m := range strings.Split(string(body), "\"") {
		if len(m) == 64 && isHex(m) {
			return m
		}
	}
	t.Fatalf("no CSRF token in the create form")
	return ""
}

func TestDashboardShowsTunnel(t *testing.T) {
	srv, client, st := newTestServer(t)
	ctx := t.Context()
	created, err := service.NewService(st, "localhost").Create(ctx)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	resp, err := client.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d", resp.StatusCode)
	}
	for _, want := range []string{created.Info.Hostname, "tunnels online", "pending jobs"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("dashboard misses %q", want)
		}
	}
}

func TestTunnelDetailRenders(t *testing.T) {
	srv, client, st := newTestServer(t)
	svc := service.NewService(st, "localhost")
	ctx := t.Context()
	created, err := svc.Create(ctx)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	csr := mustCSR(t, created.Info.Hostname)
	if _, err := svc.BindCertificate(ctx, created.Info.ID, created.Token, csr); err != nil {
		t.Fatalf("bind: %v", err)
	}
	resp, err := client.Get(srv.URL + "/tunnel/" + created.Info.ID)
	if err != nil {
		t.Fatalf("GET detail: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET detail = %d", resp.StatusCode)
	}
	for _, want := range []string{created.Info.Hostname, "issuing", "Raw record JSON", "Renew now", "Delete"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("detail page misses %q", want)
		}
	}
}

func TestTunnelDetailUnknownIs404(t *testing.T) {
	srv, client, _ := newTestServer(t)
	resp, err := client.Get(srv.URL + "/tunnel/does-not-exist")
	if err != nil {
		t.Fatalf("GET detail: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET detail = %d, want 404", resp.StatusCode)
	}
}

func TestDeleteFlowSoftDeletesAndRedirects(t *testing.T) {
	srv, client, st := newTestServer(t)
	svc := service.NewService(st, "localhost")
	ctx := t.Context()
	created, err := svc.Create(ctx)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// The confirm page renders.
	resp, err := client.Get(srv.URL + "/tunnel/" + created.Info.ID + "/delete")
	if err != nil {
		t.Fatalf("GET confirm: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "Delete tunnel") {
		t.Fatalf("confirm page = %d", resp.StatusCode)
	}
	// POST with the page's CSRF deletes.
	csrf := ""
	for _, m := range strings.Split(string(body), "\"") {
		if len(m) == 64 && isHex(m) {
			csrf = m
			break
		}
	}
	resp = form(t, srv, "/tunnel/"+created.Info.ID+"/delete", url.Values{"csrf": {csrf}}, client)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST delete = %d, want 303", resp.StatusCode)
	}
	if _, err := svc.Info(ctx, created.Info.ID, created.Token); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("the tunnel is still live after delete: %v", err)
	}
}

func TestRenewRedirectsBack(t *testing.T) {
	srv, client, st := newTestServer(t)
	svc := service.NewService(st, "localhost")
	ctx := t.Context()
	created, err := svc.Create(ctx)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	resp := form(t, srv, "/tunnel/"+created.Info.ID+"/renew", url.Values{"csrf": {csrfFor(t, srv, client)}}, client)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST renew = %d, want 303", resp.StatusCode)
	}
}

// --- jobs page ---

func TestJobsPageShowsRows(t *testing.T) {
	srv, client, st := newTestServer(t)
	ctx := t.Context()
	if _, err := st.AddJob(ctx, store.Job{
		CertificateID: "cert_job-1",
		TunnelID:      "jobtunnel",
		Kind:          store.JobIssue,
		Identifiers:   []string{"jobtunnel.localhost"},
		CSR:           "x",
		CreatedAtMS:   time.Now().UnixMilli(),
	}, time.Now().UnixMilli()); err != nil {
		t.Fatalf("add job: %v", err)
	}
	resp, err := client.Get(srv.URL + "/jobs")
	if err != nil {
		t.Fatalf("GET /jobs: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /jobs = %d", resp.StatusCode)
	}
	for _, want := range []string{"cert_job-1", "issue", "pending", "ISSUANCE_BACKLOG_LIMIT"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("jobs page misses %q", want)
		}
	}
}

// --- export ---

func TestExportStreamsJSONLRecords(t *testing.T) {
	srv, client, st := newTestServer(t)
	ctx := t.Context()
	svc := service.NewService(st, "localhost")
	created, err := svc.Create(ctx)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	resp, err := client.Get(srv.URL + "/export")
	if err != nil {
		t.Fatalf("GET /export: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /export = %d", resp.StatusCode)
	}
	if disp := resp.Header.Get("Content-Disposition"); !strings.Contains(disp, "attachment") {
		t.Fatalf("Content-Disposition = %q, want attachment", disp)
	}
	body, _ := io.ReadAll(resp.Body)
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	if len(lines) != 1 {
		t.Fatalf("export has %d lines, want 1", len(lines))
	}
	var rec tunnel.StoredTunnel
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatalf("line is not a StoredTunnel record: %v", err)
	}
	if rec.ID != created.Info.ID || rec.TokenHash == "" {
		t.Fatalf("record = %+v", rec)
	}
}

// --- logs ---

func TestLogsRingTailIncremental(t *testing.T) {
	srv, client, _ := newTestServer(t)
	resp, err := client.Get(srv.URL + "/logs")
	if err != nil {
		t.Fatalf("GET /logs: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /logs = %d", resp.StatusCode)
	}
	// The tail endpoint answers JSON with an entries array.
	resp, err = client.Get(srv.URL + "/logs/tail?after=0")
	if err != nil {
		t.Fatalf("GET /logs/tail: %v", err)
	}
	defer resp.Body.Close()
	var payload struct {
		Entries []logging.Entry `json:"entries"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode tail: %v", err)
	}
}

func TestLogsRingLevelFilter(t *testing.T) {
	ring := logging.NewRing(100, "warn")
	logger := logging.NewWithRing("debug", "text", ring)
	logger.Info("quiet")
	logger.Warn("loud")
	all := ring.All()
	if len(all) != 1 || all[0].Msg != "loud" {
		t.Fatalf("ring kept %d entries, want the warn only", len(all))
	}
	// The stderr handler still saw everything: NewWithRing forwards.
	_ = logger
}

// --- live ---

func TestLiveStatsShape(t *testing.T) {
	srv, client, _ := newTestServer(t)
	resp, err := client.Get(srv.URL + "/live/stats")
	if err != nil {
		t.Fatalf("GET /live/stats: %v", err)
	}
	defer resp.Body.Close()
	var stats struct {
		TunnelsOnline     int              `json:"tunnels_online"`
		Bridges           int              `json:"bridges"`
		Connections       map[string]int64 `json:"connections"`
		Bytes             map[string]int64 `json:"bytes"`
		Resets            map[string]int64 `json:"resets"`
		RateLimitedEvents int64            `json:"rate_limited_events"`
		Jobs              map[string]int64 `json:"jobs"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	for _, key := range []string{"active", "total_opened", "total_closed"} {
		if _, ok := stats.Connections[key]; !ok {
			t.Fatalf("connections misses %q", key)
		}
	}
	for _, key := range []string{"in", "out"} {
		if _, ok := stats.Bytes[key]; !ok {
			t.Fatalf("bytes misses %q", key)
		}
	}
	for _, key := range []string{"client_io", "visitor_stall", "idle", "backlog"} {
		if _, ok := stats.Resets[key]; !ok {
			t.Fatalf("resets misses %q", key)
		}
	}
	for _, key := range []string{"pending", "done", "failed"} {
		if _, ok := stats.Jobs[key]; !ok {
			t.Fatalf("jobs misses %q", key)
		}
	}
	if resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("Content-Type = %q", resp.Header.Get("Content-Type"))
	}
}

func TestLivePageRenders(t *testing.T) {
	srv, client, _ := newTestServer(t)
	resp, err := client.Get(srv.URL + "/live")
	if err != nil {
		t.Fatalf("GET /live: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /live = %d", resp.StatusCode)
	}
}

// --- helpers ---

type cookieJar struct {
	cookies map[string][]*http.Cookie
}

func (j *cookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.cookies[u.Host] = append(j.cookies[u.Host], cookies...)
}

func (j *cookieJar) Cookies(u *url.URL) []*http.Cookie {
	return j.cookies[u.Host]
}

// mustCSR builds a PEM CSR as the clients do (P-256, CN + SANs for
// the hostname and its wildcard).
func mustCSR(t *testing.T, hostname string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:            pkix.Name{CommonName: hostname},
		DNSNames:           []string{hostname, "*." + hostname},
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}, key)
	if err != nil {
		t.Fatalf("create CSR: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}
