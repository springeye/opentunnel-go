// Rate limit tests against the API: per client address (with
// CF-Connecting-IP believed only from trusted proxies), per tunnel new
// certificates, and the issuance backlog — scenarios ported from the
// upstream crates/opentunnel-server/tests/limits.rs.
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/limits"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/limits.db")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// limitsServer builds the API over fresh store/service/limits.
func limitsServer(t *testing.T, st *store.Store, proxies string, createPerHour, createBurst, issuePerDay, issueBurst, backlog int64) (*httptest.Server, *service.Service, *limits.Limits) {
	t.Helper()
	svc := service.NewService(st, "example.test")
	lim := limits.New(st, mustProxies(t, proxies), createPerHour, createBurst, issuePerDay, issueBurst, backlog)
	svc.SetLimits(lim)
	api := New(st, svc)
	api.SetLimits(lim)
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(srv.Close)
	return srv, svc, lim
}

func mustProxies(t *testing.T, value string) limits.TrustedProxies {
	t.Helper()
	p, err := limits.ParseTrustedProxies(value)
	if err != nil {
		t.Fatalf("parse proxies: %v", err)
	}
	return p
}

// post sends a JSON POST and returns status, Retry-After and body.
func post(t *testing.T, srv *httptest.Server, path, token, body string, header map[string]string) (int, string, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL+path, io.NopCloser(newReader(body)))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var parsed map[string]any
	json.Unmarshal(raw, &parsed)
	return resp.StatusCode, resp.Header.Get("Retry-After"), parsed
}

type stringReader struct{ s string }

func newReader(s string) *stringReader { return &stringReader{s} }
func (r *stringReader) Read(p []byte) (int, error) {
	if len(r.s) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.s)
	r.s = r.s[n:]
	return n, nil
}

// create posts an empty tunnel creation.
func createLimits(t *testing.T, srv *httptest.Server, header map[string]string) (int, string, map[string]any) {
	t.Helper()
	return post(t, srv, "/api/tunnel", "", "{}", header)
}

func bindCSR(t *testing.T, srv *httptest.Server, id, token, csr string) (int, string, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"csr": csr})
	return post(t, srv, "/api/tunnel/"+id+"/certificate", token, string(body), nil)
}

// markReady sets the tunnel's certificate to `ready` (the local CA
// would have), so the next bind is a new-certificate bind and not a
// 409 in-progress conflict.
func markReady(t *testing.T, st *store.Store, id string) {
	t.Helper()
	loaded, found, err := st.LoadTunnel(t.Context(), id)
	if err != nil || !found {
		t.Fatalf("load tunnel: %v %v", found, err)
	}
	rec := loaded.Record
	if rec.Certificate != nil && rec.Certificate.State.Type == tunnel.CertStateIssuing {
		rec.Certificate.State.Type = tunnel.CertStateReady
		rec.Certificate.State.Expiry = "2030-01-01T00:00:00.000Z"
		if _, err := st.SaveTunnel(t.Context(), rec, loaded.Revision); err != nil {
			t.Fatalf("save tunnel: %v", err)
		}
	}
}

func TestLimitsTunnelsPerClientAddress(t *testing.T) {
	st := openStore(t)
	srv, _, _ := limitsServer(t, st, "", 2, 2, 5, 5, 0)

	if status, _, _ := createLimits(t, srv, nil); status != 201 {
		t.Fatalf("first create = %d", status)
	}
	if status, _, _ := createLimits(t, srv, nil); status != 201 {
		t.Fatalf("second create = %d", status)
	}
	status, retry, body := createLimits(t, srv, nil)
	if status != 429 {
		t.Fatalf("third create = %d, want 429", status)
	}
	// One every 30 minutes after the burst (interval 1_800_000 ms).
	seconds, _ := strconv.Atoi(retry)
	if seconds < 1790 || seconds > 1800 {
		t.Fatalf("Retry-After = %q, want ~1800", retry)
	}
	if body["_tag"] != "RateLimitedError" {
		t.Fatalf("body = %v", body)
	}
	// Not a trusted proxy: a spoofed CF-Connecting-IP is ignored and
	// still counts against the sender's address.
	for _, spoofed := range []string{"203.0.113.1", "203.0.113.2", "2001:db8::1"} {
		status, _, _ = createLimits(t, srv, map[string]string{"CF-Connecting-IP": spoofed})
		if status != 429 {
			t.Fatalf("spoofed %s create = %d, want 429", spoofed, status)
		}
	}
}

