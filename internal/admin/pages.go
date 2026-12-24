// The console's pages: dashboard, tunnel detail and operations,
// create-with-one-time-token, and the jobs view (M7).
package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/springeye/opentunnel-go/internal/metrics"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/tunnel"
)

// certBadge is one tunnel's certificate state as the dashboard shows
// it: a state name plus, for ready certificates, the expiry.
type certBadge struct {
	State  string
	Expiry string
}

func badgeFor(rec *tunnel.StoredTunnel) certBadge {
	b := certBadge{State: "-"}
	if rec.Renewal != nil {
		b.State = "renewing"
	}
	if rec.Certificate != nil {
		switch rec.Certificate.State.Type {
		case tunnel.CertStateChallenge:
			b.State = "challenge"
		case tunnel.CertStateIssuing:
			if rec.Renewal == nil {
				b.State = "issuing"
			}
		case tunnel.CertStateReady:
			b.State = "ready"
			b.Expiry = fmtTime(rec.Certificate.State.Expiry)
		case tunnel.CertStateFailed:
			b.State = "failed"
		}
	}
	return b
}

// dashboardRow is one table row of the dashboard.
type dashboardRow struct {
	ID        string
	Hostname  string
	State     string
	Badge     certBadge
	Online    bool
	Claims    int
	CreatedAt string
	LastSeen  string
}

// handleDashboard is GET /: the tunnel table and the top cards.
func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	records, err := s.store.LiveTunnelRecords(r.Context())
	if err != nil {
		http.Error(w, "listing tunnels failed", http.StatusInternalServerError)
		return
	}
	var rows []dashboardRow
	online := 0
	for _, rec := range records {
		row := dashboardRow{
			ID:        rec.ID,
			Hostname:  rec.Hostname,
			State:     string(rec.State),
			Badge:     badgeFor(rec),
			CreatedAt: fmtTime(rec.CreatedAt),
			LastSeen:  fmtTime(rec.LastConnectedAt),
		}
		if s.bridges != nil {
			row.Online = s.bridges.HasAttached(rec.ID)
			_, _, row.Claims = s.bridges.Inspect(rec.ID)
		}
		if row.Online {
			online++
		}
		rows = append(rows, row)
	}
	pending, _, _, _, countErr := s.store.JobStatusCounts(r.Context())
	if countErr != nil {
		pending = -1
	}
	m := metrics.Snapshot()

	s.render(w, http.StatusOK, "dashboard.html", map[string]any{
		"Layout":      s.baseFor(r, s.tr(r, "title_dashboard"), "/"),
		"Rows":        rows,
		"Online":      online,
		"Active":      m.ConnsOpened - m.ConnsClosed,
		"Pending":     pending,
		"RateLimited": m.RateLimited,
	})
}

// bridgeSession is one attached bridge on the detail page.
type bridgeSession struct {
	ID       string
	Routes   string
	Conns    int
	LastSeen string
	Attached bool
}

// bridgeConn is one carried connection on the detail page.
type bridgeConn struct {
	Conn uint32
	Peer string
	In   string
	Out  string
}

