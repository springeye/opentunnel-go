// Package bridge implements one bridge WebSocket session: attach,
// heartbeats, route claims and connection data, per
// crates/opentunnel-server/src/bridge.rs and the protocol's
// bridge schemas (packages/protocol/src/bridge-protocol.ts).
package bridge

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"time"
)

// The WebSocket subprotocol the server speaks. Upstream names it
// `opentunnel` (WEBSOCKET_SUBPROTOCOL); SubprotocolV2 is
// reserved for a future revision. The server picks the newest
// subprotocol it supports that the client offered
// (supportedSubprotocols is newest-first).
const (
	SubprotocolV1 = "opentunnel"
	SubprotocolV2 = "opentunnel=v2" // reserved, not spoken yet
)

// supportedSubprotocols is newest-first; the first entry the client
// offered wins.
var supportedSubprotocols = []string{SubprotocolV1}

// SelectSubprotocol picks the newest supported subprotocol the client
// offered, or "" when none matches (the caller answers 426).
func SelectSubprotocol(offered []string) string {
	for _, supported := range supportedSubprotocols {
		for _, offer := range offered {
			if offer == supported {
				return supported
			}
		}
	}
	return ""
}

// Timing and size constants, copied from the upstream protocol crate
// (crates/opentunnel/src/protocol/bridge.rs) and bridge.rs.
const (
	HeartbeatMS   uint64 = 15_000
	IdleTimeoutMS uint64 = 45_000

	// A bridge silent for longer than this is dead: upstream
	// service.rs STALE_BRIDGE_MS.
	StaleBridgeMS uint64 = IdleTimeoutMS + HeartbeatMS

	// The client must attach within this long after the upgrade
	// (bridge.rs ATTACH_TIMEOUT).
	AttachTimeout = 10 * time.Second

	// The largest message before attach: an attach with every route it
	// may claim fits many times over (bridge.rs MAX_MESSAGE).
	MaxMessage = 64 * 1024
	// The largest message once attached: a data frame with the
	// protocol's largest payload (bridge.rs MAX_FRAME).
	MaxPayloadSize = 32 * 1024
	ConnIDSize     = 4
	MaxFrame       = ConnIDSize + MaxPayloadSize

	// Routes one attach may claim (bridge.rs MAX_ROUTES).
	MaxRoutes = 128
	// Routes one tunnel's bridges may claim together
	// (service.rs MAX_TUNNEL_ROUTES).
	MaxTunnelRoutes = 256
	// The per-bridge connection cap is what the client declared at
	// attach, at most this (service.rs: the client may declare it).
	MaxBridgeConns = 256
	// Connections one tunnel may have across its bridges (service.rs
	// routing's tunnel cap).
	MaxTunnelConns = 1024

	// MaxPayloadSize-aligned defaults for the timeouts (upstream
	// net.rs Timeouts::default: 15 minutes idle, 60 s half-close).
	// BUFFERED_BYTES_LIMIT (bridge.rs uses it as the machine-wide
	// semaphore; config.rs clamps it to at least 1 MiB).
	DefaultIdleTimeout      = 15 * time.Minute
	DefaultHalfCloseTimeout = time.Minute
	BufferedBytesLimit      = 256 * 1024 * 1024

	// Messages queued for one bridge's socket (bridge.rs OUTBOUND_QUEUE).
	OutboundQueue = 256
	// A bridge whose socket accepts nothing for this long is closed
	// (bridge.rs WRITE_TIMEOUT).
	WriteTimeout = 30 * time.Second
	// After the server queues a close, the session ends once the
	// client never answers it in this long (bridge.rs close()).
	CloseGrace = 5 * time.Second

	// Bytes from the client one public connection may have waiting
	// for its visitor (bridge.rs CHANNEL_BUDGET). Over it the bridge
	// reader waits for visitors to take data.
	ChannelBudget = 512 * 1024
	// Bytes from the client all of one bridge's connections may have
	// waiting for their visitors (bridge.rs BRIDGE_BUDGET).
	BridgeBudget = 4 * 1024 * 1024
	// Bytes from visitors one bridge may have waiting for its socket;
	// visitor reads wait beyond it (bridge.rs OUTBOUND_BUDGET).
	OutboundBudget = 1024 * 1024
	// The longest the bridge reader waits for visitors to take data
	// before it resets those that took nothing (bridge.rs STALL).
	StallTimeout = 5 * time.Second
	// While the reader waits, how often it checks whether the client
	// heard from the server lately (bridge.rs KEEPALIVE_CHECK).
	KeepaliveCheck = time.Second
	// A visitor that acknowledged this many bytes since the last
	// check is reading, however slowly its writes complete
	// (bridge.rs PROGRESS; the chunks the write pump splits into).
	Progress = 64 * 1024
	// The per-connection visitor queues are byte-budgeted, so they
	// need no message bound; this many messages just avoids slice
	// growth (upstream uses an unbounded message channel bounded in
	// bytes by the held permits).
	ChannelQueue = 64
)

