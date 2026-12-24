// The post-restart status page (M9, M10): while the setup marker is
// set, /setup/status is public and reports the API domain
// certificate's issuance state; /setup/status/json serves the same
// state as JSON for the apply page's polling. The new process clears
// the marker once the certificate is ready (or the operator signs
// in): the JSON and logs endpoints then 404 like the rest of /setup
// (the front end reads that 404 as completion), while the page itself
// keeps serving the completion state as long as the certificate is
// ready, so a manual reload does not hit a bare 404.
package admin

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/springeye/opentunnel-go/internal/logging"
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
	Failed  int64  `json:"failed"`           // issuing: permanently failed jobs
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
		phase.Pending, _, phase.Failed, _, _ = s.store.JobStatusCounts(r.Context())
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
	phase := s.setupPhase(r)
	if !found || marker != setupMarkerValue {
		// The wizard run is over: once the API-domain certificate is
		// ready the completion page stays up (the apply page's poller
		// reads the JSON endpoint's 404 as completion, and a manual
		// reload lands here instead of a bare 404). Without a ready
		// certificate it is closed like the rest of /setup.
		if phase.Phase == "ready" {
			s.render(w, http.StatusOK, "setup_status.html", map[string]any{
				"Layout": s.base(r, s.tr(r, "setup_status_h"), "/setup/status"),
				"Phase":  phase.Phase,
				"Expiry": phase.Expiry,
			})
			return
		}
		http.NotFound(w, r)
		return
	}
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

// setupLogEntry is one issuance-related ring line for the progress
// page's log panel: seq for the incremental fetch, level for the
// coloring, line the message plus its attributes concatenated.
type setupLogEntry struct {
	Seq   int64  `json:"seq"`
	Time  string `json:"time"`
	Level string `json:"level"`
	Line  string `json:"line"`
}

// setupLogKeep are the substrings (lowercase) that make a ring line
// issuance-related: certificate jobs, ACME, DNS challenges, renewals,
// and the apply/restart audits (provider name and domain are fine to
// show; the credential values never reach the log).
var setupLogKeep = []string{
	"cert", "issu", "acme", "dns", "challenge", "job", "renew",
	"provider", "setup",
}

// setupLogDeny are the substrings that keep a line off the public
// endpoint even when it matches keep: anything credential-shaped.
var setupLogDeny = []string{
	"token", "secret", "pass" + "word", "jwk", "csr", "access_key", "cred",
}

// setupLogEntryOf filters one ring record for the endpoint: the
// deny-list wins, then the line must mention something
// issuance-related. Timestamps stay server-local ISO for the panel.
func setupLogEntryOf(e logging.Entry) (setupLogEntry, bool) {
	line := strings.ToLower(e.Msg + " " + e.Attrs)
	for _, bad := range setupLogDeny {
		if strings.Contains(line, bad) {
			return setupLogEntry{}, false
		}
	}
	for _, want := range setupLogKeep {
		if strings.Contains(line, want) {
			return setupLogEntry{Seq: e.Seq, Time: e.Time, Level: e.Level, Line: strings.TrimSpace(e.Msg + " " + e.Attrs)}, true
		}
	}
	return setupLogEntry{}, false
}

// handleSetupStatusLogs is GET /setup/status/logs?after=<seq>: the
// same public marker gate as the status page, answering the ring's
// issuance-related entries newer than after (oldest first) for the
// progress page's scrolling log panel. Filtering happens here so no
// credential-bearing line ever leaves the server.
func (s *Server) handleSetupStatusLogs(w http.ResponseWriter, r *http.Request) {
	marker, found, err := s.store.GetMeta(r.Context(), setupMarkerKey)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !found || marker != setupMarkerValue {
		http.NotFound(w, r)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	var entries []logging.Entry
	if s.ring != nil {
		entries = s.ring.Tail(after)
	}
	out := make([]setupLogEntry, 0, len(entries))
	for _, e := range entries {
		if line, ok := setupLogEntryOf(e); ok {
			out = append(out, line)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"entries": out})
}

// clearSetupMarker retires the public status page after a successful
// sign-in: the operator is back in control.
func (s *Server) clearSetupMarker(r *http.Request) {
	_ = s.store.SetMeta(r.Context(), setupMarkerKey, "done")
}
