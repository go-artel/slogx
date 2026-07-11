package slogx

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestContextWithAttrsAccumulates(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.String("foo", "bar"))
	ctx = ContextWithAttrs(ctx, slog.Int("count", 3))

	attrs := ContextAttrs(ctx)
	assert.Equal(t, []slog.Attr{slog.String("foo", "bar"), slog.Int("count", 3)}, attrs)
}

func TestContextWithAttrsOverridesDuplicateByLast(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.String("foo", "first"))
	ctx = ContextWithAttrs(ctx, slog.String("foo", "second"))

	attrs := ContextAttrs(ctx)
	assert.Equal(t, []slog.Attr{slog.String("foo", "second")}, attrs)
}

func TestContextWithAttrsDeduplicatesWithinOneCall(t *testing.T) {
	ctx := ContextWithAttrs(
		t.Context(),
		slog.String("foo", "a"),
		slog.String("bar", "b"),
		slog.String("foo", "c"),
	)

	attrs := ContextAttrs(ctx)
	assert.Equal(t, []slog.Attr{slog.String("bar", "b"), slog.String("foo", "c")}, attrs)
}

func TestContextWithAttrsKeepsAllInlineGroups(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.Group("", slog.String("a", "1")))
	ctx = ContextWithAttrs(ctx, slog.Group("", slog.String("b", "2")))

	attrs := ContextAttrs(ctx)
	assert.Equal(t, []slog.Attr{
		slog.Group("", slog.String("a", "1")),
		slog.Group("", slog.String("b", "2")),
	}, attrs, "empty-key attrs do not shadow each other")
}

func TestContextWithAttrsDropsZeroAttr(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.Group("", slog.String("a", "1")))
	ctx = ContextWithAttrs(ctx, Error(nil))

	attrs := ContextAttrs(ctx)
	assert.Equal(t, []slog.Attr{slog.Group("", slog.String("a", "1"))}, attrs,
		"a zero Attr is discarded and erases nothing")
}

func TestContextAttrsReturnsIsolatedCopy(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.String("foo", "bar"))

	attrs := ContextAttrs(ctx)
	attrs[0] = slog.String("foo", "mutated")

	assert.Equal(t, []slog.Attr{slog.String("foo", "bar")}, ContextAttrs(ctx))
}

func TestContextWithAttrsDoesNotMutateParent(t *testing.T) {
	parent := ContextWithAttrs(t.Context(), slog.String("foo", "bar"))
	_ = ContextWithAttrs(parent, slog.String("foo", "baz"), slog.Int("n", 1))

	assert.Equal(t, []slog.Attr{slog.String("foo", "bar")}, ContextAttrs(parent))
}

func TestContextAttrsOnEmptyContext(t *testing.T) {
	assert.Empty(t, ContextAttrs(t.Context()))
}

func TestContextWithAttrsMultipleLayers(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.String("a", "1"))
	ctx = ContextWithAttrs(ctx, slog.String("b", "2"))
	ctx = ContextWithAttrs(ctx, slog.String("c", "3"))
	ctx = ContextWithAttrs(ctx, slog.String("b", "22"))

	attrs := ContextAttrs(ctx)
	assert.Equal(t, []slog.Attr{
		slog.String("a", "1"),
		slog.String("c", "3"),
		slog.String("b", "22"),
	}, attrs)
}

func TestContextWithAttrsPreservesGroupAttr(t *testing.T) {
	group := slog.Group("obj", slog.String("foo", "bar"))
	ctx := ContextWithAttrs(t.Context(), slog.String("top", "v"), group)

	attrs := ContextAttrs(ctx)
	assert.Equal(t, []slog.Attr{slog.String("top", "v"), group}, attrs)
}

func TestContextWithAttrsNoArgsPreservesExisting(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.String("foo", "bar"))
	ctx = ContextWithAttrs(ctx)

	assert.Equal(t, []slog.Attr{slog.String("foo", "bar")}, ContextAttrs(ctx))
}

func TestContextWithAttrsNoArgsOnEmptyContext(t *testing.T) {
	// No existing attrs and no new ones: dedup sees an empty slice and returns it.
	ctx := ContextWithAttrs(t.Context())

	assert.Empty(t, ContextAttrs(ctx))
}
