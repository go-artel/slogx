// Package logtest provides an in-memory slog.Handler that records emitted
// entries so tests can assert on log output.
package logtest

import (
	"context"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"time"
)

// Entry is a single recorded log record. Attrs holds the record's attributes
// resolved into a nested map (a group attr becomes a nested map). Duplicate
// keys at one level collapse to the last value, as a map cannot represent
// them; assert on rendered output where duplicates themselves matter. Scalars
// are stored as slog resolves them: every signed int width as int64, every
// unsigned width as uint64, float32 as float64.
type Entry struct {
	Time    time.Time
	Level   slog.Level
	Message string
	Attrs   map[string]any
}

// Attr returns the value at the given top-level attribute key and whether it
// was present.
func (e Entry) Attr(key string) (any, bool) {
	v, ok := e.Attrs[key]
	return v, ok
}

// Recorder accumulates entries emitted through the handler returned by New.
// It is safe for concurrent use.
type Recorder struct {
	mu      sync.Mutex
	entries []Entry
}

// New returns a logger whose records are captured by the returned Recorder.
// It records at every level.
func New() (*slog.Logger, *Recorder) {
	return NewAt(nil)
}

// NewAt returns a logger that records only entries at or above level. It lets
// a test exercise the level-gating branches of leveled middleware. A nil
// level records at every level.
func NewAt(level slog.Leveler) (*slog.Logger, *Recorder) {
	rec := &Recorder{}
	return slog.New(&handler{rec: rec, level: level}), rec
}

func (r *Recorder) add(e Entry) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.entries = append(r.entries, e)
}

// All returns a copy of every recorded entry in emission order. The Attrs
// maps — nested group maps included — are copied per call, so a test may
// reshape a returned entry without corrupting the recorder; the attribute
// values themselves are shared.
func (r *Recorder) All() []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]Entry, len(r.entries))
	for i, e := range r.entries {
		e.Attrs = cloneAttrs(e.Attrs)
		out[i] = e
	}

	return out
}

// cloneAttrs copies an entry's attribute map, recursing into group maps.
func cloneAttrs(attrs map[string]any) map[string]any {
	out := make(map[string]any, len(attrs))
	for k, v := range attrs {
		if group, ok := v.(map[string]any); ok {
			out[k] = cloneAttrs(group)

			continue
		}

		out[k] = v
	}

	return out
}

// Len reports how many entries have been recorded.
func (r *Recorder) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return len(r.entries)
}

// Reset drops all recorded entries.
func (r *Recorder) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.entries = nil
}

// Filter returns the entries for which keep reports true, in emission order.
// The named Filter* methods are conveniences over it; reach for Filter when a
// test needs a level range, a message substring, or a key inside a group.
func (r *Recorder) Filter(keep func(Entry) bool) []Entry {
	var out []Entry
	for _, e := range r.All() {
		if keep(e) {
			out = append(out, e)
		}
	}

	return out
}

// FilterMessage returns the entries whose Message equals msg.
func (r *Recorder) FilterMessage(msg string) []Entry {
	return r.Filter(func(e Entry) bool { return e.Message == msg })
}

// FilterLevel returns the entries logged at exactly level.
func (r *Recorder) FilterLevel(level slog.Level) []Entry {
	return r.Filter(func(e Entry) bool { return e.Level == level })
}

// FilterAttr returns the entries carrying a top-level attribute key with the
// given value. Values are compared with reflect.DeepEqual, so slice, map, and
// group values (recorded as nested maps) match too — and the comparison is
// type-strict, so compare against the widened type: int64(200), not 200.
func (r *Recorder) FilterAttr(key string, value any) []Entry {
	return r.Filter(func(e Entry) bool {
		v, ok := e.Attrs[key]
		return ok && reflect.DeepEqual(v, value)
	})
}

type groupOrAttrs struct {
	group string
	attrs []slog.Attr
}

type handler struct {
	rec   *Recorder
	level slog.Leveler
	goas  []groupOrAttrs
}

var _ slog.Handler = (*handler)(nil)

func (h *handler) Enabled(_ context.Context, level slog.Level) bool {
	if h.level == nil {
		return true
	}

	return level >= h.level.Level()
}

func (h *handler) Handle(_ context.Context, rec slog.Record) error {
	root := map[string]any{}

	// Groups open lazily, on the first attribute actually written into them:
	// a group that ends up empty must not appear in the entry, matching the
	// slog.Handler contract ("output handlers should elide empty groups").
	cur := root

	var pending []string

	dst := func() map[string]any {
		for _, g := range pending {
			sub := map[string]any{}
			cur[g] = sub
			cur = sub
		}

		pending = pending[:0]

		return cur
	}

	for _, goa := range h.goas {
		if goa.group != "" {
			pending = append(pending, goa.group)

			continue
		}
		for _, a := range goa.attrs {
			addAttr(dst, a)
		}
	}
	rec.Attrs(func(a slog.Attr) bool {
		addAttr(dst, a)
		return true
	})

	h.rec.add(Entry{Time: rec.Time, Level: rec.Level, Message: rec.Message, Attrs: root})

	return nil
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}

	// Resolve now, once — group members included: the handler contract passes
	// WithAttrs-bound LogValuers resolved at binding time, not re-resolved on
	// every Handle.
	resolved := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		resolved[i] = resolveAttr(a)
	}

	return &handler{
		rec:   h.rec,
		level: h.level,
		goas:  append(slices.Clip(h.goas), groupOrAttrs{attrs: resolved}),
	}
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}

	return &handler{rec: h.rec, level: h.level, goas: append(slices.Clip(h.goas), groupOrAttrs{group: name})}
}

// resolveAttr resolves a's value and, for a group, its members recursively.
func resolveAttr(a slog.Attr) slog.Attr {
	a.Value = a.Value.Resolve()
	if a.Value.Kind() == slog.KindGroup {
		members := a.Value.Group()
		resolved := make([]slog.Attr, len(members))
		for i, m := range members {
			resolved[i] = resolveAttr(m)
		}

		a.Value = slog.GroupValue(resolved...)
	}

	return a
}

// addAttr resolves a and writes it into the map dst returns, reporting whether
// anything was written. dst is called only when there is something to write,
// so empty groups never materialize. Only a fully zero Attr is discarded — an
// empty key with a non-empty value is recorded under "", as stdlib handlers
// emit it.
func addAttr(dst func() map[string]any, a slog.Attr) bool {
	a.Value = a.Value.Resolve()

	if a.Value.Kind() == slog.KindGroup {
		group := a.Value.Group()
		if a.Key == "" { // inline group: members land at the current level
			wrote := false
			for _, ga := range group {
				wrote = addAttr(dst, ga) || wrote
			}

			return wrote
		}

		var sub map[string]any
		subDst := func() map[string]any {
			if sub == nil {
				sub = map[string]any{}
			}

			return sub
		}
		for _, ga := range group {
			addAttr(subDst, ga)
		}
		if sub == nil {
			return false
		}

		dst()[a.Key] = sub

		return true
	}

	if a.Equal(slog.Attr{}) {
		return false
	}

	dst()[a.Key] = a.Value.Any()

	return true
}
