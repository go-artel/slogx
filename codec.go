package slogx

import (
	"context"
	"log/slog"
	"reflect"
	"slices"
	"time"
)

// Option configures a Handler returned by NewHandler.
type Option func(*config)

type config struct {
	codecs     map[reflect.Type]func(any) slog.Value
	kindCodecs map[slog.Kind]func(slog.Value) slog.Value
	redact     map[string]struct{}
	extractors []func(context.Context) []slog.Attr
}

func (c *config) active() bool {
	return len(c.codecs) != 0 || len(c.kindCodecs) != 0 || len(c.redact) != 0
}

// WithCodec registers a rendering for values of type T. It gives foreign
// types — those that cannot implement slog.LogValuer themselves — a canonical
// log shape at one place instead of at every call site.
//
// For a type slog stores as KindAny the codec fires whenever an attribute
// carries exactly that dynamic type (no interface or assignability matching;
// *T is distinct from T), and the type's own LogValuer wins: values are
// resolved before codecs run, so a type codec only sees values that did not
// render themselves.
//
// For the seven types slog stores under a dedicated kind — string, bool,
// int64, uint64, float64, time.Time, time.Duration — the codec matches that
// kind instead, since the dynamic type is gone by the time a handler runs. It
// therefore sees every value slog converts into the kind: WithCodec[int64]
// fires for an int attr, and a string codec fires for a LogValuer that
// rendered itself to a string.
//
// A codec's output is final: it is resolved and redaction reaches inside it,
// but no codec runs on it again — so a codec can emit a group carrying its
// own input type (a duration as {human, ns}, say) without recursing forever.
// A later WithCodec for the same type — or the same kind — replaces the
// earlier one.
//
// The handler calls encode at Handle time (and from WithAttrs) on whichever
// goroutine logs; a codec that touches shared state must be safe for
// concurrent use.
//
// WithCodec panics when T could never match an attribute: an interface type (a
// dynamic type never equals an interface) or a type slog converts to another
// before a handler runs (int, float32, []slog.Attr, slog.Value, ...). All
// would otherwise be silently dead configuration. A nil encode panics too.
func WithCodec[T any](encode func(T) slog.Value) Option {
	t := reflect.TypeFor[T]()
	if encode == nil {
		panic("slogx: WithCodec[" + t.String() + "]: nil encode function")
	}

	if t.Kind() == reflect.Interface {
		panic("slogx: WithCodec[" + t.String() + "]: T must be a concrete type; " +
			"an interface never matches an attribute's dynamic type")
	}

	if kind, codec, ok := kindCodec(encode); ok {
		return func(c *config) {
			c.kindCodecs[kind] = codec
		}
	}

	if converted := convertedType(t); converted != "" {
		panic("slogx: WithCodec[" + t.String() + "]: slog stores " + t.String() +
			" as " + converted + "; register WithCodec[" + converted + "]")
	}

	switch t {
	case reflect.TypeFor[[]slog.Attr]():
		panic("slogx: WithCodec[[]slog.Attr]: slog stores []slog.Attr as a group; a codec never matches a group")
	case reflect.TypeFor[slog.Value]():
		panic("slogx: WithCodec[slog.Value]: slog stores a slog.Value as the value it wraps; " +
			"register the wrapped type instead")
	}

	return func(c *config) {
		c.codecs[t] = func(v any) slog.Value {
			return encode(v.(T)) //nolint:errcheck // the map key guarantees the dynamic type
		}
	}
}

// kindCodec adapts encode to the dedicated slog.Kind its input type is stored
// under, or reports that T is an ordinary KindAny type.
func kindCodec(encode any) (slog.Kind, func(slog.Value) slog.Value, bool) {
	switch enc := encode.(type) {
	case func(string) slog.Value:
		return slog.KindString, func(v slog.Value) slog.Value { return enc(v.String()) }, true
	case func(bool) slog.Value:
		return slog.KindBool, func(v slog.Value) slog.Value { return enc(v.Bool()) }, true
	case func(int64) slog.Value:
		return slog.KindInt64, func(v slog.Value) slog.Value { return enc(v.Int64()) }, true
	case func(uint64) slog.Value:
		return slog.KindUint64, func(v slog.Value) slog.Value { return enc(v.Uint64()) }, true
	case func(float64) slog.Value:
		return slog.KindFloat64, func(v slog.Value) slog.Value { return enc(v.Float64()) }, true
	case func(time.Time) slog.Value:
		return slog.KindTime, func(v slog.Value) slog.Value { return enc(v.Time()) }, true
	case func(time.Duration) slog.Value:
		return slog.KindDuration, func(v slog.Value) slog.Value { return enc(v.Duration()) }, true
	}

	return 0, nil, false
}

