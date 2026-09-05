package slogx

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/slogtest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/go-artel/slogx/logtest"
)

func TestHandlerAppendsContextAttrs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil)))

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "abc"))
	log.InfoContext(ctx, "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "hello", got["msg"])
	assert.Equal(t, "abc", got["request_id"])
}

func TestHandlerWithoutContextAttrs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil)))

	log.InfoContext(t.Context(), "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "hello", got["msg"])
	assert.NotContains(t, got, "request_id")
}

func TestHandlerPassesThroughWithAttrs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))).With(slog.String("service", "search"))

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "abc"))
	log.InfoContext(ctx, "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "search", got["service"])
	assert.Equal(t, "abc", got["request_id"])
}

func TestHandlerPassesThroughWithGroup(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))).WithGroup("req")

	log.InfoContext(t.Context(), "hello", slog.String("path", "/v1"))

	got := decodeLine(t, buf.Bytes())
	group, ok := got["req"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "/v1", group["path"])
}

func TestHandlerWithGroupNestsContextAttrs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))).WithGroup("req")

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "abc"))
	log.InfoContext(ctx, "hello", slog.String("path", "/v1"))

	got := decodeLine(t, buf.Bytes())
	group, ok := got["req"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "/v1", group["path"])
	assert.Equal(t, "abc", group["request_id"], "context attrs nest inside the open group — documented Handler behavior")
	assert.NotContains(t, got, "request_id")
}

func TestHandlerHandleDoesNotMutateSharedRecord(t *testing.T) {
	var first, second bytes.Buffer

	rec := slog.NewRecord(time.Now(), slog.LevelInfo, "hello", 0)
	// Spill past the record's inline attr array so AddAttrs would append into
	// the shared backing slice if Handle skipped the Clone.
	for i := range 6 {
		rec.AddAttrs(slog.Int("n"+strconv.Itoa(i), i))
	}

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "abc"))
	require.NoError(t, NewHandler(slog.NewJSONHandler(&first, nil)).Handle(ctx, rec))
	require.NoError(t, NewHandler(slog.NewJSONHandler(&second, nil)).Handle(t.Context(), rec))

	got := decodeLine(t, second.Bytes())
	assert.NotContains(t, got, "request_id", "first handler's context attrs must not leak into the shared record")
}

func TestHandlerCallSiteWinsOverContext(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil)))

	ctx := ContextWithAttrs(t.Context(),
		slog.String("request_id", "ctx"), slog.String("tenant", "acme"))
	log.InfoContext(ctx, "handled", slog.String("request_id", "call"))

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)), "no duplicate keys")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "call", got["request_id"], "an explicit call-site attr wins over context")
	assert.Equal(t, "acme", got["tenant"], "non-colliding context attrs still appended")
}

func TestHandlerShadowsMultipleContextAttrs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil)))

	ctx := ContextWithAttrs(t.Context(),
		slog.String("first", "ctx"), slog.String("keep", "ctx"), slog.String("last", "ctx"))
	log.InfoContext(ctx, "m", slog.String("first", "call"), slog.String("last", "call"))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "call", got["first"])
	assert.Equal(t, "call", got["last"])
	assert.Equal(t, "ctx", got["keep"], "the attr between two shadowed ones survives")
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"first"`)))
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"last"`)))
}

func TestHandlerCallSiteWinsOverContextWithOptions(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("secret")))

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "ctx"))
	log.InfoContext(ctx, "handled", slog.String("request_id", "call"))

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)), "no duplicate keys on the options path")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "call", got["request_id"])
}

func TestHandlerBoundAttrShadowsContextAttr(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))).
		With(slog.String("request_id", "bound"))

	ctx := ContextWithAttrs(t.Context(),
		slog.String("request_id", "ctx"), slog.String("tenant", "acme"))
	log.InfoContext(ctx, "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)), "no duplicate keys")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "bound", got["request_id"], "a Logger.With-bound attr wins over context")
	assert.Equal(t, "acme", got["tenant"], "non-colliding context attrs still appended")
}

func TestHandlerBoundAttrShadowsContextAttrWithOptions(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("unused"))).
		With(slog.String("request_id", "bound"))

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "ctx"))
	log.InfoContext(ctx, "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)), "no duplicate keys on the rebuild path")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "bound", got["request_id"])
}

func TestHandlerBoundInlineGroupMemberShadowsContextAttr(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))).
		With(slog.Group("", slog.String("request_id", "bound")))

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "ctx"))
	log.InfoContext(ctx, "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)),
		"inline-group members land at the top level and shadow like direct bindings")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "bound", got["request_id"])
}

