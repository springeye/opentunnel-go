// Package httpapi serves the HTTP API: /health and the tunnel API with
// the upstream Worker's exact paths, status codes, bodies and error
// contract (crates/opentunnel-server/src/http.rs).
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/springeye/opentunnel-go/internal/bridge"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

// maxBody is the request body limit, as upstream MAX_BODY.
const maxBody = 1024 * 1024

// API holds the dependencies for the HTTP handlers.
type API struct {
	store   *store.Store
	tunnels *service.Service
	bridges *bridge.Manager
}

// New creates the API backed by the given store and tunnel service.
func New(st *store.Store, tunnels *service.Service) *API {
	return &API{store: st, tunnels: tunnels}
}

// SetBridges wires the bridge manager, enabling the
// GET /api/tunnel/:id/connect WebSocket route (M2).
func (a *API) SetBridges(m *bridge.Manager) { a.bridges = m }

// Handler returns the root http.Handler with all routes registered.
// Without a bridge manager (M1) requests to the connect route fall
// through to the 404 handler.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", a.handleHealth)
	mux.HandleFunc("POST /api/tunnel", a.handleCreate)
	mux.HandleFunc("GET /api/tunnel/{id}", a.handleInfo)
	mux.HandleFunc("DELETE /api/tunnel/{id}", a.handleRemove)
	mux.HandleFunc("POST /api/tunnel/{id}/certificate", a.handleBind)
	mux.HandleFunc("GET /api/tunnel/{id}/certificate", a.handleCertificate)
	if a.bridges != nil {
		mux.HandleFunc("GET /api/tunnel/{id}/connect", a.bridges.UpgradeHandler())
	}
	return mux
}

func (a *API) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	status := "ok"
	code := http.StatusOK
	if err := a.store.Ping(ctx); err != nil {
		status = "degraded"
		code = http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"status": status})
}

// orderedField is one key/value of an ordered JSON error body, in the
// order upstream's `ordered` helper emits them.
type orderedField struct {
	key   string
	value any
}

// writeOrdered writes a JSON object with its keys exactly in the given
// order (encoding/json on a map would sort them).
func writeOrdered(w http.ResponseWriter, status int, fields ...orderedField) {
	var b strings.Builder
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(f.key)
		value, _ := json.Marshal(f.value)
		b.Write(key)
		b.WriteByte(':')
		b.Write(value)
	}
	b.WriteByte('}')
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	io.WriteString(w, b.String())
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	b, err := json.Marshal(body)
	if err != nil {
		writeUnavailable(w, "marshal response")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(b)
}

// 401: {"_tag":"UnauthorizedError","message":"Invalid bearer token"}.
func writeUnauthorized(w http.ResponseWriter) {
	writeOrdered(w, http.StatusUnauthorized,
		orderedField{"_tag", "UnauthorizedError"},
		orderedField{"message", "Invalid bearer token"},
	)
}

// 404 for a tunnel:
// {"_tag":"TunnelNotFoundError","tunnelID":id,"message":"Tunnel not found"}.
func writeTunnelNotFound(w http.ResponseWriter, id string) {
	writeOrdered(w, http.StatusNotFound,
		orderedField{"_tag", "TunnelNotFoundError"},
		orderedField{"tunnelID", id},
		orderedField{"message", "Tunnel not found"},
	)
}

// 404 for a certificate:
// {"_tag":"CertificateNotFoundError","tunnelID":id,"message":"Certificate not found"}.
func writeCertificateNotFound(w http.ResponseWriter, id string) {
	writeOrdered(w, http.StatusNotFound,
		orderedField{"_tag", "CertificateNotFoundError"},
		orderedField{"tunnelID", id},
		orderedField{"message", "Certificate not found"},
	)
}

// 400: {"_tag":"InvalidRequestError","message":...}.
func writeInvalidRequest(w http.ResponseWriter, message string) {
	writeOrdered(w, http.StatusBadRequest,
		orderedField{"_tag", "InvalidRequestError"},
		orderedField{"message", message},
	)
}

// 400: {"_tag":"InvalidHostnameError","provided":...,"expected":...,"message":...}.
func writeInvalidHostname(w http.ResponseWriter, provided, expected string) {
	writeOrdered(w, http.StatusBadRequest,
		orderedField{"_tag", "InvalidHostnameError"},
		orderedField{"provided", provided},
		orderedField{"expected", expected},
		orderedField{"message", "CSR hostname does not match tunnel hostname"},
	)
}

// 409: {"_tag":"CertificateInProgressError","tunnelID":id,"message":...}.
func writeInProgress(w http.ResponseWriter, id string) {
	writeOrdered(w, http.StatusConflict,
		orderedField{"_tag", "CertificateInProgressError"},
		orderedField{"tunnelID", id},
		orderedField{"message", "Certificate issuance is already in progress"},
	)
}

// 409: {"_tag":"HostnameUnavailableError","name":id,"message":...}.
func writeHostnameUnavailable(w http.ResponseWriter, name string) {
	writeOrdered(w, http.StatusConflict,
		orderedField{"_tag", "HostnameUnavailableError"},
		orderedField{"name", name},
		orderedField{"message", "Hostname is unavailable"},
	)
}

