// In-memory ring buffer log handler: the admin console's log viewer
// subscribes to records as a bypass alongside the stderr handler —
// LOG_FORMAT and LOG_LEVEL behave exactly as before; the ring only
// remembers up to `limit` entries at or above its own level (M7).
package logging

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Entry is one remembered log record, as the log viewer renders it.
type Entry struct {
	Seq   int64  `json:"seq"`
	Time  string `json:"time"`
	Level string `json:"level"`
	Msg   string `json:"msg"`
	Attrs string `json:"attrs,omitempty"`
}

// Ring is the bounded in-memory log buffer.
type Ring struct {
	mu      sync.Mutex
	entries []Entry
	limit   int
	min     slog.Level
	seq     atomic.Int64
}

// NewRing builds a ring holding up to limit entries at or above the
// named level (debug|info|warn|error; unknown falls back to info).
func NewRing(limit int, level string) *Ring {
	if limit < 1 {
		limit = 1
	}
	return &Ring{limit: limit, min: ParseLevel(level)}
}

// Tail lists entries with seq greater than after, oldest first
// (the viewer's incremental fetch).
func (r *Ring) Tail(after int64) []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Entry
	for _, e := range r.entries {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return out
}

// All lists every remembered entry, oldest first.
func (r *Ring) All() []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Entry(nil), r.entries...)
}

func (r *Ring) record(e Entry) {
	r.mu.Lock()
	// Assign the seq while holding the lock so slice order and seq
	// order can never disagree (Tail's incremental fetch relies on
	// it).
	e.Seq = r.seq.Add(1)
	defer r.mu.Unlock()
	r.entries = append(r.entries, e)
	if len(r.entries) > r.limit {
		// Drop the oldest; the excess is small and bounded.
		excess := len(r.entries) - r.limit
		if excess > r.limit/10 {
			r.entries = append([]Entry(nil), r.entries[excess:]...)
		} else {
			r.entries = r.entries[excess:]
		}
	}
}

// ringHandler records into the ring and forwards everything to next.
type ringHandler struct {
	ring *Ring
	next slog.Handler
}

// Fanout wraps next so every record also lands in the ring.
func (r *Ring) Fanout(next slog.Handler) slog.Handler {
	return &ringHandler{ring: r, next: next}
}

func (h *ringHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.next.Enabled(ctx, l)
}

func (h *ringHandler) Handle(ctx context.Context, rec slog.Record) error {
	if rec.Level >= h.ring.min {
		var b strings.Builder
		rec.Attrs(func(a slog.Attr) bool {
			if b.Len() > 0 {
				b.WriteString(" ")
			}
			b.WriteString(a.Key)
			b.WriteString("=")
			b.WriteString(a.Value.String())
			return true
		})
		h.ring.record(Entry{
			Time:  rec.Time.Format(time.RFC3339Nano),
			Level: rec.Level.String(),
			Msg:   rec.Message,
			Attrs: b.String(),
		})
	}
	return h.next.Handle(ctx, rec)
}

func (h *ringHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &ringHandler{ring: h.ring, next: h.next.WithAttrs(attrs)}
}

func (h *ringHandler) WithGroup(name string) slog.Handler {
	return &ringHandler{ring: h.ring, next: h.next.WithGroup(name)}
}
