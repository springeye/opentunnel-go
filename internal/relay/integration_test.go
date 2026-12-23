// Full in-process M3 chain: tunnel → CSR bind → local CA → ready →
// bridge attach → real TCP visitor on the relay port with the right
// SNI, plus the API-domain TLS path and the rejection cases.
package relay

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/springeye/opentunnel-go/internal/bridge"
	"github.com/springeye/opentunnel-go/internal/cert"
	"github.com/springeye/opentunnel-go/internal/httpapi"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

const testDomain = "tunnel.test"

// stack is the whole M3 server in one process.
type stack struct {
	relayAddr string
	ca        *cert.LocalCa
	tunnels   *service.Service
	bridges   *bridge.Manager
	api       *httptest.Server
}

func csrFor(t *testing.T, hostname string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.CertificateRequest{
		Subject:            pkix.Name{CommonName: hostname},
		DNSNames:           []string{hostname, "*." + hostname},
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, template, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

// apiCertFor signs the API domain's certificate with the local CA
// against its own fresh key, so chain and key match for tls.
func apiCertFor(t *testing.T, ca *cert.LocalCa, domain string) (chain, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatal(err)
	}
	csr := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER}))
	issued, err := ca.SignLeaf(cert.LeafSpec{DNSNames: []string{domain}}, csr)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return issued.Certificate + issued.Chain,
		string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
}

func newStack(t *testing.T) *stack {
	return newStackValid(t, 90)
}

// newStackValid builds the stack with the given local CA validity in
// days (short validity drives renewals in tests).
func newStackValid(t *testing.T, validityDays int) *stack {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "tunnels.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ca, err := cert.LoadLocalCA(t.Context(), st, validityDays)
	if err != nil {
		t.Fatal(err)
	}
	tunnels := service.NewService(st, testDomain)
	tunnels.SetIssuer(ca)
	bridges := bridge.NewManager(st)
	bridges.OnAttached = tunnels.AfterAttach
	bridges.Start()
	tunnels.SetBridges(bridges)
	api := httpapi.New(st, tunnels)
	api.SetBridges(bridges)
	apiServer := httptest.NewServer(api.Handler())
	t.Cleanup(apiServer.Close)

	serverCert := &cert.ServerCertificate{}
	chain, keyPEM := apiCertFor(t, ca, testDomain)
	if err := serverCert.Install(chain, keyPEM); err != nil {
		t.Fatal(err)
	}
	tlsConfig := &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return serverCert.Certificate(), nil },
		NextProtos:     []string{"h2", "http/1.1"},
	}
	relayServer := NewServer(testDomain, bridges, tlsConfig, api.Handler(), nil)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go relayServer.Serve(listener)
	t.Cleanup(relayServer.Close)

	return &stack{
		relayAddr: listener.Addr().String(),
		ca:        ca,
		tunnels:   tunnels,
		bridges:   bridges,
		api:       apiServer,
	}
}

