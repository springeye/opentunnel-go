// The post-restart status page (M9, M10): while the setup marker is
// set, /setup/status is public and reports the API domain
// certificate's issuance state; /setup/status/json serves the same
// state as JSON for the apply page's polling. The new process clears
// the marker once the certificate is ready (or the operator signs
// in), and the pages then 404 like the rest of /setup.
package admin

import (
	"encoding/json"
	"net/http"
	"strings"
)

// setupMarkerKey gates the public status page; the marker is set when
// the wizard applies and cleared when the certificate is ready or the
// operator signs in.
const (
	setupMarkerKey   = "setup_wizard_status"
	setupMarkerValue = "pending"
)

// setupPhase is one JSON status snapshot for the apply page's poller.
type setupPhase struct {
	Phase   string `json:"phase"`            // restarting | issuing | ready
	Expiry  string `json:"expiry,omitempty"` // ready: the expiry timestamp
	Pending int64  `json:"pending"`          // issuing: pending issuance jobs
}

// setupPhaseFor computes the current phase. The marker (set/cleared)
// is the caller's concern.
func (s *Server) setupPhase(r *http.Request) setupPhase {
	phase := setupPhase{Phase: "issuing"}
	users, err := s.store.CountUsers(r.Context())
	if err != nil || users == 0 {
		// The restart has not finished bringing the console back up.
		phase.Phase = "restarting"
		return phase
	}
	cert, err := s.store.ServerCertificate(r.Context(), strings.ToLower(s.domain))
	if err != nil {
		phase.Phase = "restarting"
		return phase
	}
	switch {
	case cert != nil && cert.Certificate != "":
		phase.Phase = "ready"
		phase.Expiry = fmtTime(cert.Expiry)
	default:
		phase.Pending, _, _, _, _ = s.store.JobStatusCounts(r.Context())
	}
	return phase
}

// handleSetupStatus is GET /setup/status, public while the marker is
// set.
func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	marker, found, err := s.store.GetMeta(r.Context(), setupMarkerKey)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !found || marker != setupMarkerValue {
		// No pending wizard run (or already finished): like /setup, 404.
		http.NotFound(w, r)
		return
	}
	phase := s.setupPhase(r)
	s.render(w, http.StatusOK, "setup_status.html", map[string]any{
		"Layout":  s.base(r, s.tr(r, "setup_status_h"), "/setup/status"),
		"Phase":   phase.Phase,
		"Expiry":  phase.Expiry,
		"Pending": phase.Pending,
	})
}

// handleSetupStatusJSON is GET /setup/status/json, the same marker
// gate and state as the page, for the apply page's 2s poller.
func (s *Server) handleSetupStatusJSON(w http.ResponseWriter, r *http.Request) {
	marker, found, err := s.store.GetMeta(r.Context(), setupMarkerKey)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !found || marker != setupMarkerValue {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.setupPhase(r))
}

// clearSetupMarker retires the public status page after a successful
// sign-in: the operator is back in control.
func (s *Server) clearSetupMarker(r *http.Request) {
	_ = s.store.SetMeta(r.Context(), setupMarkerKey, "done")
}
