package slogx

import (
	"bytes"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type deviceID struct {
	vendor string
	serial string
}

type valuedID struct{}

func (valuedID) LogValue() slog.Value {
	return slog.StringValue("own-rendering")
}

func TestWithCodecRendersRegisteredType(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(id deviceID) slog.Value {
			return slog.StringValue(id.vendor + "-" + id.serial)
		})))

	log.InfoContext(t.Context(), "seen", slog.Any("device", deviceID{vendor: "hik", serial: "42"}))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "hik-42", got["device"])
}

func TestWithCodecRecursesIntoGroups(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(id deviceID) slog.Value {
			return slog.StringValue(id.vendor + "-" + id.serial)
		})))

	log.InfoContext(t.Context(), "seen",
		slog.Group("event", slog.Any("device", deviceID{vendor: "hik", serial: "42"})))

	got := decodeLine(t, buf.Bytes())
	group, ok := got["event"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "hik-42", group["device"])
}

func TestWithCodecDoesNotOverrideLogValuer(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(valuedID) slog.Value {
			return slog.StringValue("codec-rendering")
		})))

	log.InfoContext(t.Context(), "seen", slog.Any("id", valuedID{}))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "own-rendering", got["id"], "a type's own LogValuer wins over a codec")
}

func TestWithRedactMasksKey(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("password", "token")))

	log.InfoContext(t.Context(), "login",
		slog.String("user", "bob"),
		slog.String("password", "hunter2"),
		slog.Group("auth", slog.String("token", "abc")))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "bob", got["user"])
	assert.Equal(t, "***", got["password"])
	group, ok := got["auth"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "***", group["token"], "redaction reaches nested attributes")
	assert.NotContains(t, buf.String(), "hunter2")
}

func TestWithRedactMasksContextAndBoundAttrs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("token"))).
		With(slog.String("token", "bound-secret"))

	ctx := ContextWithAttrs(t.Context(), slog.String("token", "ctx-secret"))
	log.InfoContext(ctx, "hello")

	out := buf.String()
	assert.NotContains(t, out, "bound-secret", "With-bound attrs are redacted")
	assert.NotContains(t, out, "ctx-secret", "context attrs are redacted")
}

func TestWithRedactWinsOverCodec(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(id deviceID) slog.Value {
			return slog.StringValue(id.vendor + "-" + id.serial)
		}),
		WithRedact("device")))

	log.InfoContext(t.Context(), "seen", slog.Any("device", deviceID{vendor: "hik", serial: "42"}))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "***", got["device"], "redaction runs after codecs")
}

func TestWithRedactMasksGroupKey(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("credentials")))

	log.InfoContext(t.Context(), "login",
		slog.Group("credentials", slog.String("user", "bob"), slog.String("password", "hunter2")))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "***", got["credentials"], "a group under a redacted key is masked whole")
	assert.NotContains(t, buf.String(), "hunter2")
}

type credentials struct{}

func (credentials) LogValue() slog.Value {
	return slog.GroupValue(slog.String("password", "hunter2"))
}

func TestWithRedactReachesResolvedLogValuer(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("password")))

	log.InfoContext(t.Context(), "login", slog.Any("creds", credentials{}))

	got := decodeLine(t, buf.Bytes())
	group, ok := got["creds"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "***", group["password"], "redaction reaches groups produced by a LogValuer")
	assert.NotContains(t, buf.String(), "hunter2")
}

func TestWithRedactReachesCodecOutput(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(id deviceID) slog.Value {
			return slog.GroupValue(slog.String("serial", id.serial))
		}),
		WithRedact("serial")))

	log.InfoContext(t.Context(), "seen", slog.Any("device", deviceID{vendor: "hik", serial: "42"}))

	got := decodeLine(t, buf.Bytes())
	group, ok := got["device"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "***", group["serial"], "a codec rendering cannot resurface a masked key")
}

func TestWithCodecFiresForNativeKindTypes(t *testing.T) {
	// slog stores these types under dedicated kinds, never KindAny, so the
	// codec must match by kind or registering them is silently dead config.
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(d time.Duration) slog.Value { return slog.StringValue(d.String()) }),
		WithCodec(func(ts time.Time) slog.Value {
			return slog.StringValue("unix:" + strconv.FormatInt(ts.Unix(), 10))
		})))

	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	log.InfoContext(t.Context(), "m",
		slog.Duration("elapsed", 1500*time.Millisecond),
		slog.Time("at", ts),
		slog.Any("elapsed_any", 2*time.Second))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "1.5s", got["elapsed"])
	assert.Equal(t, "unix:"+strconv.FormatInt(ts.Unix(), 10), got["at"])
	assert.Equal(t, "2s", got["elapsed_any"], "slog.Any converts to the same kind, the codec still fires")
}