// 503: {"_tag":"ServiceUnavailableError","message":...} with a
// Retry-After header. Real rate limits and backpressure are M4; M1
// only guarantees this shape on internal errors.
func writeUnavailable(w http.ResponseWriter, message string) {
	w.Header().Set("Retry-After", retryAfterSeconds(1000))
	writeOrdered(w, http.StatusServiceUnavailable,
		orderedField{"_tag", "ServiceUnavailableError"},
		orderedField{"message", message},
	)
}

// 429: {"_tag":"RateLimitedError","message":...} with Retry-After.
// Not produced by M1 logic; the shape is here for M4 and the vectors.
func writeRateLimited(w http.ResponseWriter, message string, afterMS int64) {
	w.Header().Set("Retry-After", retryAfterSeconds(afterMS))
	writeOrdered(w, http.StatusTooManyRequests,
		orderedField{"_tag", "RateLimitedError"},
		orderedField{"message", message},
	)
}

// retryAfterSeconds is Retry-After in whole seconds, at least one
// (upstream http.rs retry_after).
func retryAfterSeconds(ms int64) string {
	s := (ms + 999) / 1000
	if s < 1 {
		s = 1
	}
	return strconv.FormatInt(s, 10)
}

// bearer extracts the bearer token from the Authorization header,
// matching the scheme case-insensitively as upstream does; empty when
// absent or malformed.
func bearer(header http.Header) string {
	value := header.Get("Authorization")
	if len(value) < 7 || !strings.EqualFold(value[:7], "bearer ") {
		return ""
	}
	return value[7:]
}

// payload reads a JSON body the way the Worker's API did: a non-JSON
// content type is 415 (bare text/plain), an unreadable or mistyped
// body a bare 400, and the value must be a JSON object.
func payload(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		mime := strings.TrimSpace(strings.SplitN(ct, ";", 2)[0])
		if !strings.EqualFold(mime, "application/json") {
			// The Worker's API sent a bare `text/plain` here.
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusUnsupportedMediaType)
			fmt.Fprintf(w, "Unsupported content-type: %s", mime)
			return nil, false
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	var value map[string]any
	if err := json.Unmarshal(body, &value); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	return value, true
}

// handleCreate implements POST /api/tunnel: 201 with the tunnel and a
// token shown only once.
func (a *API) handleCreate(w http.ResponseWriter, r *http.Request) {
	body, ok := payload(w, r)
	if !ok {
		return
	}
	// Upstream rejects custom names: a string `name` gets a tagged 400,
	// a non-string `name` a bare 400.
	if raw, present := body["name"]; present && raw != nil {
		if _, isString := raw.(string); isString {
			writeInvalidRequest(w, "Custom tunnel names are not supported; omit name to get a random hostname")
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	created, err := a.tunnels.Create(r.Context())
	if err != nil {
		var unavailable *service.HostnameUnavailableError
		if errors.As(err, &unavailable) {
			writeHostnameUnavailable(w, unavailable.Name)
			return
		}
		writeUnavailable(w, "create tunnel")
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		Tunnel tunnel.TunnelInfo `json:"tunnel"`
		Token  string            `json:"token"`
	}{created.Info, created.Token})
}

// serviceError writes the common lookup outcome: not found or a bad
// token; anything else 503.
func serviceError(w http.ResponseWriter, id string, err error) bool {
	switch {
	case errors.Is(err, service.ErrNotFound):
		writeTunnelNotFound(w, id)
	case errors.Is(err, service.ErrUnauthorized):
		writeUnauthorized(w)
	default:
		writeUnavailable(w, "tunnel lookup")
	}
	return false
}

func (a *API) handleInfo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	info, err := a.tunnels.Info(r.Context(), id, bearer(r.Header))
	if err != nil {
		serviceError(w, id, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (a *API) handleRemove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := a.tunnels.Remove(r.Context(), id, bearer(r.Header)); err != nil {
		serviceError(w, id, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleBind(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	body, ok := payload(w, r)
	if !ok {
		return
	}
	csr, _ := body["csr"].(string)
	if csr == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	info, err := a.tunnels.BindCertificate(r.Context(), id, bearer(r.Header), csr)
	if err != nil {
		var (
			hostname   *service.InvalidHostnameError
			progress   *service.InProgressError
			invalidReq *service.InvalidRequestError
		)
		switch {
		case errors.Is(err, service.ErrNotFound):
			writeTunnelNotFound(w, id)
		case errors.Is(err, service.ErrUnauthorized):
			writeUnauthorized(w)
		case errors.As(err, &hostname):
			writeInvalidHostname(w, hostname.Provided, hostname.Expected)
		case errors.As(err, &progress):
			writeInProgress(w, id)
		case errors.As(err, &invalidReq):
			writeInvalidRequest(w, invalidReq.Message)
		default:
			writeUnavailable(w, "bind certificate")
		}
		return
	}
	writeJSON(w, http.StatusAccepted, info)
}

func (a *API) handleCertificate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	info, err := a.tunnels.Certificate(r.Context(), id, bearer(r.Header))
	if err != nil {
		switch {
		case errors.Is(err, service.ErrNotFound):
			writeTunnelNotFound(w, id)
		case errors.Is(err, service.ErrUnauthorized):
			writeUnauthorized(w)
		case errors.Is(err, service.ErrNoCertificate):
			writeCertificateNotFound(w, id)
		default:
			writeUnavailable(w, "certificate lookup")
		}
		return
	}
	writeJSON(w, http.StatusOK, info)
}