// tunnelView is the detail page's model.
type tunnelView struct {
	ID            string
	Hostname      string
	State         string
	CreatedAt     string
	LastSeen      string
	DeletedAt     string
	CertID        string
	CertState     string
	CertExpiry    string
	CertFailed    string
	ChainSummary  string
	Identifiers   []string
	Sessions      []bridgeSession
	Conns         []bridgeConn
	Claims        int
	Raw           string
	Online        bool
	RenewDisabled bool
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.2f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.2f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// loadTunnelView reads the record and its live state, or nil when the
// tunnel does not exist (deleted tunnels still show, greyed).
func (s *Server) loadTunnelView(r *http.Request, id string) (*tunnelView, error) {
	loaded, found, err := s.store.LoadTunnel(r.Context(), id)
	if err != nil || !found {
		return nil, err
	}
	rec := loaded.Record
	view := &tunnelView{
		ID:          rec.ID,
		Hostname:    rec.Hostname,
		State:       string(rec.State),
		CreatedAt:   fmtTime(rec.CreatedAt),
		LastSeen:    fmtTime(rec.LastConnectedAt),
		DeletedAt:   rec.DeletedAt,
		Identifiers: rec.Identifiers(),
	}
	if rec.Certificate != nil {
		view.CertID = rec.Certificate.ID
		st := rec.Certificate.State
		view.CertState = st.Type
		if st.Type == tunnel.CertStateReady {
			view.CertExpiry = fmtTime(st.Expiry)
			view.ChainSummary = chainSummary(st.Certificate + st.Chain)
		}
		if st.Type == tunnel.CertStateFailed {
			view.CertFailed = st.Reason
		}
	}
	if rec.Renewal != nil {
		view.CertState = "renewing"
		view.RenewDisabled = true
	}
	if b, err := tunnel.MarshalRecord(rec); err == nil {
		view.Raw = string(b)
	}
	if s.bridges != nil {
		view.Online = s.bridges.HasAttached(rec.ID)
		sessions, conns, claims := s.bridges.Inspect(rec.ID)
		view.Claims = claims
		for _, sess := range sessions {
			view.Sessions = append(view.Sessions, bridgeSession{
				ID:       sess.ID,
				Routes:   strings.Join(sess.Routes, ", "),
				Conns:    sess.Conns,
				LastSeen: fmtMS(sess.LastSeenMS),
				Attached: sess.Attached,
			})
		}
		for _, c := range conns {
			view.Conns = append(view.Conns, bridgeConn{
				Conn: c.Conn, Peer: c.Peer,
				In:  formatBytes(c.In),
				Out: formatBytes(c.Out),
			})
		}
	}
	return view, nil
}

// chainSummary is the ready certificate's one-line description: the
// leaf's SHA-256 fingerprint (8 bytes) and the chain's PEM block
// count.
func chainSummary(chainPEM string) string {
	var count int
	var leaf []byte
	rest := []byte(chainPEM)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if count == 0 {
			leaf = block.Bytes
		}
		count++
	}
	if len(leaf) == 0 {
		return fmt.Sprintf("%d certificate(s)", count)
	}
	sum := sha256.Sum256(leaf)
	return fmt.Sprintf("%d certificate(s); leaf sha256 %s", count, hex.EncodeToString(sum[:8]))
}

// handleTunnelDetail is GET /tunnel/{id}.
func (s *Server) handleTunnelDetail(w http.ResponseWriter, r *http.Request) {
	view, err := s.loadTunnelView(r, r.PathValue("id"))
	if err != nil || view == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	s.render(w, http.StatusOK, "tunnel.html", map[string]any{
		"Layout": s.baseFor(r, s.tr(r, "tunnel_title", view.ID), "/tunnel/"+view.ID),
		"T":      view,
		"CSRF":   s.session(r).csrf,
	})
}

// handleTunnelNew is GET /tunnels/new: the create form. The server
// always generates the hostname; there is nothing else to submit.
func (s *Server) handleTunnelNew(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "tunnel_new.html", map[string]any{
		"Layout": s.baseFor(r, s.tr(r, "new_tunnel_title"), "/tunnels/new"),
		"CSRF":   s.session(r).csrf,
		"Domain": s.domain,
	})
}

// handleTunnelCreate is POST /tunnels/new: the same logic as the
// API's POST /api/tunnel, then the one-time token page.
func (s *Server) handleTunnelCreate(w http.ResponseWriter, r *http.Request) {
	created, err := s.tunnels.Create(r.Context())
	if err != nil {
		message := s.tr(r, "err_create_failed")
		var unavailable *service.HostnameUnavailableError
		if errors.As(err, &unavailable) {
			message = s.tr(r, "err_hostname_taken")
		}
		s.render(w, http.StatusInternalServerError, "tunnel_new.html", map[string]any{
			"Layout": s.baseFor(r, s.tr(r, "new_tunnel_title"), "/tunnels/new"),
			"CSRF":   s.session(r).csrf,
			"Domain": s.domain,
			"Error":  message,
		})
		return
	}
	s.audit(r.Context(), slog.LevelInfo, "tunnel create", s.actorName(r), created.Info.ID, "ok")
	s.render(w, http.StatusOK, "tunnel_token.html", map[string]any{
		"Layout": s.baseFor(r, s.tr(r, "token_title"), "/tunnel/"+created.Info.ID),
		"ID":     created.Info.ID,
		"Token":  created.Token,
		"Host":   created.Info.Hostname,
	})
}

// handleTunnelDeleteConfirm is GET /tunnel/{id}/delete: the second
// confirmation before the tunnel is soft-deleted.
func (s *Server) handleTunnelDeleteConfirm(w http.ResponseWriter, r *http.Request) {
	view, err := s.loadTunnelView(r, r.PathValue("id"))
	if err != nil || view == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	s.render(w, http.StatusOK, "tunnel_delete.html", map[string]any{
		"Layout": s.baseFor(r, s.tr(r, "delete_confirm_title", view.ID), "/tunnel/"+view.ID),
		"T":      view,
		"CSRF":   s.session(r).csrf,
	})
}