func TestWithCodecRemainingNativeKinds(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(b bool) slog.Value { return slog.StringValue(strconv.FormatBool(b)) }),
		WithCodec(func(u uint64) slog.Value { return slog.StringValue("u" + strconv.FormatUint(u, 10)) }),
		WithCodec(func(f float64) slog.Value { return slog.StringValue("f" + strconv.FormatFloat(f, 'f', 1, 64)) })))

	log.InfoContext(t.Context(), "m",
		slog.Bool("ok", true),
		slog.Uint64("size", 9),
		slog.Float64("ratio", 0.5))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "true", got["ok"])
	assert.Equal(t, "u9", got["size"])
	assert.Equal(t, "f0.5", got["ratio"])
}

func TestWithCodecInt64SeesAllIntWidths(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(n int64) slog.Value { return slog.StringValue("#" + strconv.FormatInt(n, 10)) })))

	log.InfoContext(t.Context(), "m", slog.Int("a", 1), slog.Any("b", int32(2)), slog.Int64("c", 3))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "#1", got["a"], "slog converts every int width to int64 before a handler runs")
	assert.Equal(t, "#2", got["b"])
	assert.Equal(t, "#3", got["c"])
}

func TestWithCodecNativeKindOnContextBoundAndNestedAttrs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(d time.Duration) slog.Value { return slog.StringValue(d.String()) }))).
		With(slog.Duration("bound", time.Second))

	ctx := ContextWithAttrs(t.Context(), slog.Duration("ctx", 2*time.Second))
	log.InfoContext(ctx, "m", slog.Group("g", slog.Duration("nested", 3*time.Second)))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "1s", got["bound"])
	assert.Equal(t, "2s", got["ctx"])
	group, ok := got["g"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "3s", group["nested"])
}

func TestWithRedactWinsOverNativeKindCodec(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(d time.Duration) slog.Value { return slog.StringValue(d.String()) }),
		WithRedact("elapsed")))

	log.InfoContext(t.Context(), "m", slog.Duration("elapsed", time.Second))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "***", got["elapsed"])
}

func TestWithCodecNativeKindAppliesToResolvedValues(t *testing.T) {
	// A kind codec matches the value slog actually stores: a LogValuer that
	// renders itself to a string is subject to a string codec like any string.
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(s string) slog.Value { return slog.StringValue("[" + s + "]") })))

	log.InfoContext(t.Context(), "m", slog.Any("id", valuedID{}))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "[own-rendering]", got["id"])
}

func TestWithCodecGroupOutputCarryingInputKind(t *testing.T) {
	// The canonical "human + raw" rendering: the raw member carries the
	// codec's own input kind, so re-encoding the output would recurse forever.
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(d time.Duration) slog.Value {
			return slog.GroupValue(slog.String("human", d.String()), slog.Duration("ns", d))
		})))

	log.InfoContext(t.Context(), "m", slog.Duration("elapsed", 1500*time.Millisecond))

	got := decodeLine(t, buf.Bytes())
	group, ok := got["elapsed"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "1.5s", group["human"])
	assert.InDelta(t, float64(1500*time.Millisecond), group["ns"], 0, "the raw member renders as a plain duration")
}

func TestWithCodecGroupOutputCarryingInputType(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(id deviceID) slog.Value {
			return slog.GroupValue(slog.String("vendor", id.vendor), slog.Any("raw", id))
		})))

	log.InfoContext(t.Context(), "seen", slog.Any("device", deviceID{vendor: "hik", serial: "42"}))

	got := decodeLine(t, buf.Bytes())
	group, ok := got["device"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "hik", group["vendor"])
	assert.Equal(t, map[string]any{}, group["raw"], "the raw member renders via default marshaling, not the codec again")
}

func TestWithCodecOutputExemptFromOtherCodecs(t *testing.T) {
	// A codec's output is final: the string member below must not pass through
	// the string codec, while a top-level string attr still does.
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(d time.Duration) slog.Value {
			return slog.GroupValue(slog.String("human", d.String()))
		}),
		WithCodec(func(s string) slog.Value { return slog.StringValue("[" + s + "]") })))

	log.InfoContext(t.Context(), "m", slog.Duration("elapsed", time.Second), slog.String("path", "/v1"))

	got := decodeLine(t, buf.Bytes())
	group, ok := got["elapsed"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "1s", group["human"], "codec output is not re-encoded")
	assert.Equal(t, "[/v1]", got["path"], "attrs outside a codec's output still encode")
}

