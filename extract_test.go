package slogx

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

type spanKey struct{}

// spanFields mimics a tracing extractor: it reads a value the test planted in
// the context and renders it as correlation attributes.
func spanFields(ctx context.Context) []slog.Attr {
	id, ok := ctx.Value(spanKey{}).(string)
	if !ok {
		return nil
	}

	return []slog.Attr{
		slog.String("trace_id", id),
		slog.String("span_id", id+"-span"),
	}
}

func TestWithExtractorAppendsAttrs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithExtractor(spanFields)))

	ctx := context.WithValue(t.Context(), spanKey{}, "abc")
	log.InfoContext(ctx, "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "abc", got["trace_id"])
	assert.Equal(t, "abc-span", got["span_id"])
}

func TestWithExtractorNilResultAddsNothing(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithExtractor(spanFields)))

	log.InfoContext(t.Context(), "hello") // no span in ctx → extractor returns nil

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "hello", got["msg"])
	assert.NotContains(t, got, "trace_id")
}

func TestWithExtractorWinsOverContextAttr(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithExtractor(spanFields)))

	// A middleware stamped a trace_id earlier; the extractor reads the live
	// value at Handle time and must win without emitting a duplicate key.
	ctx := ContextWithAttrs(t.Context(), slog.String("trace_id", "stale"))
	ctx = context.WithValue(ctx, spanKey{}, "fresh")
	log.InfoContext(ctx, "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "fresh", got["trace_id"])
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"trace_id"`)), "no duplicate key")
}

func TestWithExtractorCallSiteWins(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithExtractor(spanFields)))

	ctx := context.WithValue(t.Context(), spanKey{}, "extracted")
	log.InfoContext(ctx, "hello", slog.String("trace_id", "explicit"))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "explicit", got["trace_id"], "an explicit call-site attribute wins over the extractor")
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"trace_id"`)), "no duplicate key")
}

func TestWithExtractorLaterRegisteredWins(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithExtractor(func(context.Context) []slog.Attr {
			return []slog.Attr{slog.String("source", "first")}
		}),
		WithExtractor(func(context.Context) []slog.Attr {
			return []slog.Attr{slog.String("source", "second")}
		})))

	log.InfoContext(t.Context(), "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "second", got["source"])
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"source"`)), "no duplicate key")
}

func TestWithExtractorRedactionApplies(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithExtractor(func(context.Context) []slog.Attr {
			return []slog.Attr{slog.String("token", "s3cr3t")}
		}),
		WithRedact("token")))

	log.InfoContext(t.Context(), "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "***", got["token"], "redaction reaches extracted attributes")
	assert.NotContains(t, buf.String(), "s3cr3t")
}

func TestWithExtractorDropsZeroAttr(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithExtractor(func(context.Context) []slog.Attr {
			return []slog.Attr{
				slog.Group("", slog.String("inline", "x")),
				{},
				slog.String("trace_id", "abc"),
			}
		})))

	log.InfoContext(t.Context(), "hello")

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "abc", got["trace_id"])
	assert.Equal(t, "x", got["inline"], "inline-group members land at the top level")
	assert.NotContains(t, got, "", "a zero Attr adds nothing")
}

func TestWithExtractorLastValueWinsWithinResult(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithExtractor(func(context.Context) []slog.Attr {
			return []slog.Attr{slog.String("attempt", "first"), slog.String("attempt", "second")}
		})))

	log.InfoContext(t.Context(), "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"attempt"`)), "no duplicate key")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "second", got["attempt"])
}

func TestWithExtractorBoundAttrWins(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithExtractor(spanFields))).
		With(slog.String("trace_id", "bound"))

	ctx := context.WithValue(t.Context(), spanKey{}, "extracted")
	log.InfoContext(ctx, "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"trace_id"`)), "no duplicate key")
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "bound", got["trace_id"], "a Logger.With-bound attr wins over the extractor")
	assert.Equal(t, "extracted-span", got["span_id"], "non-colliding extracted attrs still appended")
}

func TestWithExtractorPanicsOnNilFunc(t *testing.T) {
	assert.PanicsWithValue(t, "slogx: WithExtractor: nil extract function", func() {
		WithExtractor(nil)
	}, "a nil extractor must fail at construction, not at the first Handle")
}

func TestWithExtractorDoesNotMutateContextAttrs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithExtractor(spanFields)))

	ctx := ContextWithAttrs(t.Context(), slog.String("tenant", "acme"))
	ctx = context.WithValue(ctx, spanKey{}, "abc")
	log.InfoContext(ctx, "hello")

	attrs := ContextAttrs(ctx)
	assert.Len(t, attrs, 1, "the stored context slice must stay untouched by extraction")
	assert.Equal(t, "tenant", attrs[0].Key)
}

func TestWithExtractorInlineGroupMemberShadowedByCallSite(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithExtractor(func(context.Context) []slog.Attr {
			return []slog.Attr{slog.Group("", slog.String("trace_id", "ext"), slog.String("span_id", "s1"))}
		})))

	log.InfoContext(t.Context(), "hello", slog.String("trace_id", "call"))

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"trace_id"`)))
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "call", got["trace_id"])
	assert.Equal(t, "s1", got["span_id"])
}

func TestWithExtractorInlineGroupMemberWinsOverContextAttr(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithExtractor(func(context.Context) []slog.Attr {
			return []slog.Attr{slog.Group("", slog.String("trace_id", "ext"))}
		})))

	ctx := ContextWithAttrs(t.Context(), slog.String("trace_id", "ctx"))
	log.InfoContext(ctx, "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"trace_id"`)))
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "ext", got["trace_id"])
}

func TestWithExtractorWinsOverContextInlineGroupMember(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithExtractor(func(context.Context) []slog.Attr {
			return []slog.Attr{slog.String("trace_id", "ext")}
		})))

	ctx := ContextWithAttrs(t.Context(), slog.Group("", slog.String("trace_id", "ctx")))
	log.InfoContext(ctx, "hello")

	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`"trace_id"`)))
	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "ext", got["trace_id"])
}
