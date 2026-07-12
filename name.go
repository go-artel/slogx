package slogx

import (
	"context"
	"log/slog"
)

// nameKey is the attribute key Named stamps records with.
const nameKey = "logger"

// Named returns a logger that stamps every record with a "logger" attribute
// carrying name. Nesting chains the segments with a dot — Named(Named(log,
// "gateway"), "isapi") emits logger=gateway.isapi — so a subsystem extends
// its parent's name instead of shadowing it. Chaining sees through decorators
// that expose the wrapped handler via an Unwrap() slog.Handler method (like
// the one NewHandler returns); an opaque decorator hides the parent name, in
// which case the outer name alone is stamped — never a duplicate key. A record
// already carrying a "logger" attribute — from an outer Named logger or an
// explicit call-site attr — is passed through unstamped, so the outermost
// name wins. An empty name returns base unchanged; a nil base yields a logger
// that discards.
//
// Call Named before WithGroup: like context attributes, the logger
// attribute is appended at Handle time and nests inside an open group.
func Named(base *slog.Logger, name string) *slog.Logger {
	if base == nil {
		return slog.New(slog.DiscardHandler)
	}

	if name == "" {
		return base
	}

	h := base.Handler()
	if nh, ok := h.(*nameHandler); ok {
		// Extend the outermost stamp in place instead of stacking a second one.
		return slog.New(&nameHandler{next: nh.next, name: nh.name + "." + name})
	}

	if parent := findName(h); parent != "" {
		name = parent + "." + name
	}

	return slog.New(&nameHandler{next: h, name: name})
}

// findName walks the decorator chain via Unwrap and returns the accumulated
// component name, or "" when no nameHandler is reachable.
func findName(h slog.Handler) string {
	for {
		if nh, ok := h.(*nameHandler); ok {
			return nh.name
		}

		u, ok := h.(interface{ Unwrap() slog.Handler })
		if !ok {
			return ""
		}

		next := u.Unwrap()
		if next == nil || next == h {
			return ""
		}

		h = next
	}
}

var _ slog.Handler = (*nameHandler)(nil)

// nameHandler stamps the accumulated logger name onto every record. It
// wraps the underlying handler so Named can read the current name back and
// extend it.
type nameHandler struct {
	next slog.Handler
	name string
}

func (h *nameHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *nameHandler) Handle(ctx context.Context, rec slog.Record) error {
	// A record already stamped — by an outer Named logger the chain walk could
	// not see, or by an explicit call-site attr — passes through unchanged, so
	// the outermost name wins instead of duplicating the key.
	stamped := false
	rec.Attrs(func(a slog.Attr) bool {
		stamped = a.Key == nameKey
		return !stamped
	})
	if stamped {
		return h.next.Handle(ctx, rec)
	}

	rec = rec.Clone()
	rec.AddAttrs(slog.String(nameKey, h.name))

	return h.next.Handle(ctx, rec)
}

func (h *nameHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &nameHandler{next: h.next.WithAttrs(attrs), name: h.name}
}

func (h *nameHandler) WithGroup(name string) slog.Handler {
	return &nameHandler{next: h.next.WithGroup(name), name: h.name}
}

// Unwrap returns the wrapped handler, letting decorator-aware lookups see through it
// to a context-aware *Handler underneath.
func (h *nameHandler) Unwrap() slog.Handler {
	return h.next
}