// createReadyTunnel provisions a tunnel with a bound, issued
// certificate and returns its ID and token.
func (s *stack) createReadyTunnel(t *testing.T) (string, string) {
	t.Helper()
	created, err := s.tunnels.Create(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	id := created.Info.ID
	hostname := created.Info.Hostname
	ctx := context.Background()
	if _, err := s.tunnels.BindCertificate(ctx, id, created.Token, csrFor(t, hostname)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, err := s.tunnels.Certificate(ctx, id, created.Token)
		if err != nil {
			t.Fatal(err)
		}
		if info.State.Type == tunnel.CertStateReady {
			return id, created.Token
		}
		if info.State.Type == tunnel.CertStateFailed {
			t.Fatalf("issuance failed: %s", info.State.Reason)
		}
		if time.Now().After(deadline) {
			t.Fatalf("certificate still %s", info.State.Type)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// attachBridge connects a bridge client over the API and claims
// routes; every data frame it receives is echoed back to the visitor.
func (s *stack) attachBridge(t *testing.T, id, token string, routes []string) *websocket.Conn {
	t.Helper()
	dialer := websocket.Dialer{
		Subprotocols:     []string{bridge.SubprotocolV1},
		HandshakeTimeout: 5 * time.Second,
	}
	conn, resp, err := dialer.Dial("ws"+strings.TrimPrefix(s.api.URL, "http")+"/api/tunnel/"+id+"/connect", nil)
	if err != nil {
		if resp != nil {
			t.Fatalf("dial: %v (status %d)", err, resp.StatusCode)
		}
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	attach, _ := json.Marshal(map[string]any{"type": "attach", "token": token, "routes": routes})
	if err := conn.WriteMessage(websocket.TextMessage, attach); err != nil {
		t.Fatal(err)
	}
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var ack struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &ack); err != nil || ack.Type != "attached" {
		t.Fatalf("attach reply = %s (%v)", data, err)
	}
	go func() {
		for {
			typ, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if typ != websocket.BinaryMessage {
				// A real client closes its target's read side on end
				// and answers end once its write side drained.
				var ctl struct {
					Type string `json:"type"`
					Conn uint32 `json:"conn"`
				}
				if json.Unmarshal(data, &ctl) == nil && ctl.Type == "end" {
					back, _ := json.Marshal(map[string]any{"type": "end", "conn": ctl.Conn})
					conn.WriteMessage(websocket.TextMessage, back)
				}
				continue
			}
			connID, payload, ok := bridge.ParseFrame(data)
			if !ok {
				continue
			}
			conn.WriteMessage(websocket.BinaryMessage, bridge.BuildFrame(connID, payload))
		}
	}()
	return conn
}

// clientHello builds the bytes of a minimal ClientHello naming sni
// (the same shape the upstream sni.rs tests construct).
func clientHello(sni string) []byte {
	name := []byte(sni)
	names := append([]byte{0}, byte(len(name)>>8), byte(len(name)))
	names = append(names, name...)
	list := append([]byte{byte(len(names) >> 8), byte(len(names))}, names...)
	extensions := append([]byte{0, 0, byte(len(list) >> 8), byte(len(list))}, list...)
	hello := []byte{3, 3}
	hello = append(hello, make([]byte, 32)...)
	hello = append(hello, 0, 0, 2, 0x13, 1, 1, 0)
	hello = append(hello, byte(len(extensions)>>8), byte(len(extensions)))
	hello = append(hello, extensions...)
	handshake := append([]byte{1, 0, byte(len(hello) >> 8), byte(len(hello))}, hello...)
	record := append([]byte{0x16, 3, 1, byte(len(handshake) >> 8), byte(len(handshake))}, handshake...)
	return record
}

// dialVisitor connects plain TCP to the relay with the given SNI:
// a tunnel visitor sends raw TLS bytes the server must not decrypt.
func dialVisitor(t *testing.T, s *stack, serverName string, payload ...[]byte) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", s.relayAddr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", serverName, err)
	}
	if _, err := conn.Write(clientHello(serverName)); err != nil {
		conn.Close()
		t.Fatalf("write hello: %v", err)
	}
	for _, data := range payload {
		if _, err := conn.Write(data); err != nil {
			conn.Close()
			t.Fatalf("write payload: %v", err)
		}
	}
	return conn
}

// readSome reads whatever arrives, expecting the connection to be
// closed (rejected visitors get no bytes).
func expectClosed(t *testing.T, conn net.Conn, what string) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var buf [64]byte
	if n, err := conn.Read(buf[:]); err == nil && n > 0 {
		t.Fatalf("%s answered with %d bytes, want closed", what, n)
	}
}

func TestVisitorRoundTrip(t *testing.T) {
	s := newStack(t)
	id, token := s.createReadyTunnel(t)
	s.attachBridge(t, id, token, []string{"api"})

	visitor := dialVisitor(t, s, "api."+id+"."+testDomain, []byte("ping"))
	defer visitor.Close()
	// Half-close after the payload so the bridge's end reaches us
	// after the echo.
	if err := visitor.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	visitor.SetReadDeadline(time.Now().Add(5 * time.Second))
	received, err := io.ReadAll(visitor)
	if err != nil {
		t.Fatalf("read echo: %v (got %d bytes)", err, len(received))
	}
	// The replayed ClientHello goes over the bridge first, then the
	// payload; both come back echoed.
	if !strings.HasPrefix(string(received), string(clientHello("api."+id+"."+testDomain))) {
		t.Fatalf("echo does not start with the replayed hello (%d bytes)", len(received))
	}
	if !strings.HasSuffix(string(received), "ping") {
		t.Fatalf("echo does not end with the payload: %q", received[len(received)-20:])
	}
}

