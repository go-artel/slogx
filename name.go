package slogx

import (
	"context"
	"log/slog"
	"slices"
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
// unstamped, so the explicit or outermost name wins. Like the parent name, a
// binding is visible through Unwrap-exposing decorators only: one made on an
// opaque handler before Named wrapped it goes unnoticed. An empty name returns
// base unchanged; a nil base yields a logger that discards. The key and the
// dot separator are fixed — rename them with the sink handler's ReplaceAttr.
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

	parent, stamped := findName(h)
	if parent != "" {
		name = parent + "." + name
	}

	return slog.New(&nameHandler{next: h, name: name, stamped: stamped})
}

// LoggerName returns the component name Named gave log — the dot-chained
// segments a record's "logger" attribute would carry — or "" when log is nil
// or carries no name reachable through Unwrap-exposing decorators.
func LoggerName(log *slog.Logger) string {
	if log == nil {
		return ""
	}

	name, _ := findName(log.Handler())

	return name
}

// findName walks the decorator chain via Unwrap and returns the accumulated
// component name — "" when no nameHandler is reachable — and whether a
// handler on the way already binds a "logger" attr in the current group scope,
// so the stamp would duplicate it. The walk is depth capped so a cyclic Unwrap
// chain cannot loop it forever.
func findName(h slog.Handler) (name string, stamped bool) {
	for range 100 {
		switch d := h.(type) {
		case *nameHandler:
			return d.name, stamped || d.stamped
		case *Handler:
			stamped = stamped || slices.Contains(d.bound, nameKey)
		}

		u, ok := h.(interface{ Unwrap() slog.Handler })
		if !ok {
			return "", stamped
		}

		next := u.Unwrap()
		if next == nil || next == h {
			return "", stamped
		}

		h = next
	}

	return "", stamped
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
			stamped = attrBindsKey(a, nameKey)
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

	// The wrapped handler owns attrs once handed over and may modify it, so
	// the key is looked up first.
	stamped := h.stamped || bindsKey(attrs, nameKey)

	return &nameHandler{next: h.next.WithAttrs(attrs), name: h.name, stamped: stamped}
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
