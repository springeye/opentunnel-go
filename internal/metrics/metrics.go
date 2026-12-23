// Package metrics holds the process-wide atomic event counters the
// admin console's live monitor charts (M7). Counters are only added
// to at existing event points in the bridge, relay and limits paths —
// no locks, no new allocation on the hot path. Snapshots may tear
// between fields by a few events, which is fine for a chart.
package metrics

import "sync/atomic"

// BytesIn counts visitor→bridge bytes carried (the relay's upload
// direction); BytesOut the bridge→visitor direction. Both are added
// as the sockets take the bytes.
var (
	BytesIn  atomic.Int64
	BytesOut atomic.Int64
)

// ConnsOpened counts public connections injected into a tunnel;
// ConnsClosed the ones whose channel ended. Active connections are
// Opened - Closed.
var (
	ConnsOpened atomic.Int64
	ConnsClosed atomic.Int64
)

// Reset counters, named like upstream's metrics
// bridge_resets_total{reason}: a client I/O error on either socket, a
// visitor reset for stalling on backpressure, an idle/half-close
// timeout, and a visitor refused because the tunnel (or bridge) was
// full.
var (
	ResetsClientIO     atomic.Int64
	ResetsVisitorStall atomic.Int64
	ResetsIdle         atomic.Int64
	ResetsBacklog      atomic.Int64
)

// RateLimitedEvents counts denied rate-limit verdicts (create and
// issuance), upstream rate_limited_total.
var RateLimitedEvents atomic.Int64

// Counters is one snapshot of every counter.
type Counters struct {
	BytesIn       int64
	BytesOut      int64
	ConnsOpened   int64
	ConnsClosed   int64
	ResetsIO      int64
	ResetsStall   int64
	ResetsIdle    int64
	ResetsBacklog int64
	RateLimited   int64
}

// Snapshot reads every counter once.
func Snapshot() Counters {
	return Counters{
		BytesIn:       BytesIn.Load(),
		BytesOut:      BytesOut.Load(),
		ConnsOpened:   ConnsOpened.Load(),
		ConnsClosed:   ConnsClosed.Load(),
		ResetsIO:      ResetsClientIO.Load(),
		ResetsStall:   ResetsVisitorStall.Load(),
		ResetsIdle:    ResetsIdle.Load(),
		ResetsBacklog: ResetsBacklog.Load(),
		RateLimited:   RateLimitedEvents.Load(),
	}
}
