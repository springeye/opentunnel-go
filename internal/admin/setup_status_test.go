// The public post-restart status page (M9).
package admin

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/springeye/opentunnel-go/internal/store"
)

func TestSetupStatusGatedByMarker(t *testing.T) {
	srv, client, st := newTestServer(t)
	// Without the marker the page is 404.
	resp, err := client.Get(srv.URL + "/setup/status")
	if err != nil {
		t.Fatalf("GET /setup/status: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /setup/status without marker = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
	// With the pending marker and accounts present, it reports the
	// certificate state.
	if err := st.SetMeta(t.Context(), setupMarkerKey, setupMarkerValue); err != nil {
		t.Fatalf("set marker: %v", err)
	}
	resp, err = client.Get(srv.URL + "/setup/status")
	if err != nil {
		t.Fatalf("GET /setup/status: %v", err)
	}
	body := bodyText(resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "issued") {
		t.Fatalf("GET /setup/status = %d %q, want the issuing state", resp.StatusCode, body)
	}
	// A retired marker closes the page again.
	if err := st.SetMeta(t.Context(), setupMarkerKey, "done"); err != nil {
		t.Fatalf("set marker: %v", err)
	}
	resp, err = client.Get(srv.URL + "/setup/status")
	if err != nil {
		t.Fatalf("GET /setup/status: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /setup/status with a done marker = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestSetupStatusReadyShowsExpiry(t *testing.T) {
	srv, client, st := newTestServer(t)
	if err := st.SetMeta(t.Context(), setupMarkerKey, setupMarkerValue); err != nil {
		t.Fatalf("set marker: %v", err)
	}
	if _, err := st.CreateServerCertificate(t.Context(), "localhost", store.ServerCertificate{
		PrivateKey:  "k",
		CSR:         "csr",
		Certificate: "-----BEGIN CERTIFICATE-----",
		Expiry:      "2027-03-24T00:00:00.000Z",
	}, time.Now().UnixMilli()); err != nil {
		t.Fatalf("create server certificate: %v", err)
	}
	resp, err := client.Get(srv.URL + "/setup/status")
	if err != nil {
		t.Fatalf("GET /setup/status: %v", err)
	}
	body := bodyText(resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "2027-03-24") {
		t.Fatalf("GET /setup/status = %d %q, want the ready state with the expiry", resp.StatusCode, body)
	}
	// The ready render leaves the marker pending only until the
	// operator signs in (clearSetupMarker); the page itself 404s
	// once the marker is retired.
	marker, _, err := st.GetMeta(t.Context(), setupMarkerKey)
	if err != nil || marker != setupMarkerValue {
		t.Fatalf("marker after ready render = %q (%v), want still pending", marker, err)
	}
}
