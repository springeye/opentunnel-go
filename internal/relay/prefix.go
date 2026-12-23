// A connection that first replays bytes already read from it (the
// ClientHello), then passes through, per upstream tls.rs Replay.
package relay

import (
	"net"
)

// prefixConn wraps a net.Conn whose first len(prefix) bytes were
// already consumed by the ClientHello inspection.
type prefixConn struct {
	net.Conn
	prefix []byte
	pos    int
}

// Read serves the prefix first, then the underlying connection.
func (c *prefixConn) Read(b []byte) (int, error) {
	if c.pos < len(c.prefix) {
		n := copy(b, c.prefix[c.pos:])
		c.pos += n
		if c.pos == len(c.prefix) {
			// The prefix is done: release it.
			c.prefix = nil
			c.pos = 0
		}
		return n, nil
	}
	return c.Conn.Read(b)
}
