// One bridge WebSocket session: attach, heartbeats and control
// messages, per crates/opentunnel-server/src/bridge.rs.
package bridge

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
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
}

// session is one bridge connection, from the upgrade to the close.
type session struct {
	m        *Manager
	tunnelID string
	conn     sessionConn

	send chan outMessage
	// quit ends the writer; send is never closed, so concurrent
	// senders never panic (they lose their message instead).
	quit   chan struct{}
	quitOnce sync.Once
	closed atomic.Bool

	// seenAt is the last time the client said anything (upstream
	// bridge.seen_at, touched on text and binary messages).
	seenAt atomic.Int64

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
		m:        m,
		tunnelID: tunnelID,
		conn:     conn,
		send:     make(chan outMessage, OutboundQueue),
		quit:     make(chan struct{}),
		channels: make(map[uint32]*channel),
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

// enqueueStall blocks until the queue takes the message, the client
// answers within WriteTimeout, or the session ends.
func (s *session) enqueueStall(msg outMessage) bool {
	timer := time.NewTimer(WriteTimeout)
	defer timer.Stop()
	select {
	case s.send <- msg:
		return true
	case <-timer.C:
		s.close(1011, "write timeout")
		return false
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
	if err != nil {
		// Unblock the reader so the session ends.
		s.conn.Close()
		return false
	}
	return true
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

// data routes one binary frame to its channel (upstream data()).
func (s *session) data(frame []byte) {
	conn, payload, ok := ParseFrame(frame)
	if !ok {
		return
	}
	s.mu.Lock()
	ch := s.channels[conn]
	s.mu.Unlock()
	if ch != nil {
		ch.deliver(payload)
	}
}

// clientEnd half-closes the connection's visitor side after its
// queued data (upstream handle_control "end": the end is queued after
// the data, so the visitor gets everything before the half-close).
func (s *session) clientEnd(conn uint32) {
	s.mu.Lock()
	ch := s.channels[conn]
	delete(s.channels, conn)
	s.mu.Unlock()
	if ch != nil {
		ch.end()
	}
}

// clientReset aborts the connection's visitor (upstream
// handle_control "reset").
func (s *session) clientReset(conn uint32) {
	s.mu.Lock()
	ch := s.channels[conn]
	delete(s.channels, conn)
	s.mu.Unlock()
	if ch != nil {
		ch.abort()
	}
}

// removeChannel forgets a channel; the first caller wins.
func (s *session) removeChannel(conn uint32, ch *channel) {
	s.mu.Lock()
	if s.channels[conn] == ch {
		delete(s.channels, conn)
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
