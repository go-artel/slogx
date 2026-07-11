package slogx

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWithBindsContextAttrs(t *testing.T) {
	var buf bytes.Buffer
	base := slog.New(slog.NewJSONHandler(&buf, nil))

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "abc"), slog.Int("n", 2))
	With(base, ctx).Info("hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "abc", got["request_id"])
	assert.InDelta(t, 2, got["n"], 0)
}

func TestWithNoContextAttrs(t *testing.T) {
	var buf bytes.Buffer
	base := slog.New(slog.NewJSONHandler(&buf, nil))

	With(base, t.Context()).Info("hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "hello", got["msg"])
	assert.NotContains(t, got, "request_id")
}

func TestWithNilBaseDoesNotPanic(t *testing.T) {
	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "abc"))

	assert.NotPanics(t, func() {
		With(nil, ctx).Info("hello")
	})
}

type selfUnwrapHandler struct{ slog.Handler }

func (s selfUnwrapHandler) Unwrap() slog.Handler { return s }

func TestWithSelfUnwrappingHandlerTerminates(t *testing.T) {
	var buf bytes.Buffer
	base := slog.New(selfUnwrapHandler{Handler: slog.NewJSONHandler(&buf, nil)})

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "abc"))
	With(base, ctx).Info("hello") // must not loop forever

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "abc", got["request_id"])
}

// nilUnwrapHandler exposes Unwrap but reports no wrapped handler, exercising the
// chain-walk terminating when Unwrap yields nil.
type nilUnwrapHandler struct{ slog.Handler }

func (nilUnwrapHandler) Unwrap() slog.Handler { return nil }

func TestWithNilUnwrappingHandlerBindsAttrs(t *testing.T) {
	var buf bytes.Buffer
	// A decorator whose Unwrap returns nil is not context-aware: the walk ends
	// without finding a *Handler, so With binds the ctx attrs.
	base := slog.New(nilUnwrapHandler{Handler: slog.NewJSONHandler(&buf, nil)})

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "abc"))
	With(base, ctx).Info("hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "abc", got["request_id"])
}

func TestWithHandlerBaseDoesNotDuplicate(t *testing.T) {
	var buf bytes.Buffer
	base := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil)))

	ctx := ContextWithAttrs(t.Context(), slog.String("request_id", "abc"))
	With(base, ctx).LogAttrs(ctx, slog.LevelInfo, "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"request_id"`)),
		"request_id must appear once: the handler already enriches from ctx")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "abc", got["request_id"])
}
