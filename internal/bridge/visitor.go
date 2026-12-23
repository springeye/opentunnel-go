// One public connection carried by a bridge: the channel between an
// injected visitor and the bridge's data frames, per relay.rs
// route_tunnel and bridge.rs's budget matrix.
//
// Budgets (bridge.rs CHANNEL_BUDGET / BRIDGE_BUDGET / OUTBOUND_BUDGET
// and BUFFERED_BYTES_LIMIT): data from the client is queued for its
// visitor without waiting until a budget is spent; then the bridge
// reader stops reading (TCP backpressure on the client) and waits at
// most one stall for visitors to take data, resetting those that took
// nothing. Visitor reads wait while the bridge's outbound budget is
// spent. Every carried connection also has idle and half-close
// timeouts (net.rs Timeouts): quiet for too long, it is reset on both
// sides, whether the visitor or the target vanished.
package bridge

import (
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/springeye/opentunnel-go/internal/metrics"
)

// activity is when a carried connection last moved, shared by its two
// directions (upstream net.rs Activity).
type activity struct {
	startMS    int64
	last       atomic.Int64 // Unix ms of the last touch
	halfClosed atomic.Bool
}

func newActivity() *activity {
	now := time.Now().UnixMilli()
	a := &activity{startMS: now}
	a.last.Store(now)
	return a
}

func (a *activity) touch() { a.last.Store(time.Now().UnixMilli()) }

// halfClose marks one direction ended; the other now gets the
// half-close timeout.
func (a *activity) halfClose() {
	a.touch()
	a.halfClosed.Store(true)
}

// channel carries one visitor's bytes between the bridge socket and
// the visitor.
type channel struct {
	sess    *session
	conn    uint32
	visitor io.ReadWriteCloser

	// inbound is data from the client waiting for the visitor,
	// bounded in bytes by the budgets held before each push (upstream
	// keeps an unbounded message channel bounded in bytes by permits).
	mu       sync.Mutex
	inbound  [][]byte
	done     chan struct{}
	doneOnce sync.Once

	// outstanding is client data queued but not yet taken by the
	// visitor's socket (upstream: the channel budget's taken permits).
	outstanding atomic.Int64
	// drainedAt is when the visitor last took data (Unix ms); the
	// stall scan resets channels whose visitor took nothing for the
	// stall (upstream drained_at).
	drainedAt atomic.Int64
	// endFlag: the client ended its side; the visitor gets everything
	// queued, then a write-side close (upstream Inbound::End queued
	// after the data).
	endFlag atomic.Bool

	// activity drives the idle and half-close timeouts.
	activity *activity

	// peer is the visitor's TCP address, for the admin console's
	// per-connection view (M7).
	peer string
	// in/out count this connection's carried bytes, visitor→bridge
	// and bridge→visitor (the admin console's detail view).
	in  atomic.Int64
	out atomic.Int64

	// taken counts bytes the write pump split into progress chunks
	// for, refreshing drainedAt while a slow reader keeps reading
	// (upstream write_watched's PROGRESS accounting).
	notify chan struct{} // capacity 1
}

func newChannel(sess *session, conn uint32, visitor io.ReadWriteCloser, peer string) *channel {
	ch := &channel{
		sess:     sess,
		conn:     conn,
		visitor:  visitor,
		peer:     peer,
		done:     make(chan struct{}),
		activity: newActivity(),
		notify:   make(chan struct{}, 1),
	}
	ch.drainedAt.Store(time.Now().UnixMilli())
	return ch
}

func (ch *channel) isDone() bool {
	select {
	case <-ch.done:
		return true
	default:
		return false
	}
}

func (ch *channel) shutdown() {
	ch.doneOnce.Do(func() { close(ch.done) })
}

// push queues data from the client for the visitor; false when the
// channel is gone (the data and its budget share are dropped, as
// upstream drops data for a visitor that is gone).
func (ch *channel) push(payload []byte) bool {
	ch.mu.Lock()
	if ch.isDone() {
		ch.mu.Unlock()
		return false
	}
	ch.inbound = append(ch.inbound, payload)
	ch.mu.Unlock()
	select {
	case ch.notify <- struct{}{}:
	default:
	}
	return true
}

// pop takes the next queued payload; nil once the channel is done and
// everything queued was taken.
func (ch *channel) pop() []byte {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if len(ch.inbound) == 0 {
		return nil
	}
	payload := ch.inbound[0]
	ch.inbound[0] = nil
	ch.inbound = ch.inbound[1:]
	return payload
}

