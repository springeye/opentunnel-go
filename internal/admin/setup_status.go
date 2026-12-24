// The post-restart status page (M9): while the setup marker is set,
// /setup/status is public and reports the API domain certificate's
// issuance state. The new process clears the marker once the
// certificate is ready (or the operator signs in), and the page then
// 404s like the rest of /setup.
package admin

import (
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
	users, err := s.store.CountUsers(r.Context())
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	state := map[string]any{
		"Layout": layout{Title: "Setup status", Path: "/setup/status"},
	}
	if users == 0 {
		state["Phase"] = "restarting"
		s.render(w, http.StatusOK, "setup_status.html", state)
		return
	}
	cert, err := s.store.ServerCertificate(r.Context(), strings.ToLower(s.domain))
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	switch {
	case cert != nil && cert.Certificate != "":
		state["Phase"] = "ready"
		state["Expiry"] = fmtTime(cert.Expiry)
	case cert != nil && cert.CSR != "":
		state["Phase"] = "issuing"
		state["Pending"], _, _, _, _ = s.store.JobStatusCounts(r.Context())
	default:
		state["Phase"] = "issuing"
		state["Pending"], _, _, _, _ = s.store.JobStatusCounts(r.Context())
	}
	s.render(w, http.StatusOK, "setup_status.html", state)
}

// clearSetupMarker retires the public status page after a successful
// sign-in: the operator is back in control.
func (s *Server) clearSetupMarker(r *http.Request) {
	_ = s.store.SetMeta(r.Context(), setupMarkerKey, "done")
}
