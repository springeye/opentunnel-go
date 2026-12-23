// One bridge WebSocket session: attach, heartbeats and control
// messages, per crates/opentunnel-server/src/bridge.rs.
package bridge

import (
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/springeye/opentunnel-go/internal/metrics"
)

// sessionConn is the upgraded socket, kept as an interface so tests
// can drive a session without a real network.
type sessionConn interface {
	SetReadLimit(int64)
	ReadMessage() (int, []byte, error)
	WriteMessage(int, []byte) error
	WriteControl(int, []byte, time.Time) error
	Close() error
}

type outKind int

const (
	outText   outKind = iota // JSON control message
	outBinary                // data frame
	outClose
)

type outMessage struct {
	kind   outKind
	data   []byte
	code   int
	reason string
	// held is the visitor→bridge byte share the writer releases once
	// the message hit the socket (see channel.sendFrames).
	held int
}

// session is one bridge connection, from the upgrade to the close.
type session struct {
	m        *Manager
	tunnelID string
	conn     sessionConn

	send chan outMessage
	// quit ends the writer; send is never closed, so concurrent
	// senders never panic (they lose their message instead).
	quit     chan struct{}
	quitOnce sync.Once
	closed   atomic.Bool

	// seenAt is the last time the client said anything (upstream
	// bridge.seen_at, touched on text and binary messages).
	seenAt atomic.Int64
	// sentAt is the last time the server wrote anything (upstream
	// bridge.sent_at): the reader's stall wait tops the client up
	// with a ping when it heard nothing for a heartbeat.
	sentAt atomic.Int64

	// inboundBudget is the bridge's share of client data waiting for
	// its visitors (bridge.rs BRIDGE_BUDGET, 4 MiB); outboundBudget
	// the share of visitor data waiting for this bridge's socket
	// (OUTBOUND_BUDGET, 1 MiB). The machine's total is the manager's
	// Buffered budget (BUFFERED_BYTES_LIMIT, 256 MiB).
	inboundBudget  *budget
	outboundBudget *budget

	mu        sync.Mutex
	attached  bool
	detached  bool
	sessionID string
	routes    []string
	maxConns  int
	channels  map[uint32]*channel
	// serverClose/reason record the close the server queued, so the
	// writer can repeat it once the queue drains.
	serverClose  int
	serverReason string
}

func newSession(m *Manager, tunnelID string, conn sessionConn) *session {
	return &session{
		m:              m,
		tunnelID:       tunnelID,
		conn:           conn,
		send:           make(chan outMessage, OutboundQueue),
		quit:           make(chan struct{}),
		inboundBudget:  newBudget(BridgeBudget),
		outboundBudget: newBudget(OutboundBudget),
		channels:       make(map[uint32]*channel),
	}
}

func (s *session) endQueue() {
	s.quitOnce.Do(func() { close(s.quit) })
}

func (s *session) isAttached() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attached
}

func (s *session) openChannels() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.channels)
}

// channelCount is len(channels) with s.mu already held.
func (s *session) channelCount() int {
	return len(s.channels)
}

// touch marks the client as heard from (upstream bridge.touch).
func (s *session) touch() {
	s.seenAt.Store(time.Now().UnixMilli())
}

// enqueueMessage queues one JSON control message; false when the
// session is over or its queue is full (upstream try_send drops).
func (s *session) enqueueMessage(data []byte) bool {
	return s.enqueue(outMessage{kind: outText, data: data})
}

func (s *session) enqueue(msg outMessage) bool {
	select {
	case s.send <- msg:
		return true
	case <-s.quit:
		return false
	default:
		return false
	}
}

// enqueueHeld queues a message carrying a budget share; false when
// the session is over and the queue will never take it. Control
// messages go through enqueue (dropped when the queue is full, as
// upstream try_send does).
func (s *session) enqueueHeld(msg outMessage) bool {
	select {
	case s.send <- msg:
		return true
	case <-s.quit:
		return false
	}
}

// close queues a close frame and closes the outbound queue: the
// writer flushes everything queued, sends the close and drops the
// socket (upstream bridge.close queues a close and cancels after a
// grace period).
func (s *session) close(code int, reason string) {
	s.mu.Lock()
	s.serverClose = code
	s.serverReason = reason
	closing := s.closed.Swap(true)
	if !closing {
		// Every queued message goes out before the close frame.
		select {
		case s.send <- outMessage{kind: outClose, code: code, reason: reason}:
		default:
		}
	}
	s.mu.Unlock()
	s.endQueue()
}

