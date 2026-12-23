// Package relay serves the public TLS port: reads the ClientHello,
// then either terminates TLS for the API domain or carries the raw
// stream over the tunnel's bridge without decrypting it, per
// crates/opentunnel-server/src/relay.rs.
package relay

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/springeye/opentunnel-go/internal/bridge"
	"github.com/springeye/opentunnel-go/internal/netutil"
	"github.com/springeye/opentunnel-go/internal/sni"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

// ClientHelloTimeout bounds how long the inspection of a new
// connection may take (upstream relay.rs CLIENT_HELLO_TIMEOUT).
const ClientHelloTimeout = 10 * time.Second

// TunnelID extracts the tunnel ID from `<id>.<domain>` or
// `<route>.<id>.<domain>` (upstream relay.rs tunnel_id).
func TunnelID(hostname, domain string) (string, bool) {
	rest, ok := strings.CutSuffix(hostname, domain)
	if !ok {
		return "", false
	}
	labels, ok := strings.CutSuffix(rest, ".")
	if !ok {
		return "", false
	}
	parts := strings.Split(labels, ".")
	if len(parts) == 0 || len(parts) > 2 {
		return "", false
	}
	id := parts[len(parts)-1]
	if id == "" {
		return "", false
	}
	return id, true
}

// RouteName extracts the route: `@` in `<id>.<domain>`, or the route
// in `<route>.<id>.<domain>` (upstream relay.rs route_name). Deeper
// hostnames and anything malformed are rejected.
func RouteName(hostname, id, domain string) (string, bool) {
	rest, ok := strings.CutSuffix(hostname, domain)
	if !ok {
		return "", false
	}
	labels, ok := strings.CutSuffix(rest, ".")
	if !ok {
		return "", false
	}
	if labels == id {
		return tunnel.RootRoute, true
	}
	trimmed, ok := strings.CutSuffix(labels, id)
	if !ok {
		return "", false
	}
	route, ok := strings.CutSuffix(trimmed, ".")
	if !ok || route == "" || strings.Contains(route, ".") {
		return "", false
	}
	return route, true
}

// Accepted is the start of a public connection, read before deciding
// where it goes.
type Accepted struct {
	// Conn is the visitor's TCP connection.
	Conn net.Conn
	// Peer is the TCP peer address (the PROXY protocol header of the
	// upstream server is not implemented here).
	Peer string
	// Initial is everything read, starting with the ClientHello.
	Initial []byte
	SNI     string
	ALPN    string
}

// Accept reads the ClientHello within the ClientHello timeout,
// incrementally, giving up past the inspection limit.
func Accept(conn net.Conn) (*Accepted, error) {
	_ = conn.SetReadDeadline(time.Now().Add(ClientHelloTimeout))
	defer conn.SetReadDeadline(time.Time{})
	var parser sni.HelloParser
	buffer := make([]byte, 0, 4096)
	chunk := make([]byte, 4096)
	for {
		hello := parser.Parse(buffer)
		switch hello.Kind {
		case sni.Complete:
			return &Accepted{
				Conn:    conn,
				Peer:    conn.RemoteAddr().String(),
				Initial: buffer,
				SNI:     hello.ServerName,
				ALPN:    hello.ALPN,
			}, nil
		case sni.Invalid:
			return nil, errors.New(hello.Reason)
		}
		if len(buffer) >= sni.ClientHelloLimit {
			return nil, errors.New("ClientHello exceeded inspection limit")
		}
		n, err := conn.Read(chunk)
		if n > 0 {
			buffer = append(buffer, chunk[:n]...)
		}
		if err != nil {
			if n > 0 {
				continue // parse what arrived before the error
			}
			return nil, err
		}
	}
}

// Server serves the public TLS port.
type Server struct {
	domain  string // lowercased
	bridges *bridge.Manager
	// tlsConfig terminates the API domain's TLS (its certificate
	// comes from GetCertificate; ALPN h2 and http/1.1).
	tlsConfig *tls.Config
	handler   http.Handler
	log       *slog.Logger

	// httpSrv serves the plaintext side of API-domain connections.
	// Its TLSConfig is set, so net/http wires up HTTP/2 for
	// *tls.Conn connections that negotiated h2 (Server.Serve's
	// setupHTTP2_Serve path).
	httpSrv      *http.Server
	apiConns     chan net.Conn
	httpListener *connListener

	mu      sync.Mutex
	closed  bool
	conns   map[*handleState]struct{}
	listens []net.Listener
	done    chan struct{}
}

// handleState tracks one live handled connection for shutdown.
type handleState struct {
	conn net.Conn
}

// NewServer creates the relay server: SNI == domain terminates TLS
// and serves handler; anything else routes over a tunnel bridge.
func NewServer(domain string, bridges *bridge.Manager, tlsConfig *tls.Config, handler http.Handler, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	s := &Server{
		domain:    strings.ToLower(domain),
		bridges:   bridges,
		tlsConfig: tlsConfig,
		handler:   handler,
		log:       log,
		conns:     make(map[*handleState]struct{}),
		done:      make(chan struct{}),
		apiConns:  make(chan net.Conn),
	}
	s.httpListener = &connListener{conns: s.apiConns, closed: make(chan struct{})}
	s.httpSrv = &http.Server{
		Handler:           handler,
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: 30 * time.Second,
	}
	return s
}

