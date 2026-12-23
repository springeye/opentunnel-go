// Bridge session integration tests: attach variants, close codes,
// route claims, sweep, DELETE and visitor injection.
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/springeye/opentunnel-go/internal/store"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

type harness struct {
	t   *testing.T
	m   *Manager
	srv *httptest.Server
}

func newHarness(t *testing.T, stale, attachTimeout time.Duration) *harness {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "tunnels.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	m := NewManager(st)
	m.StaleAfter = stale
	m.AttachTimeout = attachTimeout
	m.SweepInterval = 20 * time.Millisecond
	m.Start()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/tunnel/{id}/connect", m.UpgradeHandler())
	srv := httptest.NewServer(mux)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return &harness{t: t, m: m, srv: srv}
}

// seedTunnel inserts a tunnel and returns its token.
func (h *harness) seedTunnel(id string, ready bool) string {
	h.t.Helper()
	token, err := tunnel.Token()
	if err != nil {
		h.t.Fatal(err)
	}
	rec := &tunnel.StoredTunnel{
		Version:   1,
		ID:        id,
		Hostname:  id + ".example.test",
		TokenHash: tunnel.HashToken(token),
		CreatedAt: "2026-01-01T00:00:00.000Z",
	}
	if ready {
		rec.Certificate = &tunnel.CertificateInfo{
			ID: "cert_" + id,
			State: tunnel.CertificateState{
				Type:        tunnel.CertStateReady,
				Certificate: "CERT",
				Chain:       "CHAIN",
				Expiry:      "2030-01-01T00:00:00.000Z",
			},
		}
	}
	if _, err := h.m.store.SaveTunnel(context.Background(), rec, 0); err != nil {
		h.t.Fatalf("save tunnel: %v", err)
	}
	return token
}

// dial connects a WebSocket bridge client with the given subprotocols.
func (h *harness) dial(id string, subprotocols ...string) *wsClient {
	h.t.Helper()
	dialer := websocket.Dialer{Subprotocols: subprotocols, HandshakeTimeout: 5 * time.Second}
	url := "ws" + strings.TrimPrefix(h.srv.URL, "http") + "/api/tunnel/" + id + "/connect"
	conn, resp, err := dialer.Dial(url, nil)
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		h.t.Fatalf("dial: %v (status %d)", err, status)
	}
	h.t.Cleanup(func() { conn.Close() })
	return &wsClient{conn: conn}
}

// wsClient wraps a test-side WebSocket connection, serializing every
// write: gorilla allows one concurrent writer per connection, and the
// visitor tests write from background goroutines.
type wsClient struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (c *wsClient) write(kind int, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn.WriteMessage(kind, data)
}

func sendJSON(t *testing.T, c *wsClient, value any) {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.write(websocket.TextMessage, b); err != nil {
		t.Fatalf("send %v: %v", value, err)
	}
}

// readControl reads the next text message as a JSON object.
func readControl(t *testing.T, c *wsClient) map[string]any {
	t.Helper()
	for {
		kind, data, err := c.conn.ReadMessage()
		if err != nil {
			t.Fatalf("read control: %v", err)
		}
		if kind != websocket.TextMessage {
			continue
		}
		var value map[string]any
		if err := json.Unmarshal(data, &value); err != nil {
			t.Fatalf("control JSON: %v", err)
		}
		return value
	}
}

// expectClose reads until the connection closes and checks the code
// and reason.
func expectClose(t *testing.T, c *wsClient, code int, reason string) {
	t.Helper()
	for {
		_, _, err := c.conn.ReadMessage()
		if err == nil {
			continue
		}
		var closeErr *websocket.CloseError
		if !errors.As(err, &closeErr) {
			t.Fatalf("expected close %d %q, got %v", code, reason, err)
		}
		if closeErr.Code != code {
			t.Fatalf("close code = %d, want %d (reason %q)", closeErr.Code, code, closeErr.Text)
		}
		if reason != "" && closeErr.Text != reason {
			t.Fatalf("close reason = %q, want %q", closeErr.Text, reason)
		}
		return
	}
}

type attachRequest struct {
	Type    string   `json:"type"`
	Token   string   `json:"token"`
	Routes  []string `json:"routes,omitempty"`
	Client  *struct {
		Version  string `json:"version"`
		MaxConns uint64 `json:"max_conns"`
	} `json:"client,omitempty"`
}

func attachWithMaxConns(token string, routes []string, maxConns uint64) map[string]any {
	request := map[string]any{
		"type":  "attach",
		"token": token,
	}
	if routes != nil {
		request["routes"] = routes
	}
	if maxConns > 0 {
		request["client"] = map[string]any{"version": "test", "max_conns": maxConns}
	}
	return request
}