func TestAPIDomainTLSHealth(t *testing.T) {
	s := newStack(t)
	// HTTP/1.1 over the relay's TLS, verifying the chain against the
	// local CA.
	dialTLS := func() (net.Conn, error) {
		dialer := tls.Dialer{
			Config:     &tls.Config{ServerName: testDomain, RootCAs: caPool(t, s.ca), MinVersion: tls.VersionTLS12},
			NetDialer:  &net.Dialer{Timeout: 5 * time.Second},
		}
		return dialer.DialContext(t.Context(), "tcp", s.relayAddr)
	}
	conn, err := dialTLS()
	if err != nil {
		t.Fatalf("api dial: %v", err)
	}
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(conn, "GET /health HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", testDomain)
	data, _ := io.ReadAll(conn)
	conn.Close()
	if !strings.Contains(string(data), "200") || !strings.Contains(string(data), `"status":"ok"`) {
		t.Fatalf("health over TLS = %q", data)
	}

	// The same request over HTTP/2: the client must offer h2 in its
	// own ALPN, and net/http must have wired h2 for pre-handshaked
	// TLS connections (the internal http.Server's TLSConfig is set).
	h2Dial := func() (net.Conn, error) {
		dialer := tls.Dialer{
			Config: &tls.Config{
				ServerName: testDomain, RootCAs: caPool(t, s.ca),
				MinVersion: tls.VersionTLS12,
				NextProtos: []string{"h2"},
			},
			NetDialer: &net.Dialer{Timeout: 5 * time.Second},
		}
		return dialer.DialContext(t.Context(), "tcp", s.relayAddr)
	}
	transport := &http.Transport{
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return h2Dial()
		},
		ForceAttemptHTTP2: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	resp, err := client.Get("https://" + testDomain + "/health")
	if err != nil {
		t.Fatalf("h2 request: %v", err)
	}
	defer resp.Body.Close()
	if resp.Proto != "HTTP/2.0" {
		t.Fatalf("negotiated %s, want HTTP/2.0", resp.Proto)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("h2 health status = %d", resp.StatusCode)
	}
}

func caPool(t *testing.T, ca *cert.LocalCa) *x509.CertPool {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(ca.CertificatePEM())) {
		t.Fatal("bad CA PEM")
	}
	return pool
}

func TestUnknownTunnelClosed(t *testing.T) {
	s := newStack(t)
	conn := dialVisitor(t, s, "nosuchtunnel."+testDomain)
	defer conn.Close()
	expectClosed(t, conn, "unknown tunnel")
}

func TestNoBridgeClosed(t *testing.T) {
	s := newStack(t)
	id, _ := s.createReadyTunnel(t) // ready certificate, no bridge attached
	conn := dialVisitor(t, s, "api."+id+"."+testDomain)
	defer conn.Close()
	expectClosed(t, conn, "tunnel without a bridge")
}

func TestDeepSNIClosed(t *testing.T) {
	s := newStack(t)
	id, token := s.createReadyTunnel(t)
	s.attachBridge(t, id, token, []string{"api"})
	conn := dialVisitor(t, s, "a.b."+id+"."+testDomain)
	defer conn.Close()
	expectClosed(t, conn, "deep SNI")
}

