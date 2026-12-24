// Package netutil is socket hygiene for every public and internal
// connection, per crates/opentunnel-server/src/net.rs: TCP keepalive so
// the kernel notices a dead peer, no Nagle delay, and (Linux) a bounded
// unsent send buffer so a stalled peer holds little kernel memory.
package netutil

import (
	"net"
	"time"
)

// Keepalive probe schedule (upstream KEEPALIVE_TIME/INTERVAL/RETRIES):
// first probe after this much silence, then every interval; a peer that
// answers none of the probes is gone (about two minutes in all).
const (
	KeepaliveTime     = 60 * time.Second
	KeepaliveInterval = 15 * time.Second
	KeepaliveRetries  = 4
)

// Tune turns on TCP keepalive and disables Nagle's delay: the server
// forwards whatever it has at once (control messages, data frames, TLS
// records), and Nagle's wait for an ACK held small writes back for the
// peer's delayed ACK (upstream net::tune).
func Tune(conn *net.TCPConn) {
	if conn == nil {
		return
	}
	_ = conn.SetKeepAlive(true)
	_ = conn.SetKeepAliveConfig(net.KeepAliveConfig{
		Idle:     KeepaliveTime,
		Interval: KeepaliveInterval,
		Count:    KeepaliveRetries,
	})
	_ = conn.SetNoDelay(true)
}

// UnsentLimit is the TCP_NOTSENT_LOWAT applied to visitor sockets
// (upstream relay.rs UNSENT_LIMIT): data in flight is not limited, so
// throughput is not either, but data for a peer that stopped reading
// waits in the server's budgeted queue rather than in megabytes of
// kernel memory, and writes complete as the peer reads instead of only
// once half of a large send buffer is free.
const UnsentLimit = 128 * 1024

// LimitUnsent keeps at most UnsentLimit bytes not yet sent in the
// socket's send buffer. Linux only (TCP_NOTSENT_LOWAT); elsewhere it
// does nothing (see notsent_linux.go / notsent_other.go).
func LimitUnsent(conn *net.TCPConn) {
	limitUnsent(conn, UnsentLimit)
}