func TestAttachSuccessAndPingEcho(t *testing.T) {
	h := newHarness(t, time.Minute, 5*time.Second)
	token := h.seedTunnel("readytunnel", true)
	conn := h.dial("readytunnel", SubprotocolV1)

	// routes: duplicates collapse in order; non-string entries are
	// ignored (upstream filter_map(Value::as_str)).
	attach := map[string]any{
		"type":   "attach",
		"token":  token,
		"routes": []any{"@", "api", "api", 0},
	}
	sendJSON(t, conn, attach)
	attached := readControl(t, conn)
	if attached["type"] != "attached" {
		t.Fatalf("expected attached, got %v", attached)
	}
	if session, _ := attached["session"].(string); !strings.HasPrefix(session, "sess_") {
		t.Errorf("session = %v", attached["session"])
	}
	if !reflect.DeepEqual(attached["routes"], []any{"@", "api"}) {
		t.Errorf("routes = %v (duplicates must collapse, order kept)", attached["routes"])
	}
	if attached["heartbeat_ms"] != float64(HeartbeatMS) || attached["idle_timeout_ms"] != float64(IdleTimeoutMS) {
		t.Errorf("heartbeat/idle = %v/%v, want %d/%d", attached["heartbeat_ms"], attached["idle_timeout_ms"], HeartbeatMS, IdleTimeoutMS)
	}

	// ping echoes time_sent verbatim.
	sendJSON(t, conn, map[string]any{"type": "ping", "time_sent": 1700000000000})
	pong := readControl(t, conn)
	if pong["type"] != "pong" || pong["time_sent"] != float64(1700000000000) {
		t.Errorf("pong = %v", pong)
	}
}

func TestAttachErrorVariants(t *testing.T) {
	h := newHarness(t, time.Minute, 5*time.Second)
	token := h.seedTunnel("readytunnel", true)
	issuingToken := h.seedTunnel("issuingtunnel", false)

	cases := []struct {
		name      string
		tunnelID  string
		token     string
		routes    []string
		code      string
		noCodeRow bool // close without an attach_error row
	}{
		{"unknown tunnel", "nosuchtunnel", "tok", []string{"@"}, CodeBadToken, false},
		{"bad token", "readytunnel", "wrong token", []string{"@"}, CodeBadToken, false},
		{"cert not ready", "issuingtunnel", issuingToken, []string{"@"}, CodeCertNotReady, false},
		{"invalid route", "readytunnel", token, []string{"Bad.Route"}, CodeInvalidRoute, false},
		{"empty routes", "readytunnel", token, []string{}, CodeInvalidRoute, false},
		{"too many routes for one attach", "readytunnel", token, manyRoutes("r", 129), CodeTooManyRoutes, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			conn := h.dial(testCase.tunnelID, SubprotocolV1)
			sendJSON(t, conn, attachWithMaxConns(testCase.token, testCase.routes, 0))
			row := readControl(t, conn)
			if row["type"] != "attach_error" || row["code"] != testCase.code {
				t.Fatalf("attach_error = %v, want code %s", row, testCase.code)
			}
			expectClose(t, conn, 1008, "")
		})
	}
}

func manyRoutes(prefix string, count int) []string {
	routes := make([]string, count)
	for i := range routes {
		routes[i] = prefix + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676%26))
	}
	return routes
}

func TestAttachRequiresTokenAndControl(t *testing.T) {
	h := newHarness(t, time.Minute, 5*time.Second)
	h.seedTunnel("readytunnel", true)

	// A non-attach first message: attach required.
	conn := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, conn, map[string]any{"type": "ping", "time_sent": 1})
	expectClose(t, conn, 1008, reasonAttachRequired)

	// A non-object text message: invalid control.
	conn = h.dial("readytunnel", SubprotocolV1)
	if err := conn.write(websocket.TextMessage, []byte("not json")); err != nil {
		t.Fatal(err)
	}
	expectClose(t, conn, 1008, reasonInvalidControl)

	// Binary before attach: attach required.
	conn = h.dial("readytunnel", SubprotocolV1)
	if err := conn.write(websocket.BinaryMessage, []byte("early")); err != nil {
		t.Fatal(err)
	}
	expectClose(t, conn, 1008, reasonAttachRequired)
}

func TestAttachTimeout(t *testing.T) {
	h := newHarness(t, time.Minute, 150*time.Millisecond)
	h.seedTunnel("readytunnel", true)
	conn := h.dial("readytunnel", SubprotocolV1)
	expectClose(t, conn, 1008, reasonAttachTimeout)
}

