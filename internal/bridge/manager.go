// Route claims, per-tunnel bridge registry, visitor injection and the
// stale-bridge sweep, per crates/opentunnel-server/src/service.rs
// (attach, retire_stale, sweep, delete) and relay.rs (visitors).
package bridge

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/springeye/opentunnel-go/internal/metrics"
	"github.com/springeye/opentunnel-go/internal/store"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

// Visitor injection errors; M3's SNI relay closes the visitor when
// RegisterVisitor fails.
var (
	// ErrUnknownRoute: the route is not claimed by any attached bridge
	// of a live tunnel (upstream Route::Rejected unknown_route).
	ErrUnknownRoute = errors.New("unknown route")
	// ErrTunnelNotFound: the tunnel does not exist or is deleted.
	ErrTunnelNotFound = errors.New("tunnel not found")
	// ErrTooManyConnections: the tunnel or its bridge is full
	// (upstream Route::Rejected too_many_connections).
	ErrTooManyConnections = errors.New("too many connections")
)

// attachOutcome mirrors upstream Attach: an error carries the
// attach_error code and the 1008 close reason.
type attachOutcome struct {
	ok     bool
	code   string
	reason string
}

func errAttach(code, reason string) attachOutcome {
	return attachOutcome{code: code, reason: reason}
}

// tunnelState is one tunnel's live bridges and their route claims on
// this machine (upstream service.rs EntryState, single-machine version).
type tunnelState struct {
	sessions map[*session]struct{}
	claims   map[string]*session // route -> attached bridge holding it
}

// Manager owns every bridge session and route claim of this process.
type Manager struct {
	store *store.Store

	mu      sync.Mutex
	tunnels map[string]*tunnelState

	nextConn atomic.Uint32

	// OnAttached, when set, runs after a successful attach (the
	// service's attach renewal check). Called on its own goroutine;
	// failures never affect the attach.
	OnAttached func(ctx context.Context, tunnelID string)

	// Tunables, overridden by tests. Defaults mirror upstream.
	AttachTimeout time.Duration
	StaleAfter    time.Duration
	SweepInterval time.Duration
	// Stall is the longest the bridge reader waits for visitors to
	// take data before it resets those that took nothing (bridge.rs
	// STALL); KeepaliveCheck how often it tops the client up with a
	// ping while waiting.
	Stall          time.Duration
	KeepaliveCheck time.Duration
	// IdleTimeout / HalfCloseTimeout bound how long a carried
	// connection may go without traffic (net.rs Timeouts; config
	// CONNECTION_IDLE_TIMEOUT_MS / HALF_CLOSE_TIMEOUT_MS).
	IdleTimeout      time.Duration
	HalfCloseTimeout time.Duration
	// Buffered is the machine's budget of connection data held in
	// memory at once, both directions (BUFFERED_BYTES_LIMIT).
	Buffered *budget

	// lastConnectedInterval caps how often an attach writes
	// lastConnectedAt (upstream LAST_CONNECTED_INTERVAL_MS).
	lastConnectedInterval time.Duration
}

// NewManager creates the bridge manager over the tunnel store.
func NewManager(st *store.Store) *Manager {
	return &Manager{
		store:                 st,
		tunnels:               make(map[string]*tunnelState),
		AttachTimeout:         AttachTimeout,
		StaleAfter:            time.Duration(StaleBridgeMS) * time.Millisecond,
		SweepInterval:         time.Second,
		lastConnectedInterval: time.Hour,
		Stall:                 StallTimeout,
		KeepaliveCheck:        KeepaliveCheck,
		IdleTimeout:           DefaultIdleTimeout,
		HalfCloseTimeout:      DefaultHalfCloseTimeout,
		Buffered:              newBudget(BufferedBytesLimit),
	}
}

// SetBufferedLimit overrides the machine's buffered-bytes budget
// (from config BUFFERED_BYTES_LIMIT; 0 keeps the default).
func (m *Manager) SetBufferedLimit(n int) {
	if n > 0 {
		m.Buffered = newBudget(n)
	}
}