// takeLocal accounts n bytes against the connection's own budget
// (512 KiB), all or nothing (upstream channel.budget).
func (ch *channel) takeLocal(n int) bool {
	for {
		cur := ch.outstanding.Load()
		if cur+int64(n) > ChannelBudget {
			return false
		}
		if ch.outstanding.CompareAndSwap(cur, cur+int64(n)) {
			return true
		}
	}
}

// giveLocal gives n bytes back once the visitor's socket took them.
func (ch *channel) giveLocal(n int) { ch.outstanding.Add(-int64(n)) }

// waiting reports whether the visitor has data waiting and took none
// for the stall: the stall scan resets exactly these (upstream
// reset_stalled's filter).
func (ch *channel) waiting(stallMS int64) bool {
	if ch.outstanding.Load() == 0 {
		return false
	}
	return time.Now().UnixMilli()-ch.drainedAt.Load() >= stallMS
}

// visitorWaiting reports whether data is queued for this visitor at
// all (the bridge reader's "data starts waiting for this visitor
// now" marker).
func (ch *channel) visitorWaiting() bool { return ch.outstanding.Load() > 0 }

// writeChunks writes payload in progress-sized chunks, refreshing
// drainedAt and giving the budgets back as the visitor's socket takes
// the bytes (upstream write_watched: a visitor that acknowledges
// PROGRESS bytes is reading, however slowly, and must not be taken
// for stalled). With TCP_NOTSENT_LOWAT on the socket a completed
// write means the peer read the data, so a visitor reading slower
// than about one chunk per stall (~12 KiB/s) is eventually reset
// while one reading faster never is.
func (ch *channel) writeChunks(payload []byte, held *heldBytes) error {
	for len(payload) > 0 {
		size := len(payload)
		if size > Progress {
			size = Progress
		}
		if _, err := ch.visitor.Write(payload[:size]); err != nil {
			return err
		}
		ch.out.Add(int64(size))
		metrics.BytesOut.Add(int64(size))
		payload = payload[size:]
		ch.activity.touch()
		ch.drainedAt.Store(time.Now().UnixMilli())
		ch.giveLocal(size)
		held.give(size)
	}
	return nil
}

// heldBytes tracks the budget share of one queued payload across its
// three budgets (connection, bridge, machine), giving it back as the
// visitor takes the bytes.
type heldBytes struct {
	ch     *channel
	sess   *session
	local  int // connection share not yet given back
	shared int // bridge + machine share not yet given back
}

func (h *heldBytes) give(n int) {
	if h.local > 0 {
		take := min(n, h.local)
		h.local -= take
		n -= take
	}
	if n > 0 && h.shared > 0 {
		take := min(n, h.shared)
		h.shared -= take
		h.sess.inboundBudget.release(take)
		h.sess.m.Buffered.release(take)
	}
}

func (h *heldBytes) giveAll() {
	if h.local > 0 {
		h.ch.giveLocal(h.local)
		h.local = 0
	}
	if h.shared > 0 {
		h.sess.inboundBudget.release(h.shared)
		h.sess.m.Buffered.release(h.shared)
		h.shared = 0
	}
}

// end half-closes: the visitor gets everything already queued, then a
// write-side close (upstream end after the data).
func (ch *channel) end() {
	ch.endFlag.Store(true)
	ch.activity.halfClose()
	ch.shutdown()
}

// abort closes the connection right away (reset semantics) and stops
// both pumps.
func (ch *channel) abort() {
	ch.shutdown()
	ch.visitor.Close()
}

// readPump carries visitor data to the bridge as <=32 KiB frames
// (upstream relay.rs upload). A frame is queued for the bridge's
// socket only once the visitor's share of the outbound budget and the
// machine's is taken; past it the read waits (backpressure on the
// visitor). The pump stops at the visitor's EOF: the bridge hears
// `end`, but bridge→visitor bytes keep flowing (upstream keeps
// route_tunnel's download running until it ends too).
func (ch *channel) readPump() {
	buf := make([]byte, MaxPayloadSize)
	for {
		n, err := ch.visitor.Read(buf)
		if n > 0 {
			ch.in.Add(int64(n))
			metrics.BytesIn.Add(int64(n))
			ch.activity.touch()
			if !ch.sendFrames(buf[:n]) {
				metrics.ResetsClientIO.Add(1)
				ch.teardown(CodeClientIOError)
				return
			}
		}
		if err == io.EOF {
			ch.activity.halfClose()
			ch.sess.enqueueMessage(endMessage{Type: "end", Conn: ch.conn}.json())
			return
		}
		if err != nil {
			metrics.ResetsClientIO.Add(1)
			ch.teardown(CodeClientIOError)
			return
		}
	}
}

