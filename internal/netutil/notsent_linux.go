//go:build linux

package netutil

import (
	"net"
	"syscall"
)

// tcpNotSentLowat is Linux's TCP_NOTSENT_LOWAT socket option (the
// constant is not exported by the stdlib syscall package).
const tcpNotSentLowat = 25 // IPPROTO_TCP

// limitUnsent sets TCP_NOTSENT_LOWAT (upstream net::limit_unsent).
func limitUnsent(conn *net.TCPConn, bytes int) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		_ = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpNotSentLowat, bytes)
	})
}
