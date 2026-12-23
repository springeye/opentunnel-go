// Package httpapi serves the HTTP API. M0 only exposes /health;
// further endpoints arrive with later milestones.
package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/springeye/opentunnel-go/internal/store"
)

// API holds dependencies for the HTTP handlers.
type API struct {
	store *store.Store
}

// New creates the API backed by the given store.
func New(st *store.Store) *API {
	return &API{store: st}
}

// Handler returns the root http.Handler with all routes registered.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", a.handleHealth)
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
