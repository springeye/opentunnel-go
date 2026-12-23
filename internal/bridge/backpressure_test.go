// Backpressure budget tests: stalled visitors hold bounded memory and
// are reset together after one stall wait, pings are answered the
// whole time, a slow-but-reading visitor gets the whole download, and
// idle/half-close timeouts reset quiet connections — the scenarios of
// the upstream tests/bridge_limits.rs.
package bridge

import (
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func newBudgetHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, time.Minute, 5*time.Second)
	h.m.Stall = 400 * time.Millisecond
	h.m.KeepaliveCheck = 50 * time.Millisecond
	h.m.IdleTimeout = time.Minute
	h.m.HalfCloseTimeout = time.Minute
	return h
}

// attachReady attaches one bridge for the seeded tunnel.
func attachReady(t *testing.T, h *harness) (*wsClient, string) {
	t.Helper()
	token := h.seedTunnel("readytunnel", true)
	conn := h.dial("readytunnel", SubprotocolV1)
	sendJSON(t, conn, attachWithMaxConns(token, []string{"@"}, 256))
	if attached := readControl(t, conn); attached["type"] != "attached" {
		t.Fatalf("attach = %v", attached)
	}
	return conn, token
}

// flood sends total bytes to conn in max-size frames from a task, as
// the server may stop reading for a while.
func flood(t *testing.T, conn *wsClient, connID uint32, total int) {
	t.Helper()
	chunk := make([]byte, MaxPayloadSize)
	go func() {
		for sent := 0; sent < total; sent += MaxPayloadSize {
			if conn.write(websocket.BinaryMessage, BuildFrame(connID, chunk)) != nil {
				return
			}
		}
	}()
}

// nextReset reads control messages until a reset for connID arrives;
// fails once the bridge closes or the deadline passes.
func nextReset(t *testing.T, conn *wsClient, connID uint32) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	conn.conn.SetReadDeadline(deadline)
	for {
		row := readControl(t, conn)
		if row["type"] == "reset" && uint32(row["conn"].(float64)) == connID {
			if row["code"] != CodeClientIOError {
				t.Fatalf("reset code = %v, want %s", row["code"], CodeClientIOError)
			}
			conn.conn.SetReadDeadline(time.Time{})
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no reset arrived")
		}
	}
}

// pingEcho sends a ping and waits for its pong.
func pingEcho(t *testing.T, conn *wsClient) {
	t.Helper()
	sendJSON(t, conn, map[string]any{"type": "ping", "time_sent": 4242})
	deadline := time.Now().Add(10 * time.Second)
	conn.conn.SetReadDeadline(deadline)
	for {
		row := readControl(t, conn)
		if row["type"] == "pong" && row["time_sent"] == float64(4242) {
			conn.conn.SetReadDeadline(time.Time{})
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("ping not answered")
		}
	}
}

// Stalled visitors hold bounded memory and are reset on their own,
// while the bridge keeps answering pings (upstream
// stalled_visitors_cannot_take_the_bridge_down).
func TestStalledVisitorResetAndBridgeAlive(t *testing.T) {
	h := newBudgetHarness(t)
	conn, _ := attachReady(t, h)

	bridgeSide, _ := net.Pipe() // never read: the visitor is stalled
	connID, err := h.m.RegisterVisitor("readytunnel", "@", "sni", "peer", "alpn", bridgeSide)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if open := readControl(t, conn); open["type"] != "open" {
		t.Fatalf("open = %v", open)
	}

	// Far more than the connection's 512 KiB budget.
	flood(t, conn, connID, 24*MaxPayloadSize)

	// At most one stall wait before the stalled visitor is reset.
	nextReset(t, conn, connID)
	// The bridge survived and answers pings.
	pingEcho(t, conn)
	// The budgets came back: the machine-wide share is free again.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if h.m.Buffered.available() == BufferedBytesLimit {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if h.m.Buffered.available() != BufferedBytesLimit {
		t.Fatalf("machine budget leaked %d bytes", BufferedBytesLimit-h.m.Buffered.available())
	}
}

