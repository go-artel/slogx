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
// On a key conflict an explicit attribute wins: call-site attrs and
// Logger.With-bound attrs shadow the same-key context and extracted
// attributes, so the key is emitted once. Attributes bound to the wrapped
// handler before NewHandler wrapped it are invisible to this shadowing —
// wrap first, bind after.
//
// Wrap the root handler of the chain: context attributes are appended at
// Handle time, so they land wherever the wrapped handler currently writes
// attributes. In particular, after WithGroup the wrapped handler has an open
// group and context attributes nest inside it instead of at the top level.
type Handler struct {
	next slog.Handler
	cfg  *config
	// bound holds the non-empty keys bound via WithAttrs since the last
	// WithGroup. Context and extracted attrs land in the current group scope,
	// so exactly these keys can still collide with them at Handle time.
	bound []string
}

var _ slog.Handler = (*Handler)(nil)

// NewHandler returns a Handler that decorates next with context attributes
// and the attribute rewriting the options configure.
func NewHandler(next slog.Handler, opts ...Option) *Handler {
	if next == nil {
		panic("slogx: NewHandler: nil next handler")
	}

	cfg := &config{
		codecs:     make(map[reflect.Type]func(any) slog.Value),
		kindCodecs: make(map[slog.Kind]func(slog.Value) slog.Value),
		redact:     make(map[string]struct{}),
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
// wrapped handler. A context attribute whose key the record already carries —
// or that was bound via Logger.With in the same group scope — is skipped: the
// explicit value wins over the context-carried one.
func (h *Handler) Handle(ctx context.Context, rec slog.Record) error {
	ctxAttrs := notShadowed(h.enrich(ctx), rec, h.bound)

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
	if len(h.cfg.extractors) == 1 {
		extracted = h.cfg.extractors[0](ctx)
	} else {
		for _, extract := range h.cfg.extractors {
			extracted = append(extracted, extract(ctx)...)
		}
	}

	if len(extracted) == 0 {
		return attrs
	}

	// The stored ctx slice is already deduped, so the full re-dedup is needed
	// only when the extractors introduced a conflict or a zero Attr; typical
	// trace-fields extraction introduces neither, and every record pays for
	// this merge.
	if merged, ok := mergeDistinct(attrs, extracted); ok {
		return merged
	}

	return deduplicateAttrsByLast(slices.Concat(attrs, extracted))
}

// mergeDistinct appends extracted to attrs when no dedup work is needed — no
// zero Attrs, no inline groups whose members would need member-wise dedup, and
// no duplicate keys within extracted or across the two slices. The append
// never writes into either input's backing array.
func mergeDistinct(attrs, extracted []slog.Attr) ([]slog.Attr, bool) {
	for i, e := range extracted {
		if e.Equal(slog.Attr{}) {
			return nil, false
		}

		if e.Key == "" {
			if e.Value.Kind() == slog.KindGroup {
				return nil, false
			}

			continue
		}

		if bindsKey(attrs, e.Key) || bindsKey(extracted[:i], e.Key) {
			return nil, false
		}
	}

	return append(attrs[:len(attrs):len(attrs)], extracted...), true
}

// notShadowed returns the context attributes whose keys neither the record
// nor the bound set carries: an explicit attribute — call-site or Logger.With
// — wins over the context-carried value under the same key. Members of inline
// (empty-key) groups land at the same level as their siblings, so they shadow
// and are shadowed like direct attributes; an inline group loses only its
// shadowed members.
func notShadowed(attrs []slog.Attr, rec slog.Record, bound []string) []slog.Attr {
	if len(attrs) == 0 || (rec.NumAttrs() == 0 && len(bound) == 0) {
		return attrs
	}

	keys := make(map[string]struct{}, rec.NumAttrs()+len(bound))
	rec.Attrs(func(a slog.Attr) bool {
		collectKeys(keys, a)
		return true
	})
	for _, k := range bound {
		keys[k] = struct{}{}
	}

	// In the common case no key collides and attrs passes through untouched;
	// the filtered copy is allocated only on the first shadowed attr.
	for i, a := range attrs {
		first, keep, changed := unshadowed(a, keys)
		if !changed {
			continue
		}

		kept := make([]slog.Attr, i, len(attrs))
		copy(kept, attrs[:i])
		if keep {
			kept = append(kept, first)
		}

		for _, rest := range attrs[i+1:] {
			if out, keep, _ := unshadowed(rest, keys); keep {
				kept = append(kept, out)
			}
		}

		return kept
	}

	return attrs
}

// unshadowed strips from a whatever keys shadows: a itself when its key is
// listed, or the listed members of an inline group. keep reports whether
// anything remains, changed whether a differs from the result.
func unshadowed(a slog.Attr, keys map[string]struct{}) (out slog.Attr, keep, changed bool) {
	if a.Key != "" {
		_, shadowed := keys[a.Key]

		return a, !shadowed, shadowed
	}

	if a.Value.Kind() != slog.KindGroup {
		return a, true, false
	}

	members := a.Value.Group()

	var kept []slog.Attr
	for i, m := range members {
		m, keepMember, memberChanged := unshadowed(m, keys)
		if memberChanged && kept == nil {
			kept = make([]slog.Attr, i, len(members))
			copy(kept, members[:i])
		}

		if kept != nil && keepMember {
			kept = append(kept, m)
		}
	}

	switch {
	case kept == nil:
		return a, true, false
	case len(kept) == 0:
		return a, false, true
	default:
		return slog.Attr{Value: slog.GroupValue(kept...)}, true, true
	}
}

// collectKeys adds the keys a contributes at its own level: its key, or the
// keys of its members when a is an inline (empty-key) group.
func collectKeys(keys map[string]struct{}, a slog.Attr) {
	if a.Key != "" {
		keys[a.Key] = struct{}{}

		return
	}

	if a.Value.Kind() == slog.KindGroup {
		for _, m := range a.Value.Group() {
			collectKeys(keys, m)
		}
	}
}

// bindsKey reports whether attrs carries key at its own level, looking through
// inline (empty-key) groups whose members land at the same level.
func bindsKey(attrs []slog.Attr, key string) bool {
	for _, a := range attrs {
		if attrBindsKey(a, key) {
			return true
		}
	}

	return false
}

func attrBindsKey(a slog.Attr, key string) bool {
	if a.Key == key {
		return true
	}

	return a.Key == "" && a.Value.Kind() == slog.KindGroup && bindsKey(a.Value.Group(), key)
}

// WithAttrs returns a Handler whose wrapped handler binds the given
// attributes, after applying the configured codecs and redaction to them. The
// bound keys shadow same-key context and extracted attributes at Handle time.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}

	if h.cfg.active() {
		attrs = h.cfg.applyAll(attrs)
	}

	// The wrapped handler owns attrs once handed over and may modify it, so
	// the keys are read first.
	bound := appendKeys(h.bound, attrs)

	return &Handler{next: h.next.WithAttrs(attrs), cfg: h.cfg, bound: bound}
}

// appendKeys returns keys extended with the non-empty keys of attrs, sharing
// no tail with keys: siblings derived from the same handler must not observe
// each other's bindings. Members of inline (empty-key) groups land at the
// same level as their siblings, so their keys count too.
func appendKeys(keys []string, attrs []slog.Attr) []string {
	out := keys[:len(keys):len(keys)]
	for _, a := range attrs {
		if a.Key != "" {
			out = append(out, a.Key)

			continue
		}

		if a.Value.Kind() == slog.KindGroup {
			out = appendKeys(out, a.Value.Group())
		}
	}

	return out
}

// WithGroup returns a Handler whose wrapped handler opens the given group.
// Attributes appended at Handle time nest inside it — see the type comment.
// Keys bound before the group live outside it and can no longer collide with
// them, so the bound-key tracking starts over.
func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}

	return &Handler{next: h.next.WithGroup(name), cfg: h.cfg}
}

// Unwrap returns the wrapped handler, letting decorator-aware lookups (like
// Named's chain walk) see through this handler to the ones underneath.
func (h *Handler) Unwrap() slog.Handler {
	return h.next
}
