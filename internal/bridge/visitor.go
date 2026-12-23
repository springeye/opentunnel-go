// One public connection carried by a bridge: the channel between an
// injected visitor and the bridge's data frames, per relay.rs. M2 is a
// minimal backpressure skeleton; M4 brings the upstream budget matrix
// (512 KiB per connection, 4 MiB per bridge, 5 s frame wait, slow
// visitor reset rules).
package bridge

import (
	"io"
	"sync"
	"time"
)

// channel carries one visitor's bytes between the bridge socket and
// the visitor.
type channel struct {
	sess    *session
	conn    uint32
	visitor io.ReadWriteCloser

	// queue is bounded per connection: the bridge reader delivering
	// data blocks while it is full, backing up the client's socket
	// (upstream holds budget permits; M4 replaces this with the exact
	// upstream rules).
	queue chan []byte

	// halfClose reports whether the visitor supports a graceful
	// write-side close (net.TCPConn CloseWrite).
	done      chan struct{}
	doneOnce  sync.Once
	endFlag   bool
	resetFlag bool
}

func newChannel(sess *session, conn uint32, visitor io.ReadWriteCloser) *channel {
	return &channel{
		sess:    sess,
		conn:    conn,
		visitor: visitor,
		queue:   make(chan []byte, 64),
		done:    make(chan struct{}),
	}
}

// deliver pushes data from the bridge to the visitor, blocking while
// the queue is full (backpressure on the client's socket). A visitor
// that is gone drops the data.
func (ch *channel) deliver(payload []byte) {
	select {
	case ch.queue <- payload:
	case <-ch.done:
	}
}

// end half-closes: the visitor gets everything already queued, then a
// write-side close (upstream Inbound::End queued after the data).
func (ch *channel) end() {
	ch.endFlag = true
	ch.shutdown()
}

// abort closes the connection right away (reset semantics).
func (ch *channel) abort() {
	ch.resetFlag = true
	ch.shutdown()
	ch.visitor.Close()
}

func (ch *channel) shutdown() {
	ch.doneOnce.Do(func() { close(ch.done) })
}

// readPump carries visitor data to the bridge as <=32 KiB frames
// (upstream relay's visitor→bridge direction). A stuck bridge socket
// stalls here; if it stays stuck for StallTimeout the connection is
// reset, as a visitor that stops reading would otherwise hold memory
// and the bridge (M4 replaces this with the exact budget matrix).
func (ch *channel) readPump() {
	buf := make([]byte, MaxPayloadSize)
	for {
		n, err := ch.visitor.Read(buf)
		if n > 0 {
			if !ch.sendFrames(buf[:n]) {
				ch.teardown(CodeClientIOError)
				return
			}
		}
		if err == io.EOF {
			// The visitor will not send more: tell the bridge, but
			// keep carrying bridge→visitor bytes (upstream upload's
			// half-close only sends End; the connection stays
			// registered until the bridge ends or resets it).
			ch.sess.enqueueMessage(endMessage{Type: "end", Conn: ch.conn}.json())
			return
		}
		if err != nil {
			ch.teardown(CodeClientIOError)
			return
		}
	}
}

// sendFrames splits one read into protocol-sized frames and queues
// them, waiting out stalls up to StallTimeout before giving up.
func (ch *channel) sendFrames(data []byte) bool {
	for len(data) > 0 {
		size := len(data)
		if size > MaxPayloadSize {
			size = MaxPayloadSize
		}
		frame := BuildFrame(ch.conn, data[:size])
		if !ch.enqueueStall(frame) {
			return false
		}
		data = data[size:]
	}
	return true
}

func (ch *channel) enqueueStall(frame []byte) bool {
	timer := time.NewTimer(StallTimeout)
	defer timer.Stop()
	select {
	case ch.sess.send <- outMessage{kind: outBinary, data: frame}:
		return true
	case <-timer.C:
		return false
	case <-ch.done:
		return false
	case <-ch.sess.quit:
		return false
	}
}

// teardown aborts the connection and tells the bridge.
func (ch *channel) teardown(code string) {
	ch.abort()
	ch.sess.removeChannel(ch.conn, ch)
	ch.sess.enqueueMessage(resetMessage{Type: "reset", Conn: ch.conn, Code: code}.json())
}

// writePump carries bridge data to the visitor; on end it drains the
// queue first, then half-closes (upstream end after the data).
func (ch *channel) writePump() {
	for {
		select {
		case payload := <-ch.queue:
			if _, err := ch.visitor.Write(payload); err != nil {
				ch.teardown(CodeClientIOError)
				return
			}
		case <-ch.done:
			// Drain what is left before the half-close; a reset skips
			// the leftovers.
			if ch.endFlag {
				for {
					select {
					case payload := <-ch.queue:
						if _, err := ch.visitor.Write(payload); err != nil {
							ch.visitor.Close()
							return
						}
					default:
						if closer, ok := ch.visitor.(interface{ CloseWrite() error }); ok {
							closer.CloseWrite()
						} else {
							ch.visitor.Close()
						}
						return
					}
				}
			}
			return
		}
	}
}