// A visitor slower than the client but reading gets the whole
// download: the bridge waits for it instead of resetting it (upstream
// slow_visitors_get_everything).
func TestSlowVisitorGetsEverything(t *testing.T) {
	h := newBudgetHarness(t)
	conn, _ := attachReady(t, h)

	bridgeSide, visitorSide := net.Pipe()
	connID, err := h.m.RegisterVisitor("readytunnel", "@", "sni", "peer", "alpn", bridgeSide)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if open := readControl(t, conn); open["type"] != "open" {
		t.Fatalf("open = %v", open)
	}

	// More than the connection's budget, so the bridge reader must
	// wait on the visitor; because the visitor keeps reading, the
	// budget frees as fast as it is spent and nothing is reset
	// (upstream slow_visitors_get_everything).
	total := 24 * MaxPayloadSize
	flood(t, conn, connID, total)
	got := make([]byte, 0, total)
	buf := make([]byte, 64*1024)
	visitorSide.SetReadDeadline(time.Now().Add(30 * time.Second))
	for len(got) < total {
		n, err := visitorSide.Read(buf)
		if err != nil {
			t.Fatalf("visitor closed after %d bytes: %v", len(got), err)
		}
		got = append(got, buf[:n]...)
		time.Sleep(10 * time.Millisecond)
	}
	visitorSide.SetReadDeadline(time.Time{})
	// Reaching here means the visitor got everything: a reset would
	// have closed the visitor mid-transfer (upstream's assertion that
	// no reset message went out; gorilla connections cannot be read
	// past a deadline timeout, so the scan is expressed this way).
	pingEcho(t, conn)
}

// A connection quiet for longer than the idle timeout is reset on
// both sides (upstream route_tunnel's activity.expired arm).
func TestIdleTimeoutResetsQuietConnection(t *testing.T) {
	h := newBudgetHarness(t)
	h.m.IdleTimeout = 150 * time.Millisecond
	conn, _ := attachReady(t, h)

	bridgeSide, visitorSide := net.Pipe()
	connID, err := h.m.RegisterVisitor("readytunnel", "@", "sni", "peer", "alpn", bridgeSide)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if open := readControl(t, conn); open["type"] != "open" {
		t.Fatalf("open = %v", open)
	}

	nextReset(t, conn, connID)
	// The visitor's socket is dropped too: any read after the reset
	// fails (the pipe is closed on the server side).
	visitorSide.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := visitorSide.Read(make([]byte, 1)); err == nil {
		t.Fatal("idle visitor still readable")
	}
}

// Once either direction has ended, the other must move within the
// half-close timeout (upstream Activity.half_close).
func TestHalfCloseTimeout(t *testing.T) {
	h := newBudgetHarness(t)
	h.m.HalfCloseTimeout = 150 * time.Millisecond
	conn, _ := attachReady(t, h)

	side := &manualEOF{Conn: func() net.Conn { c, _ := net.Pipe(); return c }()}
	connID, err := h.m.RegisterVisitor("readytunnel", "@", "sni", "peer", "alpn", side)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if open := readControl(t, conn); open["type"] != "open" {
		t.Fatalf("open = %v", open)
	}

	// The visitor half-closes (EOF) and the bridge never ends its
	// side: reset after the half-close timeout.
	side.closeWrite()
	nextReset(t, conn, connID)
}

// The budgets bound what a flood can leave queued: with the visitor
// stalled, the queues never exceed the bridge budget (upstream
// stalled_visitors_hold_bounded_memory, without the /proc reading).
func TestQueuedBytesStayBounded(t *testing.T) {
	h := newBudgetHarness(t)
	conn, _ := attachReady(t, h)

	bridgeSide, _ := net.Pipe()
	connID, err := h.m.RegisterVisitor("readytunnel", "@", "sni", "peer", "alpn", bridgeSide)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if open := readControl(t, conn); open["type"] != "open" {
		t.Fatalf("open = %v", open)
	}
	flood(t, conn, connID, 24*MaxPayloadSize)

	// The bridge's inbound budget bounds the queued bytes whatever
	// the flood does.
	if used := bridgeBudgetUsed(h); used > BridgeBudget {
		t.Fatalf("queued %d > budget", used)
	}
	nextReset(t, conn, connID)
}

// bridgeBudgetUsed is the bytes waiting on the tunnel's first live
// session.
func bridgeBudgetUsed(h *harness) int {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	for _, ts := range h.m.tunnels {
		for s := range ts.sessions {
			return BridgeBudget - s.inboundBudget.available()
		}
	}
	return 0
}

// manualEOF is a pipe whose read side can be made to report EOF,
// like a visitor that half-closed its write side.
type manualEOF struct {
	net.Conn
	closed atomic.Bool
}

func (c *manualEOF) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.closed.Load() {
		return 0, io.EOF
	}
	return n, err
}

// closeWrite half-closes: reads (once unblocked by the close) return
// EOF, as a TCP FIN does.
func (c *manualEOF) closeWrite() {
	c.closed.Store(true)
	c.Conn.Close()
}
