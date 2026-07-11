package slogx

import (
	"context"
	"log/slog"
)

// With returns a logger derived from base with the context-accumulated
// attributes bound as fixed fields, so a single log call carries the
// cross-cutting context fields. A nil base yields a logger that discards.
//
// When base already enriches records from context — its handler chain carries
// a *Handler installed via NewHandler, possibly under decorators like Named —
// With returns base unchanged. That handler appends the same attributes to
// every record, so binding them here as well would emit each one twice.
// Callers pass the same ctx to the following log call, so the handler still
// sees these attributes.
//
// Detection sees through decorators that expose the wrapped handler via an
// Unwrap() slog.Handler method. An opaque third-party decorator over a
// *Handler is not detected, and the attributes are then emitted twice — once
// bound here, once appended by the handler.
//
//nolint:revive // base-then-ctx mirrors slog.Logger.With; reads naturally at the call site
func With(base *slog.Logger, ctx context.Context) *slog.Logger {
	if base == nil {
		return slog.New(slog.DiscardHandler)
	}

	if isContextAware(base.Handler()) {
		return base
	}

	return base.With(attrsToAny(contextAttrs(ctx))...)
}

// isContextAware reports whether h, or any handler it decorates, is a *Handler
// — decorators expose the wrapped handler via Unwrap.
func isContextAware(h slog.Handler) bool {
	for h != nil {
		if _, ok := h.(*Handler); ok {
			return true
		}

		u, ok := h.(interface{ Unwrap() slog.Handler })
		if !ok {
			return false
		}

		next := u.Unwrap()
		if next == h { // a self-unwrapping handler must not loop forever
			return false
		}

		h = next
	}

	return false
}

func attrsToAny(attrs []slog.Attr) []any {
	anys := make([]any, len(attrs))
	for i, attr := range attrs {
		anys[i] = attr
	}

	return anys
}