func TestOversizedMessageBeforeAttach(t *testing.T) {
	h := newHarness(t, time.Minute, 5*time.Second)
	h.seedTunnel("readytunnel", true)
	conn := h.dial("readytunnel", SubprotocolV1)
	big := make([]byte, MaxMessage+1)
	if err := conn.write(websocket.TextMessage, big); err != nil {
		t.Fatal(err)
	}
	expectClose(t, conn, 1009, "")
}

func TestRouteConflictAndRelease(t *testing.T) {
	h := newHarness(t, time.Minute, 5*time.Second)
	token := h.seedTunnel("readytunnel", true)

	first := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, first, attachWithMaxConns(token, []string{"api"}, 0))
	readControl(t, first)

	// A second bridge claiming the same route conflicts.
	second := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, second, attachWithMaxConns(token, []string{"api"}, 0))
	row := readControl(t, second)
	if row["type"] != "attach_error" || row["code"] != CodeRouteConflict {
		t.Fatalf("attach_error = %v", row)
	}
	expectClose(t, second, 1008, reasonRouteConflict)

	// A distinct route is fine.
	third := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, third, attachWithMaxConns(token, []string{"web"}, 0))
	if attached := readControl(t, third); attached["type"] != "attached" {
		t.Fatalf("expected attached, got %v", attached)
	}

	// Once the first bridge is gone its routes are given away.
	first.conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		retry := h.dial("readytunnel", SubprotocolV1)
		sendJSON(t, retry, attachWithMaxConns(token, []string{"api"}, 0))
		kind, data, err := retry.conn.ReadMessage()
		if err != nil {
			t.Fatalf("read after release: %v", err)
		}
		var value map[string]any
		json.Unmarshal(data, &value)
		retry.conn.Close()
		if value["type"] == "attached" && kind == websocket.TextMessage {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("route api never released; last row %v", value)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestTunnelRouteCap(t *testing.T) {
	h := newHarness(t, time.Minute, 5*time.Second)
	token := h.seedTunnel("readytunnel", true)

	first := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, first, attachWithMaxConns(token, manyRoutes("a", 128), 0))
	if attached := readControl(t, first); attached["type"] != "attached" {
		t.Fatalf("first attach = %v", attached)
	}
	second := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, second, attachWithMaxConns(token, manyRoutes("b", 128), 0))
	if attached := readControl(t, second); attached["type"] != "attached" {
		t.Fatalf("second attach = %v (256 routes total expected)", attached)
	}

	third := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, third, attachWithMaxConns(token, []string{"one"}, 0))
	row := readControl(t, third)
	if row["type"] != "attach_error" || row["code"] != CodeTooManyRoutes {
		t.Fatalf("attach_error = %v", row)
	}
}

func TestSilentBridgeSwept(t *testing.T) {
	h := newHarness(t, 200*time.Millisecond, 5*time.Second)
	token := h.seedTunnel("readytunnel", true)
	conn := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, conn, attachWithMaxConns(token, []string{"api"}, 0))
	readControl(t, conn)

	// The bridge says nothing; the sweep retires it with 1001 and
	// releases its routes.
	expectClose(t, conn, 1001, reasonIdleTimeout)

	after := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, after, attachWithMaxConns(token, []string{"api"}, 0))
	if attached := readControl(t, after); attached["type"] != "attached" {
		t.Fatalf("route api not released after sweep: %v", attached)
	}
}

func TestDeleteClosesBridges(t *testing.T) {
	h := newHarness(t, time.Minute, 5*time.Second)
	token := h.seedTunnel("readytunnel", true)
	conn := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, conn, attachWithMaxConns(token, []string{"api"}, 0))
	readControl(t, conn)

	h.m.CloseTunnel("readytunnel")
	expectClose(t, conn, 1000, reasonDeleted)

	// Mark the record deleted, as DELETE does before closing bridges.
	// The attach bookkeeping may write online/lastConnectedAt
	// concurrently, so retry on a lost race.
	deadline := time.Now().Add(5 * time.Second)
	for {
		loaded, found, _ := h.m.store.LoadTunnel(context.Background(), "readytunnel")
		if !found {
			t.Fatal("tunnel vanished")
		}
		if loaded.Record.IsDeleted() {
			break
		}
		loaded.Record.DeletedAt = "2026-12-23T00:00:00.000Z"
		if _, err := h.m.store.SaveTunnel(context.Background(), loaded.Record, loaded.Revision); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("could not mark the record deleted")
		}
		time.Sleep(10 * time.Millisecond)
	}

	after := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, after, attachWithMaxConns(token, []string{"api"}, 0))
	row := readControl(t, after)
	if row["type"] != "attach_error" || row["code"] != CodeBadToken {
		t.Fatalf("deleted tunnel attach = %v, want bad_token", row)
	}
}

