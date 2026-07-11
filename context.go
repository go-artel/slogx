package slogx

import (
	"context"
	"log/slog"
	"slices"
)

type ctxKey int

const ctxKeyAttrs ctxKey = iota

// ContextWithAttrs returns a new context with the given attributes appended to
// the ones already carried by ctx. When a key repeats, the last occurrence
// wins, so a later layer overrides an earlier value under the same name.
func ContextWithAttrs(ctx context.Context, attrs ...slog.Attr) context.Context {
	ctxAttrs, _ := ctx.Value(ctxKeyAttrs).([]slog.Attr) //nolint:errcheck // absent value yields a nil slice
	deduped := deduplicateAttrsByLast(slices.Concat(ctxAttrs, attrs))

	return context.WithValue(ctx, ctxKeyAttrs, deduped)
}

// ContextAttrs returns a copy of the attributes carried by ctx.
func ContextAttrs(ctx context.Context) []slog.Attr {
	return slices.Clone(contextAttrs(ctx))
}

// contextAttrs returns the attribute slice as stored, sparing the hot path the
// defensive copy. Callers must not mutate or retain it.
func contextAttrs(ctx context.Context) []slog.Attr {
	ctxAttrs, _ := ctx.Value(ctxKeyAttrs).([]slog.Attr) //nolint:errcheck // absent value yields a nil slice
	return ctxAttrs
}

func deduplicateAttrsByLast(attrs []slog.Attr) []slog.Attr {
	if len(attrs) == 0 {
		return attrs
	}

	seen := make(map[string]struct{}, len(attrs))
	stack := make([]slog.Attr, 0, len(attrs))

	for _, attr := range slices.Backward(attrs) {
		if attr.Equal(slog.Attr{}) {
			continue // a zero Attr carries nothing; handlers discard it anyway
		}

		// The empty key is not a real name — slog inlines empty-key groups —
		// so such attrs accumulate instead of shadowing each other.
		if attr.Key == "" {
			stack = append(stack, attr)

			continue
		}

		if _, ok := seen[attr.Key]; ok {
			continue
		}

		seen[attr.Key] = struct{}{}
		stack = append(stack, attr)
	}

	slices.Reverse(stack)

	return stack
}