// connListener feeds handshaked TLS connections to http.Server.Serve.
type connListener struct {
	conns     chan net.Conn
	closed    chan struct{}
	closedOne sync.Once
}

func (l *connListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, errors.New("listener closed")
	}
}

func (l *connListener) close() {
	l.closedOne.Do(func() { close(l.closed) })
}

func (l *connListener) Close() error {
	l.close()
	return nil
}

func (l *connListener) Addr() net.Addr { return fakeAddr{} }

type fakeAddr struct{}

func (fakeAddr) Network() string { return "tcp" }
func (fakeAddr) String() string  { return "relay-api" }

// Serve accepts connections until Close. Each connection is handled
// on its own goroutine; the API domain's plaintext HTTP runs on the
// internal http.Server.
func (s *Server) Serve(l net.Listener) error {
	s.mu.Lock()
	s.listens = append(s.listens, l)
	s.mu.Unlock()

	httpDone := make(chan struct{})
	go func() {
		defer close(httpDone)
		_ = s.httpSrv.Serve(s.httpListener)
	}()
	defer func() {
		s.httpListener.close()
		<-httpDone
	}()

	for {
		conn, err := l.Accept()
		if err != nil {
			select {
			case <-s.done:
				return nil
			default:
			}
			return err
		}
		state := &handleState{conn: conn}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			conn.Close()
			return nil
		}
		s.conns[state] = struct{}{}
		s.mu.Unlock()
		go func() {
			defer func() {
				s.mu.Lock()
				delete(s.conns, state)
				s.mu.Unlock()
			}()
			s.handle(conn)
		}()
	}
}

// Close stops accepting, closes every live connection and shuts the
// internal HTTP server down.
func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.done)
	listens := s.listens
	s.listens = nil
	for state := range s.conns {
		state.conn.Close()
	}
	s.mu.Unlock()
	for _, l := range listens {
		l.Close()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.httpSrv.Shutdown(shutdownCtx)
}

// handle dispatches one accepted TCP connection by its SNI.
func (s *Server) handle(conn net.Conn) {
	// Keepalive and no Nagle on every public connection (upstream
	// net::tune on accept).
	if tcp, ok := conn.(*net.TCPConn); ok {
		netutil.Tune(tcp)
	}
	accepted, err := Accept(conn)
	if err != nil {
		s.log.Debug("public connection rejected", "err", err)
		conn.Close()
		return
	}
	if accepted.SNI == s.domain {
		s.serveAPI(accepted)
		return
	}
	s.routeVisitor(accepted)
}

// serveAPI replays the read bytes into tls.Server and hands the
// plaintext TLS connection to the internal HTTP server.
func (s *Server) serveAPI(accepted *Accepted) {
	replay := &prefixConn{Conn: accepted.Conn, prefix: accepted.Initial}
	tlsConn := tls.Server(replay, s.tlsConfig)
	// A slow or stuck handshake must not hold the socket forever.
	_ = tlsConn.SetDeadline(time.Now().Add(ClientHelloTimeout))
	if err := tlsConn.Handshake(); err != nil {
		s.log.Debug("TLS handshake failed", "err", err)
		tlsConn.Close()
		return
	}
	_ = tlsConn.SetDeadline(time.Time{})
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		tlsConn.Close()
		return
	}
	s.mu.Unlock()
	select {
	case s.apiConns <- tlsConn:
	case <-s.done:
		tlsConn.Close()
	}
}

// routeVisitor carries the raw stream to the tunnel's bridge: the
// ClientHello bytes go first, then everything both ways (upstream
// route_tunnel). Rejections close the socket without writing bytes.
func (s *Server) routeVisitor(accepted *Accepted) {
	conn := accepted.Conn
	id, ok := TunnelID(accepted.SNI, s.domain)
	if !ok {
		s.log.Debug("SNI is not an OpenTunnel hostname", "sni", accepted.SNI)
		conn.Close()
		return
	}
	route, ok := RouteName(accepted.SNI, id, s.domain)
	if !ok {
		s.log.Debug("SNI is not a tunnel route", "sni", accepted.SNI)
		conn.Close()
		return
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		netutil.LimitUnsent(tcp)
	}
	visitor := &prefixConn{Conn: conn, prefix: accepted.Initial}
	if _, err := s.bridges.RegisterVisitor(id, route, accepted.SNI, accepted.Peer, accepted.ALPN, visitor); err != nil {
		// Unknown tunnel, no bridge, too many connections: close
		// without answering (upstream Route::Rejected paths).
		s.log.Debug("visitor rejected", "tunnel", id, "route", route, "err", err)
		conn.Close()
	}
}
