// The post-restart status page (M9, M10): while the setup marker is
// set, /setup/status is public and reports the API domain
// certificate's issuance state; /setup/status/json serves the same
// state as JSON for the apply page's polling. Terminal states are
// decided from server data only — the stored server certificate makes
// "ready", a gave-up server job makes "failed", anything else still
// in flight is "issuing". The marker stays set until the operator
// signs in to the console (auth clears it), so the public page keeps
// working through the whole wait; once retired, the JSON and logs
// endpoints 404 like the rest of /setup, while the page itself keeps
// serving the completion state as long as the certificate is ready.
package admin

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/springeye/opentunnel-go/internal/logging"
)

// setupMarkerKey gates the public status page; the marker is set when
// the wizard applies and cleared when the operator signs in.
const (
	setupMarkerKey   = "setup_wizard_status"
	setupMarkerValue = "pending"
)

// setupPhase is one JSON status snapshot for the apply page's poller.
// Everything the front end needs to tell the terminal states apart is
// server-computed; it never infers a state from a missing response.
type setupPhase struct {
	Phase       string `json:"phase"`                    // restarting | issuing | failed | ready
	Expiry      string `json:"expiry,omitempty"`         // ready: the expiry timestamp
	Attempts    int    `json:"attempts,omitempty"`       // issuing/failed: failed attempts so far
	LastError   string `json:"last_error,omitempty"`     // issuing/failed: the recorded cause
	NextRetryAt int64  `json:"next_retry_at,omitempty"`  // issuing: Unix ms of the pending job's run-at
	Pending     int64  `json:"pending"`                  // issuing: pending issuance jobs
	Failed      int64  `json:"failed"`                   // issuing: permanently failed jobs
	Directory   string `json:"directory,omitempty"`      // staging | production (issuer=acme only)
}

// acmeDirectory names the ACME directory the server is configured
// against: empty without ACME, "staging" for any staging URL,
// "production" otherwise.
func (s *Server) acmeDirectory() string {
	if s.issuer != "acme" {
		return ""
	}
	if strings.Contains(strings.ToLower(s.acmeURL), "staging") {
		return "staging"
	}
	return "production"
}

// setupPhaseFor computes the current phase. The marker (set/cleared)
// is the caller's concern. The order matters: a stored certificate
// wins even while another job lingers, then a gave-up server job is
// the terminal failure, and only what remains is still issuing.
func (s *Server) setupPhase(r *http.Request) setupPhase {
	phase := setupPhase{Phase: "issuing", Directory: s.acmeDirectory()}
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
	if cert != nil && cert.Certificate != "" {
		phase.Phase = "ready"
		phase.Expiry = fmtTime(cert.Expiry)
		return phase
	}
	job, err := s.store.LatestServerJob(r.Context())
	if err != nil {
		phase.Phase = "restarting"
		return phase
	}
	if job != nil && job.Status == "failed" {
		// The issuance gave up (permanent, or the retry window ran
		// out): a terminal failure, not an ongoing one.
		phase.Phase = "failed"
		phase.Attempts = job.Attempts
		phase.LastError = job.LastError
		return phase
	}
	phase.Pending, _, phase.Failed, _, _ = s.store.JobStatusCounts(r.Context())
	if job != nil && job.Status == "pending" {
		phase.Attempts = job.Attempts
		phase.LastError = job.LastError
		phase.NextRetryAt = job.RunAtMS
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
		// The wizard run is over (the operator signed in): once the
		// API-domain certificate is ready the completion page stays up
		// so a manual reload lands somewhere useful. Without a ready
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
		"Layout":    s.base(r, s.tr(r, "setup_status_h"), "/setup/status"),
		"Phase":     phase.Phase,
		"Expiry":    phase.Expiry,
		"Pending":   phase.Pending,
		"LastError": phase.LastError,
		"Staging":   phase.Directory == "staging",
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
