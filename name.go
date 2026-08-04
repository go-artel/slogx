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
// already carrying a "logger" attribute — from an outer Named logger, an
// explicit call-site attr, or one bound via Logger.With — is passed through
// unstamped, so the explicit or outermost name wins. An empty name returns
// base unchanged; a nil base yields a logger that discards.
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
		return slog.New(&nameHandler{next: nh.next, name: nh.name + "." + name, stamped: nh.stamped})
	}

	if parent := findName(h); parent != "" {
		name = parent + "." + name
	}

	return slog.New(&nameHandler{next: h, name: name})
}

// findName walks the decorator chain via Unwrap and returns the accumulated
// component name, or "" when no nameHandler is reachable. The walk is depth
// capped so a cyclic Unwrap chain cannot loop it forever.
func findName(h slog.Handler) string {
	for range 100 {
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

	return ""
}

var _ slog.Handler = (*nameHandler)(nil)

// nameHandler stamps the accumulated logger name onto every record. It
// wraps the underlying handler so Named can read the current name back and
// extend it.
type nameHandler struct {
	next slog.Handler
	name string
	// stamped notes a "logger" attr bound via WithAttrs in the current group
	// scope: the output already carries the key, Handle must not add another.
	stamped bool
}

func (h *nameHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *nameHandler) Handle(ctx context.Context, rec slog.Record) error {
	// A record already stamped — by an outer Named logger the chain walk could
	// not see, an explicit call-site attr, or a Logger.With-bound attr — passes
	// through unchanged, so the explicit or outermost name wins instead of
	// duplicating the key.
	stamped := h.stamped
	if !stamped {
		rec.Attrs(func(a slog.Attr) bool {
			stamped = a.Key == nameKey
			return !stamped
		})
	}
	if stamped {
		return h.next.Handle(ctx, rec)
	}

	rec = rec.Clone()
	rec.AddAttrs(slog.String(nameKey, h.name))

	return h.next.Handle(ctx, rec)
}

func (h *nameHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}

	return &nameHandler{next: h.next.WithAttrs(attrs), name: h.name, stamped: h.stamped || bindsKey(attrs, nameKey)}
}

// bindsKey reports whether attrs carries key, looking through inline
// (empty-key) groups whose members land at the same level.
func bindsKey(attrs []slog.Attr, key string) bool {
	for _, a := range attrs {
		if a.Key == key {
			return true
		}

		if a.Key == "" && a.Value.Kind() == slog.KindGroup && bindsKey(a.Value.Group(), key) {
			return true
		}
	}

	return false
}

// WithGroup resets the stamped note: the Handle-time stamp lands inside the
// new group, where a previously bound "logger" attr does not live.
func (h *nameHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}

	return &nameHandler{next: h.next.WithGroup(name), name: h.name}
}

// Unwrap returns the wrapped handler, letting decorator-aware lookups see through it
// to a context-aware *Handler underneath.
func (h *nameHandler) Unwrap() slog.Handler {
	return h.next
}