// writeLoop sends queued messages; once quit is closed it flushes
// what is queued, sends the close frame (if any) and drops the socket.
func (s *session) writeLoop() {
	for {
		var msg outMessage
		select {
		case msg = <-s.send:
		case <-s.quit:
			// Flush whatever is still queued; the close message the
			// server queued goes out last.
			drained := false
			for !drained {
				select {
				case msg = <-s.send:
					if !s.write(msg) {
						return
					}
				default:
					drained = true
				}
			}
			code, reason := s.closeFields()
			if code != 0 {
				s.conn.WriteControl(8, // websocket.CloseMessage
					websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
			}
			s.conn.Close()
			return
		}
		if !s.write(msg) {
			return
		}
	}
}

func (s *session) write(msg outMessage) bool {
	var err error
	switch msg.kind {
	case outText:
		err = s.conn.WriteMessage(1, msg.data) // websocket.TextMessage
	case outBinary:
		err = s.conn.WriteMessage(2, msg.data) // websocket.BinaryMessage
	case outClose:
		err = s.conn.WriteMessage(8, // websocket.CloseMessage
			websocket.FormatCloseMessage(msg.code, msg.reason))
	}
	if msg.held > 0 {
		// The bridge socket took the bytes (or never will): either
		// way the budget share is spent here.
		s.outboundBudget.release(msg.held)
		s.m.Buffered.release(msg.held)
	}
	if err == nil {
		s.sentAt.Store(time.Now().UnixMilli())
		return true
	}
	// Unblock the reader so the session ends.
	s.conn.Close()
	return false
}

func (s *session) closeFields() (int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.serverClose, s.serverReason
}

// run reads until the session ends, handling attach, control messages
// and data frames (upstream bridge.rs read()).
func (s *session) run() {
	go s.writeLoop()
	s.conn.SetReadLimit(MaxMessage)
	s.touch()
	s.sentAt.Store(time.Now().UnixMilli())

	// The attach deadline fires independently of reads: a client that
	// sends nothing must still be closed (bridge.rs pins the deadline
	// into its select loop; here AfterFunc does the same).
	attachDeadline := time.AfterFunc(s.m.AttachTimeout, func() {
		if !s.isAttached() {
			s.close(1008, reasonAttachTimeout)
		}
	})
	defer attachDeadline.Stop()
	attached := false

	for {
		typ, data, err := s.conn.ReadMessage()
		if err != nil {
			// The client's own close, a size violation (gorilla has
			// already sent close 1009), or a broken socket. Cleanup
			// happens in the caller's detach.
			return
		}
		if s.closed.Load() {
			// Once the server has closed the session, only the
			// client's close matters.
			continue
		}

		switch typ {
		case 2: // websocket.BinaryMessage
			if !attached {
				s.close(1008, reasonAttachRequired)
				continue
			}
			s.touch()
			s.data(data)
		case 1: // websocket.TextMessage
			s.handleText(data, &attached)
		}
	}
}

// handleText handles one control message (upstream attach() and
// handle_control()).
func (s *session) handleText(text []byte, attached *bool) {
	kind, fields, ok := decodeControl(text)
	if !ok {
		s.close(1008, reasonInvalidControl)
		return
	}
	if !*attached {
		s.handleAttach(kind, fields, attached)
		return
	}
	s.touch()
	switch kind {
	case "ping":
		raw, present := fields["time_sent"]
		if !present {
			return
		}
		var value float64
		if err := json.Unmarshal(raw, &value); err != nil {
			return
		}
		s.enqueueMessage(pongMessage{Type: "pong", TimeSent: json.RawMessage(raw)}.json())
	case "end":
		conn, ok := parseConnField(fields["conn"])
		if !ok {
			return
		}
		s.clientEnd(conn)
	case "reset":
		conn, ok := parseConnField(fields["conn"])
		if !ok {
			return
		}
		s.clientReset(conn)
	}
}

// handleAttach handles the first control message (upstream attach()).
// A >MaxRoutes routes list is refused before anything else, the token
// included; missing routes mean the legacy `@` attach.
func (s *session) handleAttach(kind string, fields map[string]json.RawMessage, attached *bool) {
	if kind != "attach" {
		s.close(1008, reasonAttachRequired)
		return
	}
	var token string
	if raw, present := fields["token"]; present {
		json.Unmarshal(raw, &token)
	}
	if token == "" {
		s.close(1008, reasonAttachRequired)
		return
	}
	var routes []string
	if raw, present := fields["routes"]; present {
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err == nil {
			if len(list) > MaxRoutes {
				s.enqueueMessage(attachErrorMessage{Type: "attach_error", Code: CodeTooManyRoutes}.json())
				s.close(1008, reasonTooManyRoutes)
				return
			}
			// Non-string entries are ignored; duplicates collapse in
			// order, in linear time (bridge.rs attach()).
			seen := make(map[string]struct{}, len(list))
			for _, entry := range list {
				var route string
				if err := json.Unmarshal(entry, &route); err != nil {
					continue
				}
				if _, dup := seen[route]; dup {
					continue
				}
				seen[route] = struct{}{}
				routes = append(routes, route)
			}
		} else {
			// Legacy clients attach the base hostname.
			routes = []string{"@"}
		}
	} else {
		routes = []string{"@"}
	}

	var maxConns uint64
	if raw, present := fields["client"]; present {
		var client struct {
			MaxConns uint64 `json:"max_conns"`
		}
		if err := json.Unmarshal(raw, &client); err == nil {
			maxConns = client.MaxConns
		}
	}

	out := s.m.attach(s, token, routes, maxConns)
	if !out.ok {
		if out.code != "" {
			s.enqueueMessage(attachErrorMessage{Type: "attach_error", Code: out.code}.json())
		}
		s.close(1008, out.reason)
		return
	}
	// Attached: data frames may be full-sized now.
	s.conn.SetReadLimit(MaxFrame)
	s.mu.Lock()
	sessionID := s.sessionID
	routes = s.routes
	s.mu.Unlock()
	s.enqueueMessage(attachedMessage{
		Type:          "attached",
		Session:       sessionID,
		Routes:        routes,
		HeartbeatMS:   HeartbeatMS,
		IdleTimeoutMS: IdleTimeoutMS,
	}.json())
	*attached = true
}

// data routes one binary frame to its channel (upstream data() +
// hold_inbound): the payload's bytes take a share of the connection's
// (512 KiB), the bridge's (4 MiB) and the machine's (256 MiB) budget
// before they are queued for the visitor. Over budget the bridge
// reader waits — the client's socket backs up — but never longer than
// one stall: then it resets every connection of the bridge whose
// visitor took nothing in that time, and this one if its data still
// does not fit.
func (s *session) data(frame []byte) {
	conn, payload, ok := ParseFrame(frame)
	if !ok {
		return
	}
	s.mu.Lock()
	ch := s.channels[conn]
	s.mu.Unlock()
	if ch == nil || ch.isDone() {
		return
	}
	held := &heldBytes{ch: ch, sess: s}
	if s.holdInbound(ch, len(payload), held) {
		if !ch.push(payload) {
			// The channel ended while we held: nothing will take the
			// bytes; give the budgets back.
			held.giveAll()
		}
	}
}

// holdInbound takes the budget share for len bytes of client data.
// While waiting it pings the client when it has heard nothing from
// the server for a heartbeat (upstream keep_alive: the client's pongs
// wait behind its data, so only the server can keep it alive).
func (s *session) holdInbound(ch *channel, n int, held *heldBytes) bool {
	if ch.visitorWaiting() {
		// Data is already waiting for this visitor: the wait started
		// then (upstream sets drained_at when the budget first
		// empties, not per frame).
	} else {
		ch.drainedAt.Store(time.Now().UnixMilli())
	}
	if s.tryHoldInbound(ch, n, held) {
		return true
	}
	stall := s.m.Stall
	deadline := time.After(stall)
	keepalive := time.NewTicker(s.m.KeepaliveCheck)
	defer keepalive.Stop()
	for {
		select {
		case <-deadline:
			// Upstream metrics bridge_backpressure_total{stall}; the
			// log stands in for it here (prometheus can come with v2).
			slog.Info("bridge reader stalled on a slow visitor",
				"tunnel", s.tunnelID, "conn", ch.conn)
			s.resetStalled()
			s.mu.Lock()
			gone := s.channels[ch.conn] != ch
			s.mu.Unlock()
			if gone {
				return false
			}
			if s.tryHoldInbound(ch, n, held) {
				return true
			}
			// This visitor is too slow to wait for (upstream reset).
			slog.Info("visitor reset for backpressure",
				"tunnel", s.tunnelID, "conn", ch.conn)
			s.resetChannel(ch)
			return false
		case <-keepalive.C:
			s.keepAlive()
		case <-s.quit:
			held.giveAll()
			return false
		}
	}
}

// tryHoldInbound takes the connection, bridge and machine shares at
// once, or nothing (upstream hold_inbound's try_hold).
func (s *session) tryHoldInbound(ch *channel, n int, held *heldBytes) bool {
	if !ch.takeLocal(n) {
		return false
	}
	if !s.inboundBudget.tryAcquire(n) {
		ch.giveLocal(n)
		return false
	}
	if !s.m.Buffered.tryAcquire(n) {
		s.inboundBudget.release(n)
		ch.giveLocal(n)
		return false
	}
	held.local = n
	held.shared = n
	return true
}

// keepAlive sends the client a ping when it has heard nothing from
// the server for a heartbeat (upstream keep_alive).
func (s *session) keepAlive() {
	now := time.Now().UnixMilli()
	if now-s.sentAt.Load() < int64(HeartbeatMS) {
		return
	}
	s.sentAt.Store(now)
	s.enqueueMessage(pingMessage{Type: "ping", TimeSent: uint64(now)}.json())
}

// resetStalled resets every connection whose visitor has data waiting
// and took none for the stall (upstream reset_stalled): stalled
// visitors go together after one wait, whatever their number.
func (s *session) resetStalled() {
	stallMS := s.m.Stall.Milliseconds()
	var stalled []*channel
	s.mu.Lock()
	for _, ch := range s.channels {
		if ch.waiting(stallMS) {
			stalled = append(stalled, ch)
		}
	}
	s.mu.Unlock()
	for _, ch := range stalled {
		slog.Info("visitor reset for stalling", "tunnel", s.tunnelID, "conn", ch.conn)
		s.resetChannel(ch)
	}
}

// resetChannel resets one connection whose visitor does not keep up
// (upstream bridge.rs reset).
func (s *session) resetChannel(ch *channel) {
	metrics.ResetsVisitorStall.Add(1)
	ch.abort()
	s.removeChannel(ch.conn, ch)
	s.enqueueMessage(resetMessage{Type: "reset", Conn: ch.conn, Code: CodeClientIOError}.json())
}

// clientEnd half-closes the connection's visitor side after its
// queued data (upstream handle_control "end": the end is queued after
// the data). The channel stays registered until its pumps finish, as
// upstream route_tunnel keeps it until the whole route ends.
func (s *session) clientEnd(conn uint32) {
	s.mu.Lock()
	ch := s.channels[conn]
	s.mu.Unlock()
	if ch != nil {
		ch.end()
	}
}

// clientReset aborts the connection's visitor (upstream
// handle_control "reset" + route_tunnel's abort path: both sockets
// drop, no reset goes back to the client that asked for it).
func (s *session) clientReset(conn uint32) {
	s.mu.Lock()
	ch := s.channels[conn]
	s.mu.Unlock()
	if ch != nil {
		ch.abort()
		s.removeChannel(conn, ch)
	}
}

// removeChannel forgets a channel; the first caller wins.
func (s *session) removeChannel(conn uint32, ch *channel) {
	s.mu.Lock()
	if s.channels[conn] == ch {
		delete(s.channels, conn)
		s.mu.Unlock()
		metrics.ConnsClosed.Add(1)
		return
	}
	s.mu.Unlock()
}

// finishChannels ends every public connection on this bridge (upstream
// finish_channels, Outcome::BridgeDisconnected or ::Deleted).
func (s *session) finishChannels() {
	s.mu.Lock()
	channels := make([]*channel, 0, len(s.channels))
	for _, ch := range s.channels {
		channels = append(channels, ch)
	}
	s.channels = make(map[uint32]*channel)
	s.mu.Unlock()
	if len(channels) > 0 {
		metrics.ConnsClosed.Add(int64(len(channels)))
	}
	for _, ch := range channels {
		ch.abort()
	}
}

// readError maps a reader error to its close code; unused for now but
// kept for the M3 relay's logging.
func readError(err error) (int, bool) {
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		return closeErr.Code, true
	}
	if errors.Is(err, websocket.ErrReadLimit) {
		// gorilla already sent close 1009.
		return 1009, false
	}
	return 1006, false
}