// convertedType names the type slog.AnyValue widens t into before a handler
// runs — an attribute never carries t itself, so a codec for it is dead — or
// "" when t reaches handlers unconverted. Exact types only: a defined type
// (type userID int32) is not widened and stays a valid codec target.
func convertedType(t reflect.Type) string {
	switch t {
	case reflect.TypeFor[int](), reflect.TypeFor[int8](), reflect.TypeFor[int16](), reflect.TypeFor[int32]():
		return "int64"
	case reflect.TypeFor[uint](), reflect.TypeFor[uint8](), reflect.TypeFor[uint16](),
		reflect.TypeFor[uint32](), reflect.TypeFor[uintptr]():
		return "uint64"
	case reflect.TypeFor[float32]():
		return "float64"
	}

	return ""
}

// WithRedact masks the value of every attribute whose key matches one of keys
// as "***" — call-site, context, bound, and members of groups at any depth,
// including groups produced by a LogValuer or a codec. A matching key is
// masked before its value is resolved or encoded, so no rendering can
// resurface it; a group under a matching key is masked whole. The empty key is
// not a name — slog inlines empty-key groups — and is ignored.
//
// Only attribute keys are matched: a value slog stores as KindAny (a struct, a
// map, a slice) is opaque, its fields are not inspected. Give such a type a
// LogValuer or a codec rendering it as a group for redaction to reach inside;
// masking by path or pattern belongs to the wrapped handler's ReplaceAttr.
func WithRedact(keys ...string) Option {
	return func(c *config) {
		for _, k := range keys {
			if k == "" {
				continue
			}

			c.redact[k] = struct{}{}
		}
	}
}

// Secret returns a log value that always renders as "***". The value is not
// retained, so it cannot leak through any handler, codec, or transform.
func Secret(_ any) slog.LogValuer {
	return secretValue{}
}

type secretValue struct{}

func (secretValue) LogValue() slog.Value {
	return slog.StringValue("***")
}

// apply rewrites a single attribute: redaction by key, then codec by dynamic
// type. A redacted key masks the whole value — group or not — before anything
// else runs, so neither a LogValuer nor a codec can observe or resurface it.
// Values are resolved before matching, and group values (including those a
// LogValuer or codec produced) recurse so redaction reaches any nesting depth.
func (c *config) apply(a slog.Attr) slog.Attr {
	return c.applyAttr(a, true)
}

// applyAttr is apply with codec matching switchable off. Once a codec fires,
// its whole output subtree is finalized with encode false — resolved and
// redacted, never re-encoded — so a codec emitting a group that carries its
// own input type (or kind) cannot recurse forever.
func (c *config) applyAttr(a slog.Attr, encode bool) slog.Attr {
	if _, ok := c.redact[a.Key]; ok {
		a.Value = slog.StringValue("***")

		return a
	}

	a.Value = a.Value.Resolve()

	if encode {
		if kind := a.Value.Kind(); kind == slog.KindAny {
			if enc, ok := c.codecs[reflect.TypeOf(a.Value.Any())]; ok {
				a.Value = enc(a.Value.Any()).Resolve()
				encode = false
			}
		} else if enc, ok := c.kindCodecs[kind]; ok {
			a.Value = enc(a.Value).Resolve()
			encode = false
		}
	}

	if a.Value.Kind() == slog.KindGroup {
		members := a.Value.Group()
		applied := make([]slog.Attr, len(members))

		for i, m := range members {
			applied[i] = c.applyAttr(m, encode)
		}

		a.Value = slog.GroupValue(applied...)
	}

	return a
}

// touches reports whether apply would return a changed: a redacted key, a
// value that must be resolved, a codec match, or a group with such a member.
func (c *config) touches(a slog.Attr) bool {
	if _, ok := c.redact[a.Key]; ok {
		return true
	}

	switch kind := a.Value.Kind(); kind {
	case slog.KindLogValuer:
		return true
	case slog.KindAny:
		_, ok := c.codecs[reflect.TypeOf(a.Value.Any())]

		return ok
	case slog.KindGroup:
		return slices.ContainsFunc(a.Value.Group(), c.touches)
	default:
		_, ok := c.kindCodecs[kind]

		return ok
	}
}

func (c *config) touchesAny(attrs []slog.Attr) bool {
	return slices.ContainsFunc(attrs, c.touches)
}

func (c *config) touchesRecord(rec slog.Record) bool {
	touched := false
	rec.Attrs(func(a slog.Attr) bool {
		touched = c.touches(a)
		return !touched
	})

	return touched
}

func (c *config) applyAll(attrs []slog.Attr) []slog.Attr {
	applied := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		applied[i] = c.apply(a)
	}

	return applied
}