// Attach error codes, upstream bridge-protocol.ts BridgeErrorCode and
// service.rs attach(). The close reason accompanies the 1008 close.
const (
	CodeBadToken         = "bad_token"
	CodeCertNotReady     = "cert_not_ready"
	CodeInvalidRoute     = "invalid_route"
	CodeRouteConflict    = "route_conflict"
	CodeTooManyRoutes    = "too_many_routes"
	CodeTooManyConns     = "too_many_connections"
	CodeUnknownRoute     = "unknown_route"
	CodeClientIOError    = "client_io_error"
	reasonBadToken       = "bad token"
	reasonCertNotReady   = "certificate not ready"
	reasonInvalidRoute   = "invalid route"
	reasonTooManyRoutes  = "too many routes"
	reasonRouteConflict  = "route conflict"
	reasonAttachRequired = "attach required"
	reasonInvalidControl = "invalid control"
	reasonAttachTimeout  = "attach timeout"
	reasonMessageTooBig  = "message too big"
	reasonIdleTimeout    = "idle timeout"
	reasonDeleted        = "deleted"
)

// Control message JSON, field order matching the upstream serde
// structs in bridge.rs (type first, then the declared fields).

type attachedMessage struct {
	Type          string   `json:"type"`
	Session       string   `json:"session"`
	Routes        []string `json:"routes"`
	HeartbeatMS   uint64   `json:"heartbeat_ms"`
	IdleTimeoutMS uint64   `json:"idle_timeout_ms"`
}

func (m attachedMessage) json() []byte {
	b, _ := json.Marshal(m)
	return b
}

type attachErrorMessage struct {
	Type string `json:"type"`
	Code string `json:"code"`
}

func (m attachErrorMessage) json() []byte {
	b, _ := json.Marshal(m)
	return b
}

type openMessage struct {
	Type string `json:"type"`
	Conn uint32 `json:"conn"`
	Peer string `json:"peer"`
	SNI  string `json:"sni"`
	ALPN string `json:"alpn"`
}

func (m openMessage) json() []byte {
	b, _ := json.Marshal(m)
	return b
}

type pingMessage struct {
	Type     string `json:"type"`
	TimeSent uint64 `json:"time_sent"`
}

func (m pingMessage) json() []byte {
	b, _ := json.Marshal(m)
	return b
}

// pongMessage echoes the client's time_sent value verbatim, whatever
// JSON number it was (bridge.rs: serde_json Value passthrough).
type pongMessage struct {
	Type     string          `json:"type"`
	TimeSent json.RawMessage `json:"time_sent"`
}

func (m pongMessage) json() []byte {
	b, _ := json.Marshal(m)
	return b
}

type endMessage struct {
	Type string `json:"type"`
	Conn uint32 `json:"conn"`
}

func (m endMessage) json() []byte {
	b, _ := json.Marshal(m)
	return b
}

type resetMessage struct {
	Type string `json:"type"`
	Conn uint32 `json:"conn"`
	Code string `json:"code"`
}

func (m resetMessage) json() []byte {
	b, _ := json.Marshal(m)
	return b
}

type drainMessage struct {
	Type   string `json:"type"`
	Reason string `json:"reason"`
}

func (m drainMessage) json() []byte {
	b, _ := json.Marshal(m)
	return b
}

// BuildFrame is the WebSocket data frame for one connection: big-endian
// u32 conn ID, then the payload (bridge.rs data_frame).
func BuildFrame(conn uint32, payload []byte) []byte {
	frame := make([]byte, ConnIDSize+len(payload))
	binary.BigEndian.PutUint32(frame, conn)
	copy(frame[ConnIDSize:], payload)
	return frame
}

// ParseFrame splits a data frame into its conn ID and payload; ok is
// false when the frame carries no full conn ID (bridge.rs data()).
func ParseFrame(data []byte) (conn uint32, payload []byte, ok bool) {
	if len(data) < ConnIDSize {
		return 0, nil, false
	}
	return binary.BigEndian.Uint32(data[:ConnIDSize]), data[ConnIDSize:], true
}

// parseConnField reads a control message's `conn` field as a u32,
// rejecting negatives, fractions and out-of-range values (upstream
// control["conn"].as_u64().and_then(u32::try_from)).
func parseConnField(raw json.RawMessage) (uint32, bool) {
	var value float64
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, false
	}
	if value < 0 || value != float64(uint64(value)) || value > 4294967295 {
		return 0, false
	}
	return uint32(value), true
}

// newSessionID is `sess_` plus a random version 4 UUID, as upstream
// crypto::uuid.
func newSessionID() string {
	return "sess_" + uuid()
}

func uuid() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "00000000-0000-4000-8000-000000000000"
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	out := make([]byte, 0, 36)
	for i, v := range b {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out = append(out, '-')
		}
		out = append(out, hexDigits[v>>4], hexDigits[v&0x0f])
	}
	return string(out)
}

const hexDigits = "0123456789abcdef"

// decodeControl parses one text message as a control message: it must
// be a JSON object with a string `type` (bridge.rs read()). The
// message is returned as a raw map so handlers echo values verbatim.
func decodeControl(text []byte) (kind string, fields map[string]json.RawMessage, ok bool) {
	var value map[string]json.RawMessage
	if err := json.Unmarshal(text, &value); err != nil {
		return "", nil, false
	}
	raw, present := value["type"]
	if !present {
		return "", nil, false
	}
	if err := json.Unmarshal(raw, &kind); err != nil {
		return "", nil, false
	}
	return kind, value, true
}
