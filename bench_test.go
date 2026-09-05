package slogx

import (
	"context"
	"io"
	"log/slog"
	"strconv"
	"testing"
	"time"
)

// noopHandler isolates the Handler's own cost from any encoder's.
type noopHandler struct{}

func (noopHandler) Enabled(context.Context, slog.Level) bool  { return true }
func (noopHandler) Handle(context.Context, slog.Record) error { return nil }
func (noopHandler) WithAttrs([]slog.Attr) slog.Handler        { return noopHandler{} }
func (noopHandler) WithGroup(string) slog.Handler             { return noopHandler{} }

func ctxWithFourAttrs(tb testing.TB) context.Context {
	tb.Helper()
	return ContextWithAttrs(tb.Context(),
		slog.String("request_id", "abc"),
		slog.String("tenant", "acme"),
		slog.String("region", "eu"),
		slog.Int("shard", 7))
}

func BenchmarkBaselineJSON(b *testing.B) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		log.LogAttrs(ctx, slog.LevelInfo, "m", slog.String("path", "/v1"), slog.Int("status", 200))
	}
}

func BenchmarkHandlerPassthrough(b *testing.B) {
	log := slog.New(NewHandler(slog.NewJSONHandler(io.Discard, nil)))
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		log.LogAttrs(ctx, slog.LevelInfo, "m", slog.String("path", "/v1"), slog.Int("status", 200))
	}
}

func BenchmarkHandlerContextAttrs(b *testing.B) {
	log := slog.New(NewHandler(slog.NewJSONHandler(io.Discard, nil)))
	ctx := ctxWithFourAttrs(b)
	b.ReportAllocs()
	for b.Loop() {
		log.LogAttrs(ctx, slog.LevelInfo, "m", slog.String("path", "/v1"), slog.Int("status", 200))
	}
}

func BenchmarkHandlerExtractor(b *testing.B) {
	log := slog.New(NewHandler(slog.NewJSONHandler(io.Discard, nil),
		WithExtractor(func(context.Context) []slog.Attr {
			return []slog.Attr{slog.String("trace_id", "t1"), slog.String("span_id", "s1")}
		})))
	ctx := ctxWithFourAttrs(b)
	b.ReportAllocs()
	for b.Loop() {
		log.LogAttrs(ctx, slog.LevelInfo, "m", slog.String("path", "/v1"), slog.Int("status", 200))
	}
}

func BenchmarkHandlerRedactMiss(b *testing.B) {
	log := slog.New(NewHandler(slog.NewJSONHandler(io.Discard, nil), WithRedact("password")))
	ctx := ctxWithFourAttrs(b)
	b.ReportAllocs()
	for b.Loop() {
		log.LogAttrs(ctx, slog.LevelInfo, "m", slog.String("path", "/v1"), slog.Int("status", 200))
	}
}

// BenchmarkHandlerNoop measures the decorator's own cost per configuration on a
// sink that does nothing, so the encoder's share does not mask it.
func BenchmarkHandlerNoop(b *testing.B) {
	rec10 := make([]slog.Attr, 10)
	for i := range rec10 {
		rec10[i] = slog.Int("n"+strconv.Itoa(i), i)
	}

	bound10 := make([]any, 10)
	for i := range bound10 {
		bound10[i] = slog.String("b"+strconv.Itoa(i), "v")
	}

	extract := func(context.Context) []slog.Attr {
		return []slog.Attr{slog.String("trace_id", "t1"), slog.String("span_id", "s1")}
	}
	extractMore := func(context.Context) []slog.Attr {
		return []slog.Attr{slog.String("principal", "bob")}
	}
	codecHit := []slog.Attr{slog.Duration("elapsed", time.Second), rec10[0]}
	durationCodec := WithCodec(func(d time.Duration) slog.Value { return slog.StringValue(d.String()) })

	for _, bc := range []struct {
		name string
		log  *slog.Logger
		ctx  func(testing.TB) context.Context
		rec  []slog.Attr
	}{
		{"Passthrough_Rec2", slog.New(NewHandler(noopHandler{})), testing.TB.Context, rec10[:2]},
		{"Ctx4_Rec2", slog.New(NewHandler(noopHandler{})), ctxWithFourAttrs, rec10[:2]},
		{"Ctx4_Rec10", slog.New(NewHandler(noopHandler{})), ctxWithFourAttrs, rec10},
		{"Bound10_Ctx4_Rec0", slog.New(NewHandler(noopHandler{})).With(bound10...), ctxWithFourAttrs, nil},
		{"WithGroup_Ctx4_Rec2", slog.New(NewHandler(noopHandler{})).WithGroup("req"), ctxWithFourAttrs, rec10[:2]},
		{"RedactMiss_Rec2", slog.New(NewHandler(noopHandler{}, WithRedact("password"))), testing.TB.Context, rec10[:2]},
		{"RedactMiss_Rec10", slog.New(NewHandler(noopHandler{}, WithRedact("password"))), testing.TB.Context, rec10},
		{"RedactMiss_Ctx4_Rec2", slog.New(NewHandler(noopHandler{}, WithRedact("password"))), ctxWithFourAttrs, rec10[:2]},
		{"RedactHit_Rec2", slog.New(NewHandler(noopHandler{}, WithRedact("n1"))), testing.TB.Context, rec10[:2]},
		{"CodecMiss_Rec2", slog.New(NewHandler(noopHandler{}, durationCodec)), testing.TB.Context, rec10[:2]},
		{"CodecHit_Rec2", slog.New(NewHandler(noopHandler{}, durationCodec)), testing.TB.Context, codecHit},
		{"Extractor_Ctx0_Rec0", slog.New(NewHandler(noopHandler{}, WithExtractor(extract))), testing.TB.Context, nil},
		{"Extractor_Ctx4_Rec0", slog.New(NewHandler(noopHandler{}, WithExtractor(extract))), ctxWithFourAttrs, nil},
		{
			"TwoExtractors_Ctx0_Rec0", slog.New(NewHandler(noopHandler{}, WithExtractor(extract), WithExtractor(extractMore))),
			testing.TB.Context, nil,
		},
		{"Named_Rec2", Named(slog.New(noopHandler{}), "gateway"), testing.TB.Context, rec10[:2]},
	} {
		b.Run(bc.name, func(b *testing.B) {
			ctx := bc.ctx(b)
			b.ReportAllocs()
			for b.Loop() {
				bc.log.LogAttrs(ctx, slog.LevelInfo, "m", bc.rec...)
			}
		})
	}
}

func BenchmarkContextWithAttrs(b *testing.B) {
	eight := make([]slog.Attr, 8)
	for i := range eight {
		eight[i] = slog.Int("n"+strconv.Itoa(i), i)
	}

	for _, bc := range []struct {
		name string
		base context.Context
	}{
		{"Empty_Add2", b.Context()},
		{"Has4_Add2", ctxWithFourAttrs(b)},
		{"Has8_Add2", ContextWithAttrs(b.Context(), eight...)},
	} {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				ContextWithAttrs(bc.base, slog.String("path", "/v1"), slog.Int("status", 200))
			}
		})
	}
}
