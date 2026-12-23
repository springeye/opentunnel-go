// Package logging builds the process-wide slog logger according to the
// configured level and format.
package logging

import (
	"log/slog"
	"os"
	"strings"
)

// New creates a slog.Logger writing to stderr with the given level
// (debug|info|warn|error) and format (json|text). Unknown values fall
// back to info/json.
func New(level, format string) *slog.Logger {
	lvl := parseLevel(level)
	opts := &slog.HandlerOptions{Level: lvl}
	var h slog.Handler
	if strings.EqualFold(format, "text") {
		h = slog.NewTextHandler(os.Stderr, opts)
	} else {
		h = slog.NewJSONHandler(os.Stderr, opts)
	}
	return slog.New(h)
}

// ParseLevel maps a level name (debug|info|warn|error) to slog,
// defaulting to info (the ring's level parsing shares this).
func ParseLevel(s string) slog.Level { return parseLevel(s) }

// NewWithRing builds the stderr logger with the ring as a bypass
// subscriber; a nil ring behaves like New.
func NewWithRing(level, format string, ring *Ring) *slog.Logger {
	if ring == nil {
		return New(level, format)
	}
	lvl := parseLevel(level)
	opts := &slog.HandlerOptions{Level: lvl}
	var h slog.Handler
	if strings.EqualFold(format, "text") {
		h = slog.NewTextHandler(os.Stderr, opts)
	} else {
		h = slog.NewJSONHandler(os.Stderr, opts)
	}
	return slog.New(ring.Fanout(h))
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
