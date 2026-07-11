package slogx

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"maps"
	"strconv"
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

func TestHandlerCallSiteWinsOverContextWithOptions(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("secret")))

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "ctx"))
	log.InfoContext(ctx, "handled", slog.String("request_id", "call"))

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)), "no duplicate keys on the options path")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "call", got["request_id"])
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

func decodeLine(t *testing.T, line []byte) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(line, &m))
	return m
}
