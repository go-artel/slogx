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
// wins, so a later layer overrides an earlier value under the same name; the
// survivor keeps its later position, so an override also moves the key toward
// the end of the output order. A zero Attr is discarded. Members of an inline
// (empty-key) group compete by key like direct attributes, since slog flattens
// such a group into the current level. Values are stored as given: a LogValuer
// is resolved on every record the context reaches, not once here.
func ContextWithAttrs(ctx context.Context, attrs ...slog.Attr) context.Context {
	ctxAttrs := contextAttrs(ctx)

	// Clip so the append never lands in the parent's backing array, which
	// sibling derivations share; the stored slice is already deduped, so the
	// full re-dedup runs only when attrs actually conflicts with it.
	merged := append(slices.Clip(ctxAttrs), attrs...)
	if !distinct(ctxAttrs, attrs) {
		merged = deduplicateAttrsByLast(merged)
	}

	return context.WithValue(ctx, ctxKeyAttrs, merged)
}

// ContextWithoutAttrs returns a new context carrying the attributes of ctx
// except those under the given keys. The context stores attributes
// additively — overriding a key keeps it in the output — so this is the way to
// drop one before handing the context on. Members of inline (empty-key)
// groups are not addressable by key and stay; a key ctx does not carry is a
// no-op, and with no keys the context is returned unchanged.
func ContextWithoutAttrs(ctx context.Context, keys ...string) context.Context {
	ctxAttrs := contextAttrs(ctx)
	if len(keys) == 0 || len(ctxAttrs) == 0 {
		return ctx
	}

	kept := slices.DeleteFunc(slices.Clone(ctxAttrs), func(a slog.Attr) bool {
		return a.Key != "" && slices.Contains(keys, a.Key)
	})
	if len(kept) == len(ctxAttrs) {
		return ctx
	}

	return context.WithValue(ctx, ctxKeyAttrs, kept)
}

// ContextAttrs returns a copy of the attributes carried by ctx. The copy is
// top-level: the slice is fresh, the attribute values — group members
// included — are shared with the context.
func ContextAttrs(ctx context.Context) []slog.Attr {
	return slices.Clone(contextAttrs(ctx))
}

// contextAttrs returns the attribute slice as stored, sparing the hot path the
// defensive copy. Callers must not mutate or retain it.
func contextAttrs(ctx context.Context) []slog.Attr {
	ctxAttrs, _ := ctx.Value(ctxKeyAttrs).([]slog.Attr) //nolint:errcheck // absent value yields a nil slice
	return ctxAttrs
}

// deduplicateAttrsByLast drops zero Attrs and, for every repeated key, all but
// the last occurrence; the survivors keep their relative order. The empty key
// is not a name: slog inlines an empty-key group, so its members compete by
// key like their siblings and the group keeps only the winning ones, while an
// empty-key attr of another kind passes through untouched.
func deduplicateAttrsByLast(attrs []slog.Attr) []slog.Attr {
	seen := make(map[string]struct{}, len(attrs))

	stack := dedupBackward(attrs, seen, make([]slog.Attr, 0, len(attrs)))
	slices.Reverse(stack)

	return stack
}

// dedupBackward appends the survivors of attrs to stack in reverse order,
// recording their keys in seen. A nested inline group is rebuilt from its own
// survivors and dropped when none remain.
func dedupBackward(attrs []slog.Attr, seen map[string]struct{}, stack []slog.Attr) []slog.Attr {
	for _, attr := range slices.Backward(attrs) {
		if attr.Equal(slog.Attr{}) {
			continue // a zero Attr carries nothing; handlers discard it anyway
		}

		if attr.Key == "" {
			if attr.Value.Kind() != slog.KindGroup {
				stack = append(stack, attr)

				continue
			}

			members := dedupBackward(attr.Value.Group(), seen, nil)
			if len(members) == 0 {
				continue
			}

			slices.Reverse(members)
			stack = append(stack, slog.Attr{Value: slog.GroupValue(members...)})

			continue
		}

		if _, ok := seen[attr.Key]; ok {
			continue
		}

		seen[attr.Key] = struct{}{}
		stack = append(stack, attr)
	}

	return stack
}