// HasAttached reports whether the tunnel has a live attached bridge
// (upstream EntryState::attached; the API's state comes from this).
func (m *Manager) HasAttached(tunnelID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := m.tunnels[tunnelID]
	if ts == nil {
		return false
	}
	for s := range ts.sessions {
		if s.isAttached() {
			return true
		}
	}
	return false
}

// Start runs the stale-bridge sweep in the background (upstream
// service.rs sweep, driven by the Durable Object alarm there).
func (m *Manager) Start() {
	go func() {
		ticker := time.NewTicker(m.SweepInterval)
		defer ticker.Stop()
		for range ticker.C {
			m.Sweep()
		}
	}()
}

// Serve runs a bridge session on an upgraded socket until it closes.
// The session registers itself first, so a client that never attaches
// still counts (and is swept) like upstream register_bridge.
func (m *Manager) Serve(tunnelID string, conn sessionConn) {
	s := newSession(m, tunnelID, conn)
	m.mu.Lock()
	ts := m.tunnels[tunnelID]
	if ts == nil {
		ts = &tunnelState{
			sessions: make(map[*session]struct{}),
			claims:   make(map[string]*session),
		}
		m.tunnels[tunnelID] = ts
	}
	ts.sessions[s] = struct{}{}
	m.mu.Unlock()

	s.run()
	m.detach(s)
}

// detach removes a session from the registry and gives its routes
// away (upstream bridge_closed: routes are released the moment the
// session ends, so a reconnecting client does not conflict with it).
func (m *Manager) detach(s *session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := m.tunnels[s.tunnelID]
	if ts == nil {
		return
	}
	if _, present := ts.sessions[s]; !present {
		return
	}
	s.mu.Lock()
	already := s.detached
	s.detached = true
	attached := s.attached
	s.mu.Unlock()
	if !already {
		if attached {
			s.finishChannels()
		}
		for route, holder := range ts.claims {
			if holder == s {
				delete(ts.claims, route)
			}
		}
	}
	delete(ts.sessions, s)
	if len(ts.sessions) == 0 && len(ts.claims) == 0 {
		delete(m.tunnels, s.tunnelID)
	}
}

// retireLocked closes one session, releasing its routes and resetting
// its connections (upstream retire_stale / delete's finish_channels).
// Caller holds m.mu.
func (m *Manager) retireLocked(s *session, code int, reason string) {
	s.mu.Lock()
	if s.detached {
		s.mu.Unlock()
		return
	}
	s.detached = true
	s.mu.Unlock()
	s.finishChannels()
	s.close(code, reason)

	ts := m.tunnels[s.tunnelID]
	if ts == nil {
		return
	}
	for route, holder := range ts.claims {
		if holder == s {
			delete(ts.claims, route)
		}
	}
	delete(ts.sessions, s)
	if len(ts.sessions) == 0 && len(ts.claims) == 0 {
		delete(m.tunnels, s.tunnelID)
	}
}

// Sweep retires silent bridges across all tunnels (upstream sweep).
func (m *Manager) Sweep() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for _, ts := range m.tunnels {
		for s := range ts.sessions {
			if !s.isAttached() {
				continue
			}
			seen := time.UnixMilli(s.seenAt.Load())
			if now.Sub(seen) <= m.StaleAfter {
				continue
			}
			m.retireLocked(s, 1001, reasonIdleTimeout)
		}
	}
}

// CloseTunnel closes every bridge of the tunnel: DELETE closes its
// bridges with 1000 "deleted" and releases their routes (upstream
// service.rs delete: finish_channels(Outcome::Deleted); close(1000,
// "deleted")). Call after the record is marked deleted.
func (m *Manager) CloseTunnel(tunnelID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := m.tunnels[tunnelID]
	if ts == nil {
		return
	}
	for s := range ts.sessions {
		m.retireLocked(s, 1000, reasonDeleted)
	}
}

