// DELETE closes the tunnel's live bridges (the M1 leftover).
package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/springeye/opentunnel-go/internal/bridge"
	"github.com/springeye/opentunnel-go/internal/store"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

// TestRemoveClosesBridges: DELETE closes the tunnel's bridges with
// 1000 "deleted" and releases their routes (upstream service.rs
// delete: finish_channels + close(1000, "deleted")).
func TestRemoveClosesBridges(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "tunnels.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := NewService(st, "example.test")
	bridges := bridge.NewManager(st)
	svc.SetBridges(bridges)

	created, err := svc.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	id, token := created.Info.ID, created.Token
	loaded, found, err := st.LoadTunnel(context.Background(), id)
	if err != nil || !found {
		t.Fatalf("load: %v %v", err, found)
	}
	rec := loaded.Record
	rec.Certificate = &tunnel.CertificateInfo{
		ID: "cert_x",
		State: tunnel.CertificateState{
			Type: tunnel.CertStateReady, Certificate: "C", Chain: "C",
			Expiry: "2030-01-01T00:00:00.000Z",
		},
	}
	revision, err := st.SaveTunnel(context.Background(), rec, loaded.Revision)
	if err != nil {
		t.Fatal(err)
	}
	_ = revision

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/tunnel/{id}/connect", bridges.UpgradeHandler())
	srv := httptest.NewServer(mux)
	defer srv.Close()
	dialer := websocket.Dialer{Subprotocols: []string{bridge.SubprotocolV1}, HandshakeTimeout: 5 * time.Second}
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/tunnel/" + id + "/connect"
	conn, _, err := dialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	attach, _ := json.Marshal(map[string]any{
		"type": "attach", "token": token, "routes": []string{"@"},
	})
	if err := conn.WriteMessage(websocket.TextMessage, attach); err != nil {
		t.Fatal(err)
	}
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		var value map[string]any
		if json.Unmarshal(data, &value) == nil && value["type"] == "attached" {
			break
		}
	}

	// DELETE through the service closes the bridge.
	if err := svc.Remove(context.Background(), id, token); err != nil {
		t.Fatalf("remove: %v", err)
	}
	for {
		_, _, err := conn.ReadMessage()
		if err == nil {
			continue
		}
		closeErr, ok := err.(*websocket.CloseError)
		if !ok || closeErr.Code != 1000 || closeErr.Text != "deleted" {
			t.Fatalf("close = %v, want 1000 deleted", err)
		}
		break
	}
}