func TestHandlerBoundAttrAfterGroupShadowsContextAttr(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))).
		WithGroup("req").With(slog.String("request_id", "bound"))

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "ctx"))
	log.InfoContext(ctx, "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)),
		"ctx attrs land inside the open group, where the bound key lives too")
	got := decodeLine(t, buf.Bytes())
	group, ok := got["req"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "bound", group["request_id"])
}

func TestHandlerBoundAttrBeforeGroupDoesNotShadow(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))).
		With(slog.String("request_id", "bound")).WithGroup("req")

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "ctx"))
	log.InfoContext(ctx, "hello", slog.String("path", "/v1"))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "bound", got["request_id"], "the pre-group binding stays at the top level")
	group, ok := got["req"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "ctx", group["request_id"],
		"inside the group the ctx attr is a different qualified key — it must not be dropped")
	assert.Equal(t, "/v1", group["path"])
}

func TestHandlerEnabledDelegates(t *testing.T) {
	var buf bytes.Buffer
	h := NewHandler(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))

	assert.False(t, h.Enabled(t.Context(), slog.LevelInfo))
	assert.True(t, h.Enabled(t.Context(), slog.LevelError))
}

func TestHandlerSlogtestCompliance(t *testing.T) {
	for name, opts := range map[string][]Option{
		"passthrough": nil,
		"options":     {WithRedact("unused-key")}, // exercises the record-rebuild path
	} {
		t.Run(name, func(t *testing.T) {
			log, rec := logtest.New()

			err := slogtest.TestHandler(NewHandler(log.Handler(), opts...), func() []map[string]any {
				var out []map[string]any
				for _, e := range rec.All() {
					m := map[string]any{}
					maps.Copy(m, e.Attrs)
					m[slog.MessageKey] = e.Message
					m[slog.LevelKey] = e.Level
					if !e.Time.IsZero() {
						m[slog.TimeKey] = e.Time
					}
					out = append(out, m)
				}

				return out
			})
			require.NoError(t, err)
		})
	}
}

func TestHandlerConcurrentHandleWithExtractor(t *testing.T) {
	sink, rec := logtest.New()
	log := slog.New(NewHandler(sink.Handler(), WithExtractor(spanFields)))

	// The dedup-spare-capacity shape again: dropping two duplicates leaves the
	// stored slice with room for both extracted attrs, so an enrich that
	// appended in place would write them under every goroutine's feet.
	ctx := ContextWithAttrs(t.Context(),
		slog.String("tenant", "first"), slog.String("tenant", "mid"), slog.String("tenant", "acme"))
	ctx = context.WithValue(ctx, spanKey{}, "abc")

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				log.InfoContext(ctx, "hit")
			}
		}()
	}
	wg.Wait()

	require.Equal(t, 800, rec.Len())
	for _, e := range rec.All() {
		assert.Equal(t, "acme", e.Attrs["tenant"])
		assert.Equal(t, "abc", e.Attrs["trace_id"])
	}
}

func TestNewHandlerPanicsOnNilNext(t *testing.T) {
	assert.PanicsWithValue(t, "slogx: NewHandler: nil next handler", func() {
		NewHandler(nil)
	}, "construction must fail loudly instead of the first log call panicking with a bare nil deref")
}

func TestHandlerWithGroupEmptyNameReturnsReceiver(t *testing.T) {
	h := NewHandler(slog.DiscardHandler)
	assert.Same(t, h, h.WithGroup(""), "the slog.Handler contract: an empty group name returns the receiver")
}

func TestHandlerWithAttrsEmptyReturnsReceiver(t *testing.T) {
	h := NewHandler(slog.DiscardHandler)
	assert.Same(t, h, h.WithAttrs(nil), "binding nothing must not build a new handler chain")
}

func decodeLine(t *testing.T, line []byte) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(line, &m))
	return m
}

func TestHandlerCallSiteInlineGroupMemberShadowsContextAttr(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil)))

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "ctx"), slog.String("tenant", "acme"))
	log.InfoContext(ctx, "m", slog.Group("", slog.String("request_id", "call")))

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)),
		"a call-site inline-group member lands at the top level and shadows like a direct attr")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "call", got["request_id"])
	assert.Equal(t, "acme", got["tenant"])
}