func TestWithCodecPanicsOnNeverMatchingSlogTypes(t *testing.T) {
	assert.PanicsWithValue(t,
		"slogx: WithCodec[[]slog.Attr]: slog stores []slog.Attr as a group; a codec never matches a group",
		func() { WithCodec(func([]slog.Attr) slog.Value { return slog.Value{} }) })

	assert.PanicsWithValue(t,
		"slogx: WithCodec[slog.Value]: slog stores a slog.Value as the value it wraps; register the wrapped type instead",
		func() { WithCodec(func(slog.Value) slog.Value { return slog.Value{} }) })
}

func TestWithCodecPanicsOnConvertedTypes(t *testing.T) {
	assert.PanicsWithValue(t,
		"slogx: WithCodec[int]: slog stores int as int64; register WithCodec[int64]",
		func() { WithCodec(func(int) slog.Value { return slog.Value{} }) })

	assert.PanicsWithValue(t,
		"slogx: WithCodec[uint8]: slog stores uint8 as uint64; register WithCodec[uint64]",
		func() { WithCodec(func(uint8) slog.Value { return slog.Value{} }) })

	assert.PanicsWithValue(t,
		"slogx: WithCodec[float32]: slog stores float32 as float64; register WithCodec[float64]",
		func() { WithCodec(func(float32) slog.Value { return slog.Value{} }) })
}

func TestWithCodecPanicsOnInterfaceType(t *testing.T) {
	assert.Panics(t, func() {
		WithCodec(func(err error) slog.Value { return slog.StringValue(err.Error()) })
	}, "an interface codec can never match and must fail loudly at construction")
}

func TestSecretRendersMasked(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))

	log.InfoContext(t.Context(), "login", slog.Any("password", Secret("hunter2")))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "***", got["password"])
	assert.NotContains(t, buf.String(), "hunter2")
}

func TestWithCodecPanicsOnNilFunc(t *testing.T) {
	assert.PanicsWithValue(t, "slogx: WithCodec[string]: nil encode function", func() {
		WithCodec[string](nil)
	}, "a kind codec must fail at construction, not on the first matching attr")

	assert.PanicsWithValue(t, "slogx: WithCodec[slogx.deviceID]: nil encode function", func() {
		WithCodec[deviceID](nil)
	}, "a type codec must fail at construction, not on the first matching attr")
}

func TestWithRedactIgnoresEmptyKey(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("", "password", "password")))

	log.InfoContext(t.Context(), "login",
		Error(nil),
		slog.Group("", slog.String("user", "bob")),
		slog.String("password", "hunter2"))

	assert.NotContains(t, buf.String(), `"":`, "neither the zero Attr nor the inline group turns into a masked leaf")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "bob", got["user"], "the inline group's members still land at the top level")
	assert.Equal(t, "***", got["password"])
}

func TestWithCodecLaterRegistrationReplacesEarlier(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(deviceID) slog.Value { return slog.StringValue("first") }),
		WithCodec(func(deviceID) slog.Value { return slog.StringValue("second") }),
		WithCodec(func(time.Duration) slog.Value { return slog.StringValue("first") }),
		WithCodec(func(time.Duration) slog.Value { return slog.StringValue("second") })))

	log.InfoContext(t.Context(), "seen", slog.Any("device", deviceID{}), slog.Duration("elapsed", time.Second))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "second", got["device"], "the later type codec wins")
	assert.Equal(t, "second", got["elapsed"], "the later kind codec wins")
}

func TestWithCodecPointerAndValueAreDistinctTypes(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(deviceID) slog.Value { return slog.StringValue("value") })))
	id := deviceID{vendor: "hik", serial: "42"}

	log.InfoContext(t.Context(), "seen", slog.Any("value", id), slog.Any("pointer", &id))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "value", got["value"])
	assert.Equal(t, map[string]any{}, got["pointer"], "a *T attr falls through a T codec to the default rendering")

	buf.Reset()
	log = slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(*deviceID) slog.Value { return slog.StringValue("pointer") })))
	log.InfoContext(t.Context(), "seen", slog.Any("pointer", &id))

	assert.Equal(t, "pointer", decodeLine(t, buf.Bytes())["pointer"], "a *T codec matches the pointer")
}