// sendFrames splits one read into protocol-sized frames and queues
// them, taking the outbound budgets first (upstream hold_outbound).
func (ch *channel) sendFrames(data []byte) bool {
	for len(data) > 0 {
		size := len(data)
		if size > MaxPayloadSize {
			size = MaxPayloadSize
		}
		frame := BuildFrame(ch.conn, data[:size])
		held := size
		if !ch.sess.outboundBudget.acquire(held, ch.done) {
			return false
		}
		if !ch.sess.m.Buffered.acquire(held, ch.done) {
			ch.sess.outboundBudget.release(held)
			return false
		}
		if !ch.sess.enqueueHeld(outMessage{kind: outBinary, data: frame, held: held}) {
			// The writer owns the budgets of a queued message; a
			// dropped one gives them back here.
			ch.sess.outboundBudget.release(held)
			ch.sess.m.Buffered.release(held)
			return false
		}
		data = data[size:]
	}
	return true
}

// teardown aborts the connection and tells the bridge (upstream
// reset with client_io_error).
func (ch *channel) teardown(code string) {
	ch.activity.halfClose()
	ch.abort()
	ch.sess.removeChannel(ch.conn, ch)
	ch.sess.enqueueMessage(resetMessage{Type: "reset", Conn: ch.conn, Code: code}.json())
}

// writePump carries bridge data to the visitor; on end it drains the
// queue first, then half-closes (upstream download). When the whole
// route is done the channel forgets itself (upstream route_tunnel
// removes the channel when it ends, not when either single direction
// does).
func (ch *channel) writePump() {
	held := &heldBytes{ch: ch, sess: ch.sess}
	for {
		var payload []byte
		ch.mu.Lock()
		if len(ch.inbound) > 0 {
			payload = ch.inbound[0]
			ch.inbound[0] = nil
			ch.inbound = ch.inbound[1:]
		}
		ch.mu.Unlock()
		if payload == nil {
			if ch.isDone() {
				break
			}
			select {
			case <-ch.notify:
			case <-ch.done:
			}
			continue
		}
		held.local = len(payload)
		held.shared = len(payload)
		if err := ch.writeChunks(payload, held); err != nil {
			metrics.ResetsClientIO.Add(1)
			held.giveAll()
			ch.teardown(CodeClientIOError)
			ch.releaseRemaining()
			return
		}
	}
	if ch.endFlag.Load() {
		// Drained everything queued before the half-close (upstream
		// Inbound::End after the data).
		if closer, ok := ch.visitor.(interface{ CloseWrite() error }); ok {
			closer.CloseWrite()
		} else {
			ch.visitor.Close()
		}
	}
	ch.sess.removeChannel(ch.conn, ch)
}

// releaseRemaining gives the budgets of everything still queued back
// (a visitor that is gone drops the data and its share, upstream
// says). Called when the write pump exits early.
func (ch *channel) releaseRemaining() {
	ch.mu.Lock()
	rest := ch.inbound
	ch.inbound = nil
	ch.mu.Unlock()
	for _, payload := range rest {
		ch.giveLocal(len(payload))
		ch.sess.inboundBudget.release(len(payload))
		ch.sess.m.Buffered.release(len(payload))
	}
}

// watchTimeouts resets the connection when it stays quiet longer than
// the timeouts allow (upstream route_tunnel's activity.expired arm):
// nothing in either direction for the idle timeout, or — once either
// direction has ended — the other must move within the half-close
// timeout. The visitor's socket is dropped and the bridge told.
func (ch *channel) watchTimeouts() {
	idleMS := ch.sess.m.IdleTimeout.Milliseconds()
	halfMS := ch.sess.m.HalfCloseTimeout.Milliseconds()
	for {
		limit := idleMS
		if ch.activity.halfClosed.Load() {
			limit = halfMS
		}
		deadline := ch.activity.last.Load() + limit
		now := time.Now().UnixMilli()
		if now >= deadline {
			slog.Debug("idle tunnel connection closed",
				"tunnel", ch.sess.tunnelID, "conn", ch.conn)
			metrics.ResetsIdle.Add(1)
			ch.teardown(CodeClientIOError)
			return
		}
		// Wake at least every half-close, so a half-close shortens
		// the wait (upstream nets the sleep the same way).
		wait := deadline - now
		if wait > halfMS {
			wait = halfMS
		}
		time.Sleep(time.Duration(wait) * time.Millisecond)
	}
}
