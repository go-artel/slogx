package slogx

import (
	"context"
	"log/slog"
	"reflect"
)

// Option configures a Handler returned by NewHandler.
type Option func(*config)

type config struct {
	codecs     map[reflect.Type]func(any) slog.Value
	redact     map[string]struct{}
	extractors []func(context.Context) []slog.Attr
}

func (c *config) active() bool {
	return len(c.codecs) != 0 || len(c.redact) != 0
}

// WithCodec registers a rendering for values of type T, applied whenever an
// attribute carries exactly that dynamic type (no interface or assignability
// matching). It gives foreign types — those that cannot implement
// slog.LogValuer themselves — a canonical log shape at one place instead of at
// every call site. A type's own LogValuer wins: values are resolved before
// codecs run, so a codec only sees values that did not render themselves.
//
// WithCodec panics when T is an interface type: a dynamic type never equals
// an interface, so such a codec could never fire and would be silently dead
// configuration.
func WithCodec[T any](encode func(T) slog.Value) Option {
	t := reflect.TypeFor[T]()
	if t.Kind() == reflect.Interface {
		panic("slogx: WithCodec[" + t.String() + "]: T must be a concrete type; " +
			"an interface never matches an attribute's dynamic type")
	}

	return func(c *config) {
		c.codecs[t] = func(v any) slog.Value {
			return encode(v.(T)) //nolint:errcheck // the map key guarantees the dynamic type
		}
	}
}

// WithRedact masks the value of every attribute whose key matches one of keys
// as "***", at any nesting depth — including groups produced by a LogValuer or
// a codec. A matching key is masked before its value is resolved or encoded,
// so no rendering can resurface it; a group under a matching key is masked
// whole.
func WithRedact(keys ...string) Option {
	return func(c *config) {
		for _, k := range keys {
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
	if _, ok := c.redact[a.Key]; ok {
		a.Value = slog.StringValue("***")

		return a
	}

	a.Value = a.Value.Resolve()

	if a.Value.Kind() == slog.KindAny {
		if encode, ok := c.codecs[reflect.TypeOf(a.Value.Any())]; ok {
			// A codec runs once per attribute: its output is resolved and
			// redacted below but never re-encoded, so a codec emitting its own
			// input type cannot loop.
			a.Value = encode(a.Value.Any()).Resolve()
		}
	}

	if a.Value.Kind() == slog.KindGroup {
		members := a.Value.Group()
		applied := make([]slog.Attr, len(members))

		for i, m := range members {
			applied[i] = c.apply(m)
		}

		a.Value = slog.GroupValue(applied...)
	}

	return a
}

func (c *config) applyAll(attrs []slog.Attr) []slog.Attr {
	applied := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		applied[i] = c.apply(a)
	}

	return applied
}
