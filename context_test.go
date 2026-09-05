package slogx

import (
	"bytes"
	"log/slog"
	"sync"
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

func TestContextWithAttrsConcurrentDerivation(t *testing.T) {
	// The parent's stored slice must keep cap > len for this test to bite:
	// dedup drops the duplicate key, leaving spare capacity that an in-place
	// append would write into — under every sibling goroutine's feet.
	parent := ContextWithAttrs(t.Context(),
		slog.String("tenant", "first"), slog.String("tenant", "acme"))

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 100 {
				child := ContextWithAttrs(parent, slog.Int("worker", i*1000+j))
				attrs := ContextAttrs(child)
				assert.Equal(t, "tenant", attrs[0].Key)
				assert.Equal(t, "worker", attrs[1].Key)
			}
		}()
	}
	wg.Wait()

	assert.Equal(t, []slog.Attr{slog.String("tenant", "acme")}, ContextAttrs(parent),
		"concurrent derivation must never mutate the shared parent")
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

func TestContextWithAttrsInlineGroupMemberOverridesEarlierKey(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "a"), slog.String("tenant", "acme"))
	ctx = ContextWithAttrs(ctx, slog.Group("", slog.String("request_id", "b")))

	assert.Equal(t, []slog.Attr{
		slog.String("tenant", "acme"),
		slog.Group("", slog.String("request_id", "b")),
	}, ContextAttrs(ctx), "an inline-group member lands at the top level and overrides like a direct attr")
}

func TestContextWithAttrsLaterKeyOverridesInlineGroupMember(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(),
		slog.Group("", slog.String("request_id", "a"), slog.String("tenant", "acme")))
	ctx = ContextWithAttrs(ctx, slog.String("request_id", "b"))

	assert.Equal(t, []slog.Attr{
		slog.Group("", slog.String("tenant", "acme")),
		slog.String("request_id", "b"),
	}, ContextAttrs(ctx), "the group keeps only its surviving members")
}

func TestContextWithAttrsDropsFullyOverriddenInlineGroup(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.Group("", slog.Group("", slog.String("request_id", "a"))))
	ctx = ContextWithAttrs(ctx, slog.String("request_id", "b"))

	assert.Equal(t, []slog.Attr{slog.String("request_id", "b")}, ContextAttrs(ctx),
		"an inline group with no surviving members is dropped, nested ones included")
}

func TestContextWithAttrsKeepsEmptyKeyNonGroup(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.String("", "first"))
	ctx = ContextWithAttrs(ctx, slog.String("", "second"))

	assert.Equal(t, []slog.Attr{slog.String("", "first"), slog.String("", "second")}, ContextAttrs(ctx),
		"an empty-key scalar is not a name and never shadows")
}

func TestContextWithoutAttrsDropsKeys(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(),
		slog.String("request_id", "abc"), slog.String("tenant", "acme"), slog.String("region", "eu"))
	child := ContextWithoutAttrs(ctx, "tenant", "missing")

	assert.Equal(t, []slog.Attr{slog.String("request_id", "abc"), slog.String("region", "eu")}, ContextAttrs(child))
	assert.Len(t, ContextAttrs(ctx), 3, "the parent keeps its attributes")
}

func TestContextWithoutAttrsKeepsInlineGroupMembers(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.Group("", slog.String("tenant", "acme")), slog.String("tenant2", "x"))
	child := ContextWithoutAttrs(ctx, "tenant")

	assert.Same(t, ctx, child, "an inline-group member is not addressable by key, so nothing changes")
}

func TestContextWithoutAttrsNoOpReturnsSameContext(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "abc"))

	assert.Same(t, ctx, ContextWithoutAttrs(ctx), "no keys")
	assert.Same(t, ctx, ContextWithoutAttrs(ctx, "missing"), "no matching key")

	empty := t.Context()
	assert.Same(t, empty, ContextWithoutAttrs(empty, "request_id"), "no attributes")
}

func TestContextWithoutAttrsThenHandle(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil)))

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "abc"), slog.String("tenant", "acme"))
	log.InfoContext(ContextWithoutAttrs(ctx, "tenant"), "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "abc", got["request_id"])
	assert.NotContains(t, got, "tenant")
}
