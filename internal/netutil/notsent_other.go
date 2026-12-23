//go:build !linux

package netutil

import "net"

// limitUnsent has no TCP_NOTSENT_LOWAT outside Linux (upstream leaves
// it out the same way); the budgeted queues still bound the memory the
// server itself holds.
func limitUnsent(conn *net.TCPConn, bytes int) {}
