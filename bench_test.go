package slogx

import (
	"context"
	"io"
	"log/slog"
	"testing"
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
