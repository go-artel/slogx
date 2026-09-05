package slogx

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNamedStampLogger(t *testing.T) {
	var buf bytes.Buffer
	log := Named(slog.New(slog.NewJSONHandler(&buf, nil)), "gateway")

	log.InfoContext(t.Context(), "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "gateway", got["logger"])
}

func TestNamedChainsSegments(t *testing.T) {
	var buf bytes.Buffer
	log := Named(slog.New(slog.NewJSONHandler(&buf, nil)), "gateway")
	sub := Named(log, "isapi")

	sub.InfoContext(t.Context(), "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "gateway.isapi", got["logger"], "nested Named extends the parent name")
}

func TestNamedChainSurvivesWith(t *testing.T) {
	var buf bytes.Buffer
	log := Named(slog.New(slog.NewJSONHandler(&buf, nil)), "gateway").With(slog.String("device", "cam-1"))
	sub := Named(log, "isapi")

	sub.InfoContext(t.Context(), "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "gateway.isapi", got["logger"])
	assert.Equal(t, "cam-1", got["device"])
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"logger"`)), "logger must appear once")
}

func TestNamedEmptyNameReturnsBase(t *testing.T) {
	base := slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil))
	assert.Same(t, base, Named(base, ""))
}

func TestNamedNilBaseDiscards(t *testing.T) {
	log := Named(nil, "gateway")
	require.NotNil(t, log)
	assert.False(t, log.Enabled(t.Context(), slog.LevelError), "a nil base yields a logger that discards")
	assert.Equal(t, slog.DiscardHandler, log.Handler())
}

func TestNamedChainsThroughUnwrappingDecorator(t *testing.T) {
	var buf bytes.Buffer
	gw := Named(slog.New(slog.NewJSONHandler(&buf, nil)), "gateway")
	// NewHandler exposes Unwrap, so Named can read the parent name through it.
	wrapped := slog.New(NewHandler(gw.Handler()))
	sub := Named(wrapped, "isapi")

	sub.InfoContext(t.Context(), "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"logger"`)), "logger must appear once")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "gateway.isapi", got["logger"], "chaining sees through Unwrap-aware decorators")
}

type opaqueHandler struct{ next slog.Handler }

func (o opaqueHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return o.next.Enabled(ctx, l)
}

func (o opaqueHandler) Handle(ctx context.Context, r slog.Record) error {
	return o.next.Handle(ctx, r)
}

func (o opaqueHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return opaqueHandler{next: o.next.WithAttrs(a)}
}

func (o opaqueHandler) WithGroup(n string) slog.Handler {
	return opaqueHandler{next: o.next.WithGroup(n)}
}

func TestNamedThroughOpaqueDecoratorNoDuplicate(t *testing.T) {
	var buf bytes.Buffer
	gw := Named(slog.New(slog.NewJSONHandler(&buf, nil)), "gateway")
	wrapped := slog.New(opaqueHandler{next: gw.Handler()})
	sub := Named(wrapped, "isapi")

	sub.InfoContext(t.Context(), "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"logger"`)),
		"the inner stamp must defer to the outer one instead of duplicating the key")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "isapi", got["logger"], "an opaque decorator hides the parent name; the outer stamp wins")
}

func TestNamedCallSiteLoggerAttrWins(t *testing.T) {
	var buf bytes.Buffer
	log := Named(slog.New(slog.NewJSONHandler(&buf, nil)), "gateway")

	log.InfoContext(t.Context(), "hello", slog.String("logger", "explicit"))

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"logger"`)))
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "explicit", got["logger"])
}

func TestNamedBoundLoggerAttrWins(t *testing.T) {
	var buf bytes.Buffer
	log := Named(slog.New(slog.NewJSONHandler(&buf, nil)), "gateway").
		With(slog.String("logger", "explicit"))

	log.InfoContext(t.Context(), "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"logger"`)), "logger must appear once")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "explicit", got["logger"], "an explicitly bound logger attr wins over the stamp")
}

func TestNamedBoundInlineGroupLoggerAttrWins(t *testing.T) {
	var buf bytes.Buffer
	log := Named(slog.New(slog.NewJSONHandler(&buf, nil)), "gateway").
		With(slog.Group("", slog.String("logger", "explicit")))

	log.InfoContext(t.Context(), "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"logger"`)),
		"an inline-group member lands at the top level and suppresses the stamp too")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "explicit", got["logger"])
}

func TestNamedHandlerUnwrapExposesWrapped(t *testing.T) {
	inner := slog.NewJSONHandler(&bytes.Buffer{}, nil)
	h := Named(slog.New(inner), "gateway").Handler()

	u, ok := h.(interface{ Unwrap() slog.Handler })
	require.True(t, ok, "nameHandler participates in the decorator-visibility protocol")
	assert.Same(t, inner, u.Unwrap())
}

func TestNamedOverNilUnwrappingHandler(t *testing.T) {
	var buf bytes.Buffer
	// The base exposes Unwrap but yields nil, so findName walks off the end and
	// reports no parent name — the outer name stamps alone.
	base := slog.New(nilUnwrapHandler{Handler: slog.NewJSONHandler(&buf, nil)})
	log := Named(base, "gateway")

	log.InfoContext(t.Context(), "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "gateway", got["logger"])
}

func TestNamedWithGroupNestsNameInGroup(t *testing.T) {
	var buf bytes.Buffer
	log := Named(slog.New(slog.NewJSONHandler(&buf, nil)), "gateway").WithGroup("http")

	log.InfoContext(t.Context(), "hello", slog.String("path", "/v1"))

	got := decodeLine(t, buf.Bytes())
	http, ok := got["http"].(map[string]any)
	require.True(t, ok, "the open group must be present")
	assert.Equal(t, "gateway", http["logger"], "the name is appended at Handle time, inside the open group")
	assert.Equal(t, "/v1", http["path"])
}

func TestNamedOverContextHandlerNoDuplicate(t *testing.T) {
	var buf bytes.Buffer
	log := Named(slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))), "gateway")

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "abc"))
	log.InfoContext(ctx, "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)), "ctx attr must appear once through Named over Handler")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "gateway", got["logger"])
	assert.Equal(t, "abc", got["request_id"])
}