// attach validates and commits the attach of session s (upstream
// service.rs attach). Order matches upstream exactly: token first,
// then the certificate, then routes, then the claim limits.
func (m *Manager) attach(s *session, token string, routes []string, maxConns uint64) attachOutcome {
	loaded, found, err := m.store.LoadTunnel(context.Background(), s.tunnelID)
	if err != nil {
		return attachOutcome{reason: "internal error"}
	}
	rec := loaded.Record
	// Upstream reads the record and checks the token before anything
	// else; a missing or deleted tunnel answers bad_token.
	if !found || rec.IsDeleted() {
		return errAttach(CodeBadToken, reasonBadToken)
	}
	if !tunnel.TokenMatches(token, rec.TokenHash) {
		return errAttach(CodeBadToken, reasonBadToken)
	}
	if rec.Certificate == nil || rec.Certificate.State.Type != tunnel.CertStateReady {
		return errAttach(CodeCertNotReady, reasonCertNotReady)
	}
	if len(routes) == 0 {
		return errAttach(CodeInvalidRoute, reasonInvalidRoute)
	}
	for _, route := range routes {
		if !tunnel.IsValidRoute(route) {
			return errAttach(CodeInvalidRoute, reasonInvalidRoute)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.retireStaleLocked(s.tunnelID)
	ts := m.tunnels[s.tunnelID]
	if ts == nil {
		return attachOutcome{reason: "internal error"}
	}
	// Upstream sums the routes of the tunnel's other attached bridges.
	if len(ts.claims)+len(routes) > MaxTunnelRoutes {
		return errAttach(CodeTooManyRoutes, reasonTooManyRoutes)
	}
	for _, route := range routes {
		if holder := ts.claims[route]; holder != nil && holder != s {
			return errAttach(CodeRouteConflict, reasonRouteConflict)
		}
	}

	sessionID := newSessionID()
	for _, route := range routes {
		ts.claims[route] = s
	}
	s.mu.Lock()
	s.attached = true
	s.sessionID = sessionID
	s.routes = routes
	if maxConns > 0 && maxConns < MaxBridgeConns {
		s.maxConns = int(maxConns)
	} else if maxConns >= MaxBridgeConns {
		s.maxConns = MaxBridgeConns
	}
	s.mu.Unlock()
	s.touch()
	slog.Info("bridge attached", "tunnel", s.tunnelID, "session", sessionID,
		"routes", routes, "transport", "ws")
	// Post-attach bookkeeping (upstream after_attach, which "None of
	// it delays or fails the attach"): record online + lastConnectedAt
	// (at most hourly), then the renewal check.
	go m.recordConnected(s.tunnelID)
	if m.OnAttached != nil {
		go m.OnAttached(context.Background(), s.tunnelID)
	}
	return attachOutcome{ok: true}
}

// recordConnected marks the record online with lastConnectedAt, at
// most once per lastConnectedInterval (upstream after_attach's
// bookkeeping: written only when the state is not already freshly
// online). A failed write happens again on the next attach.
func (m *Manager) recordConnected(id string) {
	ctx := context.Background()
	for attempt := 0; attempt < 5; attempt++ {
		loaded, found, err := m.store.LoadTunnel(ctx, id)
		if err != nil || !found || loaded.Record.IsDeleted() {
			return
		}
		rec := loaded.Record
		now := time.Now()
		if rec.State == tunnel.StateOnline && rec.LastConnectedAt != "" {
			if at, err := time.Parse("2006-01-02T15:04:05.000Z", rec.LastConnectedAt); err == nil &&
				now.Sub(at) < m.lastConnectedInterval {
				return
			}
		}
		rec.State = tunnel.StateOnline
		rec.LastConnectedAt = now.UTC().Format("2006-01-02T15:04:05.000Z")
		if _, err := m.store.SaveTunnel(ctx, rec, loaded.Revision); err == nil {
			return
		}
		// Lost the race: re-read and retry.
	}
}

// retireStaleLocked retires attached bridges whose client is gone
// (upstream retire_stale): without this a vanished client would keep
// its routes, so reconnects get route_conflict. Caller holds m.mu.
func (m *Manager) retireStaleLocked(tunnelID string) {
	ts := m.tunnels[tunnelID]
	if ts == nil {
		return
	}
	now := time.Now()
	for s := range ts.sessions {
		if !s.isAttached() {
			continue
		}
		seen := time.UnixMilli(s.seenAt.Load())
		if now.Sub(seen) <= m.StaleAfter {
			continue
		}
		m.retireLocked(s, 1001, reasonIdleTimeout)
	}
}

// RegisterVisitor injects one public connection into the tunnel: it
// allocates a conn ID, tells the bridge `open` and carries bytes both
// ways. M3's SNI relay calls this; M2 tests inject mock visitors.
// Unknown route or no bridge yields ErrUnknownRoute, so the caller can
// close the visitor.
func (m *Manager) RegisterVisitor(tunnelID, route, sni, peer, alpn string, visitor io.ReadWriteCloser) (uint32, error) {
	m.mu.Lock()
	ts := m.tunnels[tunnelID]
	var holder *session
	if ts != nil {
		holder = ts.claims[route]
	}
	if holder == nil {
		m.mu.Unlock()
		return 0, ErrUnknownRoute
	}
	holder.mu.Lock()
	if holder.detached || !holder.attached {
		holder.mu.Unlock()
		m.mu.Unlock()
		return 0, ErrUnknownRoute
	}
	// Held under holder.mu: this tunnel's sessions and this bridge's
	// open channels.
	total := 0
	for s2 := range ts.sessions {
		total += s2.channelCount()
	}
	if total >= MaxTunnelConns {
		holder.mu.Unlock()
		m.mu.Unlock()
		metrics.ResetsBacklog.Add(1)
		return 0, ErrTooManyConnections
	}
	if holder.maxConns > 0 && len(holder.channels) >= holder.maxConns {
		holder.mu.Unlock()
		m.mu.Unlock()
		metrics.ResetsBacklog.Add(1)
		return 0, ErrTooManyConnections
	}
	connID := m.nextConn.Add(1)
	ch := newChannel(holder, connID, visitor, peer)
	holder.channels[connID] = ch
	holder.mu.Unlock()
	m.mu.Unlock()

	metrics.ConnsOpened.Add(1)

	// The open may wait behind queued data; if the bridge cannot take
	// it, the channel dies with the session.
	if !holder.enqueueMessage(openMessage{Type: "open", Conn: connID, Peer: peer, SNI: sni, ALPN: alpn}.json()) {
		ch.abort()
		return 0, ErrUnknownRoute
	}
	go ch.readPump()
	go ch.writePump()
	go ch.watchTimeouts()
	return connID, nil
}

// SessionView is one bridge session for the admin console's tunnel
// detail page (M7): the attached session's ID, its claimed routes,
// its open connection count and when the client was last heard from.
type SessionView struct {
	ID         string
	Routes     []string
	Conns      int
	LastSeenMS int64
	Attached   bool
}

// ConnView is one carried public connection for the admin console:
// its ID, the visitor's address and the bytes carried each way.
type ConnView struct {
	Conn uint32
	Peer string
	In   int64
	Out  int64
}

// Inspect reads the tunnel's live sessions and connections (the
// admin console's detail page). A tunnel with no live bridges yields
// empty views.
func (m *Manager) Inspect(tunnelID string) (sessions []SessionView, conns []ConnView, claims int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := m.tunnels[tunnelID]
	if ts == nil {
		return nil, nil, 0
	}
	claims = len(ts.claims)
	for s := range ts.sessions {
		s.mu.Lock()
		view := SessionView{
			ID:         s.sessionID,
			Routes:     append([]string(nil), s.routes...),
			Conns:      len(s.channels),
			LastSeenMS: s.seenAt.Load(),
			Attached:   s.attached,
		}
		for connID, ch := range s.channels {
			_ = connID
			conns = append(conns, ConnView{
				Conn: ch.conn,
				Peer: ch.peer,
				In:   ch.in.Load(),
				Out:  ch.out.Load(),
			})
		}
		s.mu.Unlock()
		sessions = append(sessions, view)
	}
	return sessions, conns, claims
}

// AttachedSessions counts every attached bridge session of this
// process (the admin console's live "bridges" figure).
func (m *Manager) AttachedSessions() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, ts := range m.tunnels {
		for s := range ts.sessions {
			if s.isAttached() {
				n++
			}
		}
	}
	return n
}
