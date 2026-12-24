// Streaming records export, the log viewer and the live monitor (M7).
package admin

import (
	"encoding/json"
	"github.com/springeye/opentunnel-go/internal/logging"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/springeye/opentunnel-go/internal/metrics"
)

// handleExport is GET /export: every stored record as JSONL, one
// StoredTunnel per line, byte-identical to what is stored (upstream
// admin export's records shape), as an attachment download.
func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	name := "opentunnel-records-" + time.Now().UTC().Format("20060102") + ".jsonl"
	s.audit(r.Context(), slog.LevelInfo, "export", s.actorName(r), "records", "ok")
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.WriteHeader(http.StatusOK)
	err := s.store.EachRecord(r.Context(), func(record string) error {
		_, werr := w.Write([]byte(record))
		if werr != nil {
			return werr
		}
		_, werr = w.Write([]byte("\n"))
		return werr
	})
	if err != nil {
		// Headers are already sent; the download just ends short.
		slog.Error("admin export failed", "err", err)
	}
}

// handleLogs is GET /logs: the latest remembered records, optionally
// filtered by minimum level (?level=debug|info|warn|error).
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	level := r.URL.Query().Get("level")
	entries := s.filteredLogs(level)
	s.render(w, http.StatusOK, "logs.html", map[string]any{
		"Layout":  s.baseFor(r, "Logs", "/logs"),
		"Entries": entries,
		"Level":   level,
		"Levels":  []string{"", "debug", "info", "warn", "error"},
	})
}

// handleLogsTail is GET /logs/tail?after=<seq>&level=: the entries
// newer than after, for the viewer's polling.
func (s *Server) handleLogsTail(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	entries := s.filteredLogs(r.URL.Query().Get("level"))
	out := make([]logging.Entry, 0, len(entries))
	for _, e := range entries {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"entries": out})
}

// filteredLogs reads the ring (all entries when no ring is wired)
// and applies the viewer's minimum level.
func (s *Server) filteredLogs(level string) []logging.Entry {
	if s.ring == nil {
		return nil
	}
	all := s.ring.All()
	if level == "" {
		return all
	}
	min := levelOrder(level)
	if min == 0 {
		return all
	}
	var out []logging.Entry
	for _, e := range all {
		if levelOrder(e.Level) >= min {
			out = append(out, e)
		}
	}
	return out
}

// levelOrder maps a level name to its slog number (for the viewer's
// filtering; unknown means "keep everything").
func levelOrder(name string) int {
	switch name {
	case "DEBUG", "debug":
		return 4
	case "INFO", "info":
		return 8
	case "WARN", "WARNING", "warn", "warning":
		return 12
	case "ERROR", "error":
		return 16
	default:
		return 0
	}
}

// liveStats is GET /live/stats' JSON shape.
type liveStats struct {
	TunnelsOnline     int        `json:"tunnels_online"`
	Bridges           int        `json:"bridges"`
	Connections       conns      `json:"connections"`
	Bytes             bytesStats `json:"bytes"`
	Resets            resets     `json:"resets"`
	RateLimitedEvents int64      `json:"rate_limited_events"`
	Jobs              jobsStats  `json:"jobs"`
}

type conns struct {
	Active      int64 `json:"active"`
	TotalOpened int64 `json:"total_opened"`
	TotalClosed int64 `json:"total_closed"`
}

type bytesStats struct {
	In  int64 `json:"in"`
	Out int64 `json:"out"`
}

type resets struct {
	ClientIO     int64 `json:"client_io"`
	VisitorStall int64 `json:"visitor_stall"`
	Idle         int64 `json:"idle"`
	Backlog      int64 `json:"backlog"`
}

type jobsStats struct {
	Pending int64 `json:"pending"`
	Done    int64 `json:"done"`
	Failed  int64 `json:"failed"`
}

// handleLive is GET /live: the monitor page (the chart is the page's
// JS polling /live/stats every second).
func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "live.html", map[string]any{
		"Layout": s.baseFor(r, "Live", "/live"),
	})
}

// handleLiveStats is GET /live/stats: one snapshot. Tunnels online
// counts live tunnels with an attached bridge; jobs come from the
// jobs table; the rest from the process counters.
func (s *Server) handleLiveStats(w http.ResponseWriter, r *http.Request) {
	stats := liveStats{}
	m := metrics.Snapshot()
	stats.Bridges = 0
	if s.bridges != nil {
		stats.Bridges = s.bridges.AttachedSessions()
		ids, err := s.store.LiveTunnelIDs(r.Context())
		if err == nil {
			for _, id := range ids {
				if s.bridges.HasAttached(id) {
					stats.TunnelsOnline++
				}
			}
		}
	}
	stats.Connections = conns{
		Active:      m.ConnsOpened - m.ConnsClosed,
		TotalOpened: m.ConnsOpened,
		TotalClosed: m.ConnsClosed,
	}
	stats.Bytes = bytesStats{In: m.BytesIn, Out: m.BytesOut}
	stats.Resets = resets{
		ClientIO:     m.ResetsIO,
		VisitorStall: m.ResetsStall,
		Idle:         m.ResetsIdle,
		Backlog:      m.ResetsBacklog,
	}
	stats.RateLimitedEvents = m.RateLimited
	stats.Jobs.Pending, stats.Jobs.Done, stats.Jobs.Failed, _, _ = s.store.JobStatusCounts(r.Context())
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}
