// The GET /api/tunnel/:id/connect route: subprotocol negotiation and a
// real-TLS-listener smoke test proving the full attach roundtrip.
package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/springeye/opentunnel-go/internal/bridge"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

func newBridgeAPI(t *testing.T) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "tunnels.db"))
	if err != nil {
		t.Fatal(err)
	}
	tunnels := service.NewService(st, "example.test")
	bridges := bridge.NewManager(st)
	tunnels.SetBridges(bridges)
	api := New(st, tunnels)
	api.SetBridges(bridges)
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(func() { srv.Close(); st.Close() })
	return srv, st
}

func seedReady(t *testing.T, st *store.Store, id string) string {
	t.Helper()
	token, err := tunnel.Token()
	if err != nil {
		t.Fatal(err)
	}
	rec := &tunnel.StoredTunnel{
		Version:   1,
		ID:        id,
		Hostname:  id + ".example.test",
		TokenHash: tunnel.HashToken(token),
		CreatedAt: "2026-01-01T00:00:00.000Z",
		Certificate: &tunnel.CertificateInfo{
			ID: "cert_" + id,
			State: tunnel.CertificateState{
				Type: tunnel.CertStateReady, Certificate: "C", Chain: "C",
				Expiry: "2030-01-01T00:00:00.000Z",
			},
		},
	}
	if _, err := st.SaveTunnel(context.Background(), rec, 0); err != nil {
		t.Fatal(err)
	}
	return token
}

// TestConnectSubprotocolNegotiation: a missing or unsupported
// subprotocol answers 426; the supported one upgrades and echoes.
func TestConnectSubprotocolNegotiation(t *testing.T) {
	srv, _ := newBridgeAPI(t)

	resp, err := http.Get(srv.URL + "/api/tunnel/whatever/connect")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUpgradeRequired {
		t.Fatalf("no subprotocol: status = %d, want 426", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/plain" {
		t.Errorf("content type = %q", got)
	}

	// The client offers a future version first: the server still picks
	// the newest it supports.
	dialer := websocket.Dialer{
		Subprotocols:     []string{"future-v9", bridge.SubprotocolV1},
		HandshakeTimeout: 5 * time.Second,
	}
	conn, resp, err := dialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/tunnel/whatever/connect", nil)
	if err != nil {
		if resp != nil {
			t.Fatalf("dial: %v (status %d)", err, resp.StatusCode)
		}
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if sub := conn.Subprotocol(); sub != bridge.SubprotocolV1 {
		t.Errorf("negotiated subprotocol = %q, want %q", sub, bridge.SubprotocolV1)
	}
}

// TestConnectSmokeTLS runs the full stack on a real TLS port and
// proves: upgrade, subprotocol echo, attach -> attached roundtrip.
func TestConnectSmokeTLS(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "tunnels.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tunnels := service.NewService(st, "example.test")
	bridges := bridge.NewManager(st)
	tunnels.SetBridges(bridges)
	api := New(st, tunnels)
	api.SetBridges(bridges)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	tlsListener := tls.NewListener(listener, &tls.Config{Certificates: []tls.Certificate{selfSignedCert(t)}})
	server := &http.Server{Handler: api.Handler()}
	go server.Serve(tlsListener)
	defer server.Close()

	id := "smoketunnel"
	token := seedReady(t, st, id)

	dialer := websocket.Dialer{
		Subprotocols:     []string{bridge.SubprotocolV1},
		HandshakeTimeout: 5 * time.Second,
		TLSClientConfig:  &tls.Config{InsecureSkipVerify: true}, // self-signed test cert
	}
	url := "wss://" + listener.Addr().String() + "/api/tunnel/" + id + "/connect"
	conn, resp, err := dialer.Dial(url, nil)
	if err != nil {
		if resp != nil {
			t.Fatalf("dial: %v (status %d)", err, resp.StatusCode)
		}
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if sub := conn.Subprotocol(); sub != bridge.SubprotocolV1 {
		t.Errorf("negotiated subprotocol = %q, want %q", sub, bridge.SubprotocolV1)
	}

	attach, _ := json.Marshal(map[string]any{
		"type":   "attach",
		"token":  token,
		"routes": []string{"@"},
	})
	if err := conn.WriteMessage(websocket.TextMessage, attach); err != nil {
		t.Fatal(err)
	}
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var attached map[string]any
	if err := json.Unmarshal(data, &attached); err != nil {
		t.Fatal(err)
	}
	if attached["type"] != "attached" {
		t.Fatalf("attach -> %v, want attached", attached)
	}
	if attached["heartbeat_ms"] != float64(15000) || attached["idle_timeout_ms"] != float64(45000) {
		t.Errorf("heartbeat/idle = %v/%v", attached["heartbeat_ms"], attached["idle_timeout_ms"])
	}
	if session, _ := attached["session"].(string); !strings.HasPrefix(session, "sess_") {
		t.Errorf("session = %v", attached["session"])
	}
}

// selfSignedCert mints a throwaway certificate for the TLS listener.
func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return pair
}