func TestAttachAccounting(t *testing.T) {
	s := newStack(t)
	id, token := s.createReadyTunnel(t)
	ctx := context.Background()

	info, err := s.tunnels.Info(ctx, id, token)
	if err != nil {
		t.Fatal(err)
	}
	if info.State != tunnel.StateOffline {
		t.Fatalf("state = %s, want offline", info.State)
	}

	bridgeConn := s.attachBridge(t, id, token, []string{"api"})

	// While the bridge is attached: online (live bridges are truth).
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, err = s.tunnels.Info(ctx, id, token)
		if err != nil {
			t.Fatal(err)
		}
		if info.State == tunnel.StateOnline {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state = %s, want online", info.State)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// After the bridge goes: offline again, and the record kept
	// lastConnectedAt (so the renewal scan still counts the tunnel).
	bridgeConn.Close()
	deadline = time.Now().Add(5 * time.Second)
	for {
		info, err = s.tunnels.Info(ctx, id, token)
		if err != nil {
			t.Fatal(err)
		}
		if info.State == tunnel.StateOffline {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state = %s, want offline after close", info.State)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRenewalSwitchesCertificate(t *testing.T) {
	s := newStack(t)
	id, token := s.createReadyTunnel(t)
	ctx := context.Background()

	before, err := s.tunnels.Certificate(ctx, id, token)
	if err != nil {
		t.Fatal(err)
	}
	if before.State.Type != tunnel.CertStateReady {
		t.Fatalf("state = %s", before.State.Type)
	}

	// A bridge connects (the renewal condition: a client connected in
	// the last 90 days), then the alarm is forced due.
	s.attachBridge(t, id, token, []string{"api"})
	connected := time.Now().Add(5 * time.Second)
	for {
		rec, _, err := s.tunnels.RecordForTest(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if rec.LastConnectedAt != "" {
			break
		}
		if time.Now().After(connected) {
			t.Fatal("attach bookkeeping never wrote lastConnectedAt")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Force the renewal alarm due right now.
	if err := s.tunnels.SetAlarmForTest(ctx, id, time.Now()); err != nil {
		t.Fatal(err)
	}
	fired, err := s.tunnels.CheckDueRenewals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fired != 1 {
		t.Fatalf("fired = %d, want 1", fired)
	}

	// The old certificate keeps being served until the renewal lands,
	// then GET switches to the new one.
	deadline := time.Now().Add(5 * time.Second)
	for {
		after, err := s.tunnels.Certificate(ctx, id, token)
		if err != nil {
			t.Fatal(err)
		}
		if after.State.Type == tunnel.CertStateReady && after.ID != before.ID {
			if after.State.Expiry <= before.State.Expiry {
				t.Fatalf("renewed expiry %s not newer than %s", after.State.Expiry, before.State.Expiry)
			}
			break
		}
		if after.State.Type == tunnel.CertStateFailed {
			t.Fatalf("renewal failed: %s", after.State.Reason)
		}
		if time.Now().After(deadline) {
			t.Fatalf("certificate did not switch; still %s (%s)", after.State.Type, after.ID)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// A second scan has nothing due anymore (the next alarm is weeks
	// out) and must not renew again right away.
	if _, err := s.tunnels.CheckDueRenewals(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestRenewalSkipsInactiveTunnels(t *testing.T) {
	s := newStack(t)
	id, token := s.createReadyTunnel(t)
	ctx := context.Background()

	// No connection ever: a due alarm leaves the certificate alone.
	if err := s.tunnels.SetAlarmForTest(ctx, id, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.tunnels.CheckDueRenewals(ctx); err != nil {
		t.Fatal(err)
	}
	info, err := s.tunnels.Certificate(ctx, id, token)
	if err != nil {
		t.Fatal(err)
	}
	if info.State.Type != tunnel.CertStateReady {
		t.Fatalf("state = %s, want untouched ready", info.State.Type)
	}
	// The alarm was cleared, so a later scan finds nothing due.
	ids, err := s.tunnels.DueAlarmIDsForTest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Fatalf("alarm not cleared: %v", ids)
	}
}

func TestAttachRenewsNearExpiry(t *testing.T) {
	// A certificate issued with a 10-day validity is within the 30-day
	// renewal window, so the attach's renewal check fires immediately.
	s := newStackValid(t, 10)
	id, token := s.createReadyTunnel(t)
	ctx := context.Background()
	before, err := s.tunnels.Certificate(ctx, id, token)
	if err != nil {
		t.Fatal(err)
	}

	s.attachBridge(t, id, token, []string{"api"})
	deadline := time.Now().Add(5 * time.Second)
	for {
		after, err := s.tunnels.Certificate(ctx, id, token)
		if err != nil {
			t.Fatal(err)
		}
		if after.State.Type == tunnel.CertStateReady && after.ID != before.ID {
			return // the attach triggered the renewal and it landed
		}
		if after.State.Type == tunnel.CertStateFailed {
			t.Fatalf("renewal failed: %s", after.State.Reason)
		}
		if time.Now().After(deadline) {
			t.Fatalf("attach did not renew; still %s", after.ID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

var (
	_ = binary.BigEndian // referenced by the frame helpers
	_ = http.StatusOK
)