func TestNamedOverSelfUnwrappingHandlerTerminates(t *testing.T) {
	var buf bytes.Buffer
	base := slog.New(selfUnwrapHandler{Handler: slog.NewJSONHandler(&buf, nil)})

	log := Named(base, "gateway") // findName must not loop forever
	log.InfoContext(t.Context(), "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "gateway", got["logger"])
}

func TestNamedOverUnwrapCycleTerminates(t *testing.T) {
	var buf bytes.Buffer
	a := &cycleHandler{Handler: slog.NewJSONHandler(&buf, nil)}
	b := &cycleHandler{Handler: slog.NewJSONHandler(&buf, nil)}
	a.next, b.next = b, a

	log := Named(slog.New(a), "gateway") // findName must not loop forever
	log.InfoContext(t.Context(), "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "gateway", got["logger"])
}

func TestNamedHandlerWithGroupEmptyNameReturnsReceiver(t *testing.T) {
	h := Named(slog.New(slog.DiscardHandler), "gateway").Handler()
	assert.Same(t, h, h.WithGroup(""), "the slog.Handler contract: an empty group name returns the receiver")
}

func TestNamedHandlerWithAttrsEmptyReturnsReceiver(t *testing.T) {
	h := Named(slog.New(slog.DiscardHandler), "gateway").Handler()
	assert.Same(t, h, h.WithAttrs(nil), "binding nothing must not build a new handler chain")
}

// nilUnwrapHandler exposes Unwrap but reports no wrapped handler, exercising
// the chain walk terminating when Unwrap yields nil.
type nilUnwrapHandler struct{ slog.Handler }

func (nilUnwrapHandler) Unwrap() slog.Handler { return nil }

// selfUnwrapHandler reports itself as the wrapped handler, exercising the
// chain walk terminating on a self-referencing decorator.
type selfUnwrapHandler struct{ slog.Handler }

func (s selfUnwrapHandler) Unwrap() slog.Handler { return s }

// cycleHandler unwraps to another handler; two referencing each other form an
// Unwrap cycle the direct self-reference guard cannot see.
type cycleHandler struct {
	slog.Handler
	next slog.Handler
}

func (c *cycleHandler) Unwrap() slog.Handler { return c.next }

func TestNamedCallSiteInlineGroupLoggerAttrWins(t *testing.T) {
	var buf bytes.Buffer
	log := Named(slog.New(slog.NewJSONHandler(&buf, nil)), "gateway")

	log.InfoContext(t.Context(), "hello", slog.Group("", slog.String("logger", "explicit")))

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"logger"`)),
		"a call-site inline-group member lands at the top level and suppresses the stamp too")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "explicit", got["logger"])
}

func TestNamedWithAttrsReadsKeysBeforeHandingOff(t *testing.T) {
	var buf bytes.Buffer
	log := Named(slog.New(consumingHandler{Handler: slog.NewJSONHandler(&buf, nil)}), "gateway").
		With(slog.String("logger", "explicit"))

	log.InfoContext(t.Context(), "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"logger"`)),
		"the bound logger key must be noticed before the wrapped handler takes ownership of the slice")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "explicit", got["logger"])
}

func TestNamedSeesLoggerBoundOnContextHandler(t *testing.T) {
	var buf bytes.Buffer
	log := Named(slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))).With(slog.String("logger", "explicit")), "gateway")

	log.InfoContext(t.Context(), "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"logger"`)),
		"a logger attr bound on the slogx Handler underneath is visible through Unwrap")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "explicit", got["logger"])
}

func TestNamedSeesLoggerBoundOnInnerNamedThroughDecorator(t *testing.T) {
	var buf bytes.Buffer
	gw := Named(slog.New(slog.NewJSONHandler(&buf, nil)), "gateway").With(slog.String("logger", "explicit"))
	sub := Named(slog.New(NewHandler(gw.Handler())), "isapi")

	sub.InfoContext(t.Context(), "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"logger"`)),
		"the inner stamp suppression must survive the chain walk")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "explicit", got["logger"])
}

func TestNamedBindingBeforeGroupDoesNotSuppressStampInGroup(t *testing.T) {
	var buf bytes.Buffer
	base := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil))).
		With(slog.String("logger", "explicit")).WithGroup("http")
	log := Named(base, "gateway")

	log.InfoContext(t.Context(), "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "explicit", got["logger"], "the pre-group binding stays at the top level")
	http, ok := got["http"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "gateway", http["logger"], "inside the group the stamp is a different qualified key")
}

func TestLoggerName(t *testing.T) {
	base := slog.New(slog.DiscardHandler)
	gw := Named(base, "gateway")

	assert.Empty(t, LoggerName(nil))
	assert.Empty(t, LoggerName(base), "an unnamed logger has no name")
	assert.Equal(t, "gateway", LoggerName(gw))
	assert.Equal(t, "gateway.isapi", LoggerName(Named(gw, "isapi")))
	assert.Equal(t, "gateway", LoggerName(gw.With(slog.String("device", "cam-1"))), "bindings keep the name")
	assert.Equal(t, "gateway", LoggerName(slog.New(NewHandler(gw.Handler()))), "visible through Unwrap-exposing decorators")
	assert.Empty(t, LoggerName(slog.New(opaqueHandler{next: gw.Handler()})), "hidden by an opaque decorator")
}