// handleTunnelDelete is POST /tunnel/{id}/delete: service.Remove's
// semantics without the bearer token (the console session already
// authenticated the operator): soft-delete and close the bridges.
func (s *Server) handleTunnelDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.tunnels.RemoveAdmin(r.Context(), id); err != nil {
		if errors.Is(err, service.ErrNotFound) {
			s.audit(r.Context(), slog.LevelInfo, "tunnel delete", s.actorName(r), id, "not found")
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		s.audit(r.Context(), slog.LevelWarn, "tunnel delete", s.actorName(r), id, "failed", "err", err)
		http.Error(w, "delete failed", http.StatusInternalServerError)
		return
	}
	s.audit(r.Context(), slog.LevelInfo, "tunnel delete", s.actorName(r), id, "ok")
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// handleTunnelRenew is POST /tunnel/{id}/renew: force one renewal of
// the stored CSR now (local: re-sign in-process; ACME: a renew job).
func (s *Server) handleTunnelRenew(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.tunnels.StartRenewalFor(r.Context(), id); err != nil {
		slog.Warn("admin renewal failed", "tunnel", id, "err", err)
		s.audit(r.Context(), slog.LevelWarn, "tunnel renew", s.actorName(r), id, "failed", "err", err)
		http.Redirect(w, r, "/tunnel/"+id, http.StatusSeeOther)
		return
	}
	s.audit(r.Context(), slog.LevelInfo, "tunnel renew", s.actorName(r), id, "ok")
	http.Redirect(w, r, "/tunnel/"+id, http.StatusSeeOther)
}

// handleJobsRows is GET /jobs/rows: just the jobs table's tbody (the
// page's auto-refresh poller swaps it in; server-rendered so the
// polling keeps the viewer's language).
func (s *Server) handleJobsRows(w http.ResponseWriter, r *http.Request) {
	rows, counts, err := s.jobsView(r)
	if err != nil {
		http.Error(w, "listing jobs failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	s.render(w, http.StatusOK, "jobs_rows.html", map[string]any{
		"Layout": s.baseFor(r, s.tr(r, "title_jobs"), "/jobs"),
		"Rows":   rows,
		"Active": counts.pending > 0,
	})
}

// jobsRow is one row of the jobs page.
type jobsRow struct {
	CertificateID string
	TunnelID      string
	Kind          string
	Status        string
	Attempts      int
	RunAt         string
	Lease         string
	LastError     string
	CreatedAt     string
}

// jobsCounts is the jobs page's summary numbers.
type jobsCounts struct {
	pending, done, failed, abandoned, limit int64
}

// jobsView loads the jobs table's rows and the status counts.
func (s *Server) jobsView(r *http.Request) ([]jobsRow, jobsCounts, error) {
	rowsData, err := s.store.AllJobs(r.Context(), 200)
	if err != nil {
		return nil, jobsCounts{}, err
	}
	var rows []jobsRow
	for _, j := range rowsData {
		lease := "-"
		if j.LeaseOwner != "" {
			lease = j.LeaseOwner + " until " + fmtMS(j.LeaseUntilMS)
		}
		rows = append(rows, jobsRow{
			CertificateID: j.CertificateID,
			TunnelID:      j.TunnelID,
			Kind:          string(j.Kind),
			Status:        j.Status,
			Attempts:      j.Attempts,
			RunAt:         fmtMS(j.RunAtMS),
			Lease:         lease,
			LastError:     j.LastError,
			CreatedAt:     fmtMS(j.CreatedAtMS),
		})
	}
	pending, done, failed, abandoned, _ := s.store.JobStatusCounts(r.Context())
	var limit int64
	if s.limits != nil {
		limit = s.limits.BacklogLimit()
	}
	return rows, jobsCounts{pending, done, failed, abandoned, limit}, nil
}

// handleJobs is GET /jobs: the durable issuance jobs and the pending
// count against ISSUANCE_BACKLOG_LIMIT.
func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	rows, counts, err := s.jobsView(r)
	if err != nil {
		http.Error(w, "listing jobs failed", http.StatusInternalServerError)
		return
	}
	s.render(w, http.StatusOK, "jobs.html", map[string]any{
		"Layout":     s.baseFor(r, s.tr(r, "title_jobs"), "/jobs"),
		"Rows":       rows,
		"Active":     counts.pending > 0,
		"Pending":    counts.pending,
		"Done":       counts.done,
		"Failed":     counts.failed,
		"Abandoned":  counts.abandoned,
		"Limit":      counts.limit,
		"LimitOff":   counts.limit == 0,
		"Backlogged": counts.pending > counts.limit && counts.limit > 0,
	})
}
