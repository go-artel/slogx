package slogx

import (
	"context"
	"log/slog"
	"reflect"
	"slices"
)

// Handler wraps another slog.Handler and, on every record, appends the
// attributes accumulated in the record's context via ContextWithAttrs. This
// enriches application logs with cross-cutting fields (request_id, trace_id,
// ...) without the call site naming them. Options add more on top: context
// extractors (WithExtractor) pull attributes from other context sources like
// an active trace span, and per-type codecs (WithCodec) with key redaction
// (WithRedact) rewrite every attribute — logged, context-carried, extracted,
// or bound via Logger.With.
//
// Wrap the root handler of the chain: context attributes are appended at
// Handle time, so they land wherever the wrapped handler currently writes
// attributes. In particular, after WithGroup the wrapped handler has an open
// group and context attributes nest inside it instead of at the top level.
type Handler struct {
	next slog.Handler
	cfg  *config
}

var _ slog.Handler = (*Handler)(nil)

// NewHandler returns a Handler that decorates next with context attributes
// and the attribute rewriting the options configure.
func NewHandler(next slog.Handler, opts ...Option) *Handler {
	cfg := &config{
		codecs: make(map[reflect.Type]func(any) slog.Value),
		redact: make(map[string]struct{}),
	}
	for _, opt := range opts {
		opt(cfg)
	}

	return &Handler{next: next, cfg: cfg}
}

// Enabled reports whether the wrapped handler handles records at the given
// level.
func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

// Handle appends the context-accumulated and extracted attributes to the
// record, applies the configured codecs and redaction, and delegates to the
// wrapped handler. A context attribute whose key the record already carries
// is skipped: the explicit call-site value wins over the context-carried one.
func (h *Handler) Handle(ctx context.Context, rec slog.Record) error {
	ctxAttrs := notShadowed(h.enrich(ctx), rec)

	if h.cfg.active() {
		out := slog.NewRecord(rec.Time, rec.Level, rec.Message, rec.PC)
		rec.Attrs(func(a slog.Attr) bool {
			out.AddAttrs(h.cfg.apply(a))
			return true
		})
		out.AddAttrs(h.cfg.applyAll(ctxAttrs)...)

		return h.next.Handle(ctx, out)
	}

	if len(ctxAttrs) == 0 {
		return h.next.Handle(ctx, rec)
	}

	// Clone before AddAttrs: the record's attribute backing array may be
	// shared with sibling handlers (fan-out), and appending in place would
	// write into their view of it.
	rec = rec.Clone()
	rec.AddAttrs(ctxAttrs...)

	return h.next.Handle(ctx, rec)
}

// enrich merges the context-accumulated attributes with the extractor
// outputs. On a key conflict the extractor value wins: extract reads the
// context at Handle time, so its value is fresher than one stamped earlier.
// The stored context slice is never appended to in place — it may be shared
// across goroutines.
func (h *Handler) enrich(ctx context.Context) []slog.Attr {
	attrs := contextAttrs(ctx)
	if len(h.cfg.extractors) == 0 {
		return attrs
	}

	var extracted []slog.Attr
	for _, extract := range h.cfg.extractors {
		extracted = append(extracted, extract(ctx)...)
	}

	if len(extracted) == 0 {
		return attrs
	}

	return deduplicateAttrsByLast(slices.Concat(attrs, extracted))
}

// notShadowed returns the context attributes whose keys the record does not
// already carry: an explicit call-site attribute wins over the context-carried
// value under the same key. Empty-key attrs (inline groups) never shadow.
func notShadowed(attrs []slog.Attr, rec slog.Record) []slog.Attr {
	if len(attrs) == 0 || rec.NumAttrs() == 0 {
		return attrs
	}

	keys := make(map[string]struct{}, rec.NumAttrs())
	rec.Attrs(func(a slog.Attr) bool {
		if a.Key != "" {
			keys[a.Key] = struct{}{}
		}

		return true
	})

	kept := make([]slog.Attr, 0, len(attrs))
	for _, a := range attrs {
		if _, ok := keys[a.Key]; ok && a.Key != "" {
			continue
		}

		kept = append(kept, a)
	}

	return kept
}

// WithAttrs returns a Handler whose wrapped handler binds the given
// attributes, after applying the configured codecs and redaction to them.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if h.cfg.active() {
		attrs = h.cfg.applyAll(attrs)
	}

	return &Handler{next: h.next.WithAttrs(attrs), cfg: h.cfg}
}

// WithGroup returns a Handler whose wrapped handler opens the given group.
// Attributes appended at Handle time nest inside it — see the type comment.
func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{next: h.next.WithGroup(name), cfg: h.cfg}
}

// Unwrap returns the wrapped handler, letting decorator-aware lookups (like
// Named's chain walk) see through this handler to the ones underneath.
func (h *Handler) Unwrap() slog.Handler {
	return h.next
}
