// The bridge upgrade: GET /api/tunnel/:id/connect, per
// crates/opentunnel-server/src/http.rs.
package bridge

import (
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/springeye/opentunnel-go/internal/netutil"
)

// UpgradeHandler returns the handler for the bridge connect route: it
// negotiates the subprotocol, upgrades and hands the socket to the
// manager. A client that offers none of the supported subprotocols is
// answered 426, as upstream does.
func (m *Manager) UpgradeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		chosen := SelectSubprotocol(offeredSubprotocols(r.Header))
		if chosen == "" {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusUpgradeRequired)
			w.Write([]byte("Expected opentunnel WebSocket subprotocol"))
			return
		}
		upgrader := websocket.Upgrader{
			Subprotocols:     []string{chosen},
			CheckOrigin:      func(*http.Request) bool { return true }, // non-browser client
			HandshakeTimeout: 10 * time.Second,
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			// The upgrade already wrote the error response.
			return
		}
		// Keepalive and no Nagle on the bridge socket too (upstream
		// tunes every accepted socket).
		if tcp, ok := conn.UnderlyingConn().(*net.TCPConn); ok {
			netutil.Tune(tcp)
		}
		m.Serve(id, conn)
	}
}

// offeredSubprotocols reads the client's Sec-WebSocket-Protocol list,
// in offer order.
func offeredSubprotocols(header http.Header) []string {
	raw := header.Get("Sec-Websocket-Protocol")
	if raw == "" {
		return nil
	}
	var offered []string
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry != "" {
			offered = append(offered, entry)
		}
	}
	return offered
}