func TestHandlerContextInlineGroupMemberShadowedByCallSite(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil)))

	ctx := ContextWithAttrs(t.Context(),
		slog.Group("", slog.String("request_id", "ctx"), slog.String("tenant", "acme")))
	log.InfoContext(ctx, "m", slog.String("request_id", "call"))

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)))
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "call", got["request_id"])
	assert.Equal(t, "acme", got["tenant"], "only the shadowed member leaves the inline group")
}

func TestHandlerContextInlineGroupDroppedWhenFullyShadowed(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))).With(slog.String("tenant", "bound"))

	ctx := ContextWithAttrs(t.Context(),
		slog.String("keep", "ctx"),
		slog.Group("", slog.Group("", slog.String("request_id", "ctx")), slog.String("tenant", "ctx")))
	log.InfoContext(ctx, "m", slog.String("request_id", "call"))

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)))
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"tenant"`)))
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "call", got["request_id"])
	assert.Equal(t, "bound", got["tenant"])
	assert.Equal(t, "ctx", got["keep"])
}

func TestHandlerContextInlineGroupMemberShadowedOnOptionsPath(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("unused")))

	ctx := ContextWithAttrs(t.Context(), slog.Group("", slog.String("request_id", "ctx")))
	log.InfoContext(ctx, "m", slog.Group("", slog.String("request_id", "call")))

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)))
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "call", got["request_id"])
}

// consumingHandler exercises the slog.Handler contract clause that lets the
// callee of WithAttrs modify the slice it was given.
type consumingHandler struct{ slog.Handler }

func (c consumingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := c.Handler.WithAttrs(slices.Clone(attrs))
	clear(attrs)

	return consumingHandler{Handler: next}
}

func TestHandlerWithAttrsReadsKeysBeforeHandingOff(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(consumingHandler{Handler: slog.NewJSONHandler(&buf, nil)})).
		With(slog.String("request_id", "bound"))

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "ctx"))
	log.InfoContext(ctx, "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)),
		"the bound keys must be recorded before the wrapped handler takes ownership of the slice")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "bound", got["request_id"])
}

// TestDistinctAppendMatchesDedup pins the fast path enrich and
// ContextWithAttrs take against the general dedup it must be equivalent to:
// whenever distinct reports true, a plain append yields what
// deduplicateAttrsByLast would.
func TestDistinctAppendMatchesDedup(t *testing.T) {
	a, b, c := slog.String("a", "1"), slog.String("b", "2"), slog.String("c", "3")
	inline := slog.Group("", slog.String("d", "4"))

	for name, tc := range map[string]struct {
		attrs, more []slog.Attr
		distinct    bool
	}{
		"disjoint":                  {[]slog.Attr{a}, []slog.Attr{b, c}, true},
		"nothing to merge into":     {nil, []slog.Attr{a, b}, true},
		"nothing to merge":          {[]slog.Attr{a}, nil, true},
		"empty-key scalar":          {[]slog.Attr{a}, []slog.Attr{slog.String("", "x")}, true},
		"inline group in attrs":     {[]slog.Attr{inline}, []slog.Attr{a}, true},
		"cross duplicate":           {[]slog.Attr{a}, []slog.Attr{slog.String("a", "9")}, false},
		"duplicate within more":     {[]slog.Attr{a}, []slog.Attr{b, slog.String("b", "9")}, false},
		"zero attr":                 {[]slog.Attr{a}, []slog.Attr{{}}, false},
		"inline group in more":      {[]slog.Attr{a}, []slog.Attr{inline}, false},
		"inline member conflict":    {[]slog.Attr{inline}, []slog.Attr{slog.String("d", "9")}, false},
		"inline member in attrs ok": {[]slog.Attr{inline}, []slog.Attr{b}, true},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.distinct, distinct(tc.attrs, tc.more))
			if tc.distinct {
				assert.Equal(t,
					deduplicateAttrsByLast(slices.Concat(tc.attrs, tc.more)),
					append(slices.Clip(tc.attrs), tc.more...),
					"the fast path must produce exactly what the general dedup does")
			}
		})
	}
}

func TestHandlerUnshadowedInlineGroupPassesThrough(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil)))

	ctx := ContextWithAttrs(t.Context(),
		slog.Group("", slog.String("tenant", "acme")),
		slog.String("", "anonymous"),
		slog.String("request_id", "ctx"))
	log.InfoContext(ctx, "m", slog.String("request_id", "call"))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "call", got["request_id"])
	assert.Equal(t, "acme", got["tenant"], "an inline group with no shadowed member is kept as is")
	assert.Equal(t, "anonymous", got[""], "an empty-key scalar is not a name and is never shadowed")
}
