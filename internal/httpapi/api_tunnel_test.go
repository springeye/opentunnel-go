package httpapi

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/springeye/opentunnel-go/internal/tunnel"
)

// tunnelCSR builds a PEM CSR exactly as the clients do: P-256,
// ECDSA-SHA256, CN and SANs for the hostname and its wildcard.
func tunnelCSR(t *testing.T, hostname string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:            pkix.Name{CommonName: hostname},
		DNSNames:           []string{hostname, "*." + hostname},
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}, key)
	if err != nil {
		t.Fatalf("create CSR: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

// createTunnel creates one tunnel against srv, returning the response.
func createTunnel(t *testing.T, srv *httptest.Server) (*http.Response, struct {
	Tunnel tunnel.TunnelInfo `json:"tunnel"`
	Token  string            `json:"token"`
}) {
	t.Helper()
	resp, err := http.Post(srv.URL+"/api/tunnel", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("POST /api/tunnel: %v", err)
	}
	var body struct {
		Tunnel tunnel.TunnelInfo `json:"tunnel"`
		Token  string            `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	return resp, body
}

func TestTunnelCRUDFlow(t *testing.T) {
	api, _ := newTestAPI(t)
	srv := httptest.NewServer(api.Handler())
	defer srv.Close()

	// 1. Create: 201 {"tunnel":...,"token":...}.
	resp, created := createTunnel(t, srv)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", resp.StatusCode)
	}
	id, hostname, token := created.Tunnel.ID, created.Tunnel.Hostname, created.Token
	if hostname != id+".localhost" {
		t.Fatalf("hostname = %q, want %q", hostname, id+".localhost")
	}

	// 2. Get with the token: 200 TunnelInfo with keys in order.
	req, _ := http.NewRequest("GET", srv.URL+"/api/tunnel/"+id, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/tunnel/%s: %v", id, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get status = %d, want 200 (body %s)", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), `"id":"`) ||
		strings.Index(string(raw), `"id"`) > strings.Index(string(raw), `"hostname"`) ||
		strings.Index(string(raw), `"hostname"`) > strings.Index(string(raw), `"state"`) {
		t.Errorf("TunnelInfo key order wrong: %s", raw)
	}

	// 3. Bind a CSR: 202 CertificateInfo issuing.
	csr := tunnelCSR(t, hostname)
	bindReq, _ := http.NewRequest("POST", srv.URL+"/api/tunnel/"+id+"/certificate", strings.NewReader(fmt.Sprintf(`{"csr":%q}`, csr)))
	bindReq.Header.Set("Authorization", "Bearer "+token)
	bindReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(bindReq)
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	var cert tunnel.CertificateInfo
	raw2, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("bind status = %d, want 202 (body %s)", resp.StatusCode, raw2)
	}
	if err := json.Unmarshal(raw2, &cert); err != nil {
		t.Fatalf("decode bind response: %v", err)
	}
	if !strings.HasPrefix(string(raw2), `{"id":"`) ||
		strings.Index(string(raw2), `"state"`) < 0 ||
		strings.Index(string(raw2), `"id"`) > strings.Index(string(raw2), `"state"`) {
		t.Errorf("CertificateInfo key order wrong: %s", raw2)
	}
	if cert.State.Type != tunnel.CertStateIssuing {
		t.Fatalf("certificate state = %+v, want issuing", cert.State)
	}
	// The tunnel view now carries the bound certificate ID.
	respView, err := doJSON(srv, "GET", "/api/tunnel/"+id, token, "")
	if err != nil {
		t.Fatalf("get after bind: %v", err)
	}
	var refreshed tunnel.TunnelInfo
	json.NewDecoder(respView.Body).Decode(&refreshed)
	respView.Body.Close()
	if respView.StatusCode != http.StatusOK || refreshed.CertificateID != cert.ID {
		t.Fatalf("view after bind = %d %+v, want certificateID %q", respView.StatusCode, refreshed, cert.ID)
	}

	// Same CSR again: the current certificate (202), so provisioning resumes.
	resp, err = doJSON(srv, "POST", "/api/tunnel/"+id+"/certificate", token,
		fmt.Sprintf(`{"csr":%q}`, csr))
	if err != nil {
		t.Fatalf("re-bind: %v", err)
	}
	var resumed tunnel.CertificateInfo
	json.NewDecoder(resp.Body).Decode(&resumed)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || resumed.ID != cert.ID {
		t.Fatalf("re-bind = %d %+v, want 202 with certificate %s", resp.StatusCode, resumed, cert.ID)
	}

	// 4. GET certificate: 200.
	resp, err = doJSON(srv, "GET", "/api/tunnel/"+id+"/certificate", token, "")
	if err != nil {
		t.Fatalf("get certificate: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get certificate status = %d, want 200", resp.StatusCode)
	}

	// 5. Delete: 204, then every authenticated route 404s.
	resp, err = doJSON(srv, "DELETE", "/api/tunnel/"+id, token, "")
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", resp.StatusCode)
	}
	for _, path := range []string{"/api/tunnel/" + id, "/api/tunnel/" + id + "/certificate"} {
		resp, err := doJSON(srv, "GET", path, token, "")
		if err != nil {
			t.Fatalf("get %s after delete: %v", path, err)
		}
		var body struct {
			Tag      string `json:"_tag"`
			TunnelID string `json:"tunnelID"`
		}
		json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound || body.Tag != "TunnelNotFoundError" || body.TunnelID != id {
			t.Fatalf("get %s after delete = %d %+v, want 404 TunnelNotFoundError", path, resp.StatusCode, body)
		}
	}

	// The bridge route is not registered in M1: plain 404.
	resp, err = doJSON(srv, "GET", "/api/tunnel/"+id+"/connect", token, "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("connect status = %d, want a natural 404 until M2", resp.StatusCode)
	}
}

func TestAuthAndErrorContract(t *testing.T) {
	api, _ := newTestAPI(t)
	srv := httptest.NewServer(api.Handler())
	defer srv.Close()

	_, created := createTunnel(t, srv)
	id, token := created.Tunnel.ID, created.Token

	// Missing token: 401 {"_tag":"UnauthorizedError","message":...}.
	resp, err := doJSON(srv, "GET", "/api/tunnel/"+id, "", "")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token status = %d, want 401", resp.StatusCode)
	}
	if string(body) != `{"_tag":"UnauthorizedError","message":"Invalid bearer token"}` {
		t.Fatalf("401 body = %s", body)
	}

	// Wrong token: same.
	resp, _ = doJSON(srv, "GET", "/api/tunnel/"+id, "rly_nope", "")
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || string(raw) != string(body) {
		t.Fatalf("wrong token = %d %s", resp.StatusCode, raw)
	}

	// Missing tunnel with a syntactically valid token shape:
	// 404 {"_tag":"TunnelNotFoundError","tunnelID":...,"message":...}.
	resp, _ = doJSON(srv, "GET", "/api/tunnel/nottunnelid0", token, "")
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	want := `{"_tag":"TunnelNotFoundError","tunnelID":"nottunnelid0","message":"Tunnel not found"}`
	if resp.StatusCode != http.StatusNotFound || string(raw) != want {
		t.Fatalf("missing tunnel = %d %s, want %d %s", resp.StatusCode, raw, 404, want)
	}

	// Certificate of a tunnel without one:
	// {"_tag":"CertificateNotFoundError","tunnelID":...,"message":...}.
	resp, _ = doJSON(srv, "GET", "/api/tunnel/"+id+"/certificate", token, "")
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	want = fmt.Sprintf(`{"_tag":"CertificateNotFoundError","tunnelID":%q,"message":"Certificate not found"}`, id)
	if resp.StatusCode != http.StatusNotFound || string(raw) != want {
		t.Fatalf("no certificate = %d %s, want %s", resp.StatusCode, raw, want)
	}

	// A non-JSON content type: 415 bare text/plain.
	req, _ := http.NewRequest("POST", srv.URL+"/api/tunnel", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "text/plain")
	resp, _ = http.DefaultClient.Do(req)
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType ||
		resp.Header.Get("Content-Type") != "text/plain" ||
		string(raw) != "Unsupported content-type: text/plain" {
		t.Fatalf("415 = %d %q %q", resp.StatusCode, resp.Header.Get("Content-Type"), raw)
	}

	// An unreadable body: bare 400.
	resp, _ = doJSON(srv, "POST", "/api/tunnel", token, "not json")
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad JSON status = %d, want bare 400", resp.StatusCode)
	}

	// A custom name: tagged 400.
	resp, _ = doJSON(srv, "POST", "/api/tunnel", token, `{"name":"myapp"}`)
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	want = `{"_tag":"InvalidRequestError","message":"Custom tunnel names are not supported; omit name to get a random hostname"}`
	if resp.StatusCode != http.StatusBadRequest || string(raw) != want {
		t.Fatalf("custom name = %d %s", resp.StatusCode, raw)
	}

	// A bind without a CSR: bare 400.
	resp, _ = doJSON(srv, "POST", "/api/tunnel/"+id+"/certificate", token, `{}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bind without csr = %d, want bare 400", resp.StatusCode)
	}

	// A bind with a CSR that does not parse: tagged 400.
	resp, _ = doJSON(srv, "POST", "/api/tunnel/"+id+"/certificate", token, `{"csr":"garbage"}`)
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	want = `{"_tag":"InvalidRequestError","message":"Failed to parse CSR"}`
	if resp.StatusCode != http.StatusBadRequest || string(raw) != want {
		t.Fatalf("garbage CSR = %d %s", resp.StatusCode, raw)
	}

	// A CSR for the wrong hostname: tagged 400 with provided/expected.
	other := tunnelCSR(t, "xyz.localhost")
	resp, _ = doJSON(srv, "POST", "/api/tunnel/"+id+"/certificate", token,
		fmt.Sprintf(`{"csr":%q}`, other))
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest ||
		!strings.Contains(string(raw), `"_tag":"InvalidHostnameError"`) ||
		!strings.Contains(string(raw), `"expected":"`+created.Tunnel.Hostname+`"`) {
		t.Fatalf("wrong-hostname CSR = %d %s", resp.StatusCode, raw)
	}

	// Unknown /api path: bare 404.
	resp, _ = doJSON(srv, "GET", "/api/nonsense", token, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown api path = %d, want 404", resp.StatusCode)
	}
}

// doJSON performs a request with an optional bearer token and body.
func doJSON(srv *httptest.Server, method, path, token, body string) (*http.Response, error) {
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return http.DefaultClient.Do(req)
}