// pipePair returns a visitor connection backed by net.Pipe: bridgeSide
// is registered with the manager, visitorSide is driven by the test.
func pipePair() (bridgeSide net.Conn, visitorSide net.Conn) {
	return net.Pipe()
}

func TestVisitorInjection(t *testing.T) {
	h := newHarness(t, time.Minute, 5*time.Second)
	token := h.seedTunnel("readytunnel", true)
	conn := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, conn, attachWithMaxConns(token, []string{"api"}, 0))
	readControl(t, conn)

	// Unknown route or missing bridge: refused, so the SNI relay (M3)
	// closes the visitor.
	if _, err := h.m.RegisterVisitor("readytunnel", "nope", "sni", "peer", "alpn", nil); !errors.Is(err, ErrUnknownRoute) {
		t.Fatalf("unknown route err = %v", err)
	}
	if _, err := h.m.RegisterVisitor("othertunnel", "api", "sni", "peer", "alpn", nil); !errors.Is(err, ErrUnknownRoute) {
		t.Fatalf("unknown tunnel err = %v", err)
	}

	bridgeSide, visitorSide := pipePair()
	connID, err := h.m.RegisterVisitor("readytunnel", "api", "api.demo", "203.0.113.9", "h2", bridgeSide)
	if err != nil {
		t.Fatalf("register visitor: %v", err)
	}
	open := readControl(t, conn)
	if open["type"] != "open" || uint32(open["conn"].(float64)) != connID ||
		open["peer"] != "203.0.113.9" || open["sni"] != "api.demo" || open["alpn"] != "h2" {
		t.Fatalf("open = %v, want conn %d", open, connID)
	}

	// Visitor → bridge: ClientHello goes out as a data frame.
	hello := []byte("ClientHello")
	go func() {
		visitorSide.Write(hello)
	}()
	kind, data, err := conn.conn.ReadMessage()
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	if kind != websocket.BinaryMessage {
		t.Fatalf("frame kind = %d", kind)
	}
	frameConn, payload, ok := ParseFrame(data)
	if !ok || frameConn != connID || !reflect.DeepEqual(payload, hello) {
		t.Fatalf("frame conn=%d payload=%q ok=%v", frameConn, payload, ok)
	}

	// Bridge → visitor: a large write arrives as <=32 KiB frames and
	// the visitor sees it reassembled.
	big := make([]byte, 70000)
	for i := range big {
		big[i] = byte(i % 251)
	}
	go func() {
		for offset := 0; offset < len(big); offset += MaxPayloadSize {
			end := offset + MaxPayloadSize
			if end > len(big) {
				end = len(big)
			}
			conn.write(websocket.BinaryMessage, BuildFrame(connID, big[offset:end]))
		}
	}()
	got := make([]byte, 0, len(big))
	buf := make([]byte, 4096)
	for len(got) < len(big) {
		n, err := visitorSide.Read(buf)
		if err != nil {
			t.Fatalf("visitor read: %v", err)
		}
		got = append(got, buf[:n]...)
	}
	if !reflect.DeepEqual(got, big) {
		t.Fatalf("visitor got %d bytes, want %d", len(got), len(big))
	}

	// end: the visitor side sees the connection close after its data.
	sendJSON(t, conn, map[string]any{"type": "end", "conn": connID})
	visitorSide.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		_, err := visitorSide.Read(buf)
		if err != nil {
			break // closed by the half-close mapping
		}
	}

	// reset: the visitor is aborted right away.
	resetSide, resetVisitor := pipePair()
	resetID, err := h.m.RegisterVisitor("readytunnel", "api", "sni", "peer", "alpn", resetSide)
	if err != nil {
		t.Fatalf("register second visitor: %v", err)
	}
	readControl(t, conn) // open
	sendJSON(t, conn, map[string]any{"type": "reset", "conn": resetID, "code": "client_io_error"})
	if err := resetVisitor.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	_, err = resetVisitor.Read(buf)
	if err == nil {
		t.Fatal("reset visitor still readable")
	}
}

func TestVisitorConnectionCaps(t *testing.T) {
	h := newHarness(t, time.Minute, 5*time.Second)
	token := h.seedTunnel("readytunnel", true)
	conn := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, conn, attachWithMaxConns(token, []string{"api"}, 1))
	readControl(t, conn)

	first, _ := pipePair()
	if _, err := h.m.RegisterVisitor("readytunnel", "api", "sni", "peer", "alpn", first); err != nil {
		t.Fatalf("first visitor: %v", err)
	}
	readControl(t, conn) // open
	second, _ := pipePair()
	if _, err := h.m.RegisterVisitor("readytunnel", "api", "sni", "peer", "alpn", second); !errors.Is(err, ErrTooManyConnections) {
		t.Fatalf("second visitor err = %v, want ErrTooManyConnections", err)
	}
}