func TestBelievesClientHeaderFromTrustedProxies(t *testing.T) {
	st := openStore(t)
	// Requests come from loopback, standing in for Cloudflare.
	srv, _, _ := limitsServer(t, st, "127.0.0.0/8", 1, 1, 5, 5, 0)

	if status, _, _ := createLimits(t, srv, map[string]string{"CF-Connecting-IP": "203.0.113.1"}); status != 201 {
		t.Fatalf("first = %d", status)
	}
	if status, _, _ := createLimits(t, srv, map[string]string{"CF-Connecting-IP": "203.0.113.1"}); status != 429 {
		t.Fatalf("second = %d, want 429", status)
	}
	if status, _, _ := createLimits(t, srv, map[string]string{"CF-Connecting-IP": "203.0.113.2"}); status != 201 {
		t.Fatalf("other address = %d", status)
	}
	// IPv6 clients count by /64.
	if status, _, _ := createLimits(t, srv, map[string]string{"CF-Connecting-IP": "2001:db8:0:1::1"}); status != 201 {
		t.Fatalf("v6 first = %d", status)
	}
	if status, _, _ := createLimits(t, srv, map[string]string{"CF-Connecting-IP": "2001:db8:0:1::ffff"}); status != 429 {
		t.Fatalf("v6 same /64 = %d, want 429", status)
	}
	if status, _, _ := createLimits(t, srv, map[string]string{"CF-Connecting-IP": "2001:db8:0:2::1"}); status != 201 {
		t.Fatalf("v6 other /64 = %d", status)
	}
	// Without the header, the proxy's own address.
	if status, _, _ := createLimits(t, srv, nil); status != 201 {
		t.Fatalf("proxy itself first = %d", status)
	}
	if status, _, _ := createLimits(t, srv, nil); status != 429 {
		t.Fatalf("proxy itself second = %d, want 429", status)
	}
}

func TestLimitsNewCertificatesPerTunnel(t *testing.T) {
	st := openStore(t)
	// No issuer: binds stay `issuing`, which also feeds the backlog
	// tests elsewhere; the rate limit sits on the new-CSR path.
	srv, svc, _ := limitsServer(t, st, "", 0, 0, 1, 1, 0)

	created, err := svc.Create(t.Context())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	hostname := created.Info.Hostname
	first := tunnelCSR(t, hostname)

	// First new CSR: allowed (burst 1).
	if status, _, _ := bindCSR(t, srv, created.Info.ID, created.Token, first); status != 202 {
		t.Fatalf("first bind = %d", status)
	}
	markReady(t, st, created.Info.ID)
	// The same CSR again does not count (a resumed provision).
	for i := 0; i < 3; i++ {
		if status, _, _ := bindCSR(t, srv, created.Info.ID, created.Token, first); status != 202 {
			t.Fatalf("same-CSR bind %d = %d, want 202", i, status)
		}
	}
	// A new CSR is limited: budget spent.
	status, retry, body := bindCSR(t, srv, created.Info.ID, created.Token, tunnelCSR(t, hostname))
	if status != 429 {
		t.Fatalf("second new CSR = %d, want 429", status)
	}
	if body["_tag"] != "RateLimitedError" {
		t.Fatalf("body = %v", body)
	}
	seconds, _ := strconv.Atoi(retry)
	if seconds < 86390 {
		t.Fatalf("Retry-After = %q, want ~86400", retry)
	}
	// Another tunnel has its own budget.
	other, err := svc.Create(t.Context())
	if err != nil {
		t.Fatalf("create other: %v", err)
	}
	if s, _, _ := bindCSR(t, srv, other.Info.ID, other.Token, tunnelCSR(t, other.Info.Hostname)); s != 202 {
		t.Fatalf("other tunnel bind = %d, want 202", s)
	}
}

func TestRefusesNewIssuanceWhileBacklogFull(t *testing.T) {
	st := openStore(t)
	srv, svc, _ := limitsServer(t, st, "", 0, 0, 5, 5, 1)

	// Two pending certificate jobs: over the limit of 1. M7 counts
	// the backlog from the jobs table's pending rows, like upstream
	// (previously the tunnels.issuing column, a local-CA stand-in).
	for i := 0; i < 2; i++ {
		if _, err := st.AddJob(context.Background(), store.Job{
			CertificateID: fmt.Sprintf("cert_backlog-%d", i),
			TunnelID:      "backlog",
			Kind:          store.JobIssue,
			Identifiers:   []string{"backlog.localhost"},
			CSR:           "x",
			CreatedAtMS:   time.Now().UnixMilli(),
		}, time.Now().UnixMilli()); err != nil {
			t.Fatalf("add job: %v", err)
		}
	}
	status, retry, body := createLimits(t, srv, nil)
	if status != 503 {
		t.Fatalf("create = %d, want 503", status)
	}
	if retry != "30" {
		t.Fatalf("Retry-After = %q, want 30", retry)
	}
	if body["_tag"] != "ServiceUnavailableError" {
		t.Fatalf("body = %v", body)
	}
	// Reads are not affected.
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/tunnel/x", nil)
	req.Header.Set("Authorization", "Bearer bad")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("GET = %d, want 404", resp.StatusCode)
	}
	// A bind (a new certificate) is refused with the same 503.
	created, err := svc.Create(context.Background())
	if err != nil {
		t.Fatalf("create via service: %v", err)
	}
	if status, _, body := bindCSR(t, srv, created.Info.ID, created.Token, tunnelCSR(t, created.Info.Hostname)); status != 503 {
		t.Fatalf("bind while backlogged = %d, body %v, want 503", status, body)
	}
}
