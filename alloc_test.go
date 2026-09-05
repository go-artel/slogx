// Race instrumentation allocates on its own, so the budgets below hold only
// in uninstrumented builds; `make test` runs this file in a separate no-race
// pass.
//go:build !race

package slogx

import (
	"context"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestHandleAllocsPassthroughEmptyContext(t *testing.T) {
	log := slog.New(NewHandler(noopHandler{}))
	ctx := t.Context()

	allocs := testing.AllocsPerRun(200, func() {
		log.LogAttrs(ctx, slog.LevelInfo, "m", slog.String("path", "/v1"))
	})
	assert.Zero(t, allocs, "the empty-context passthrough is allocation-free")
}

func TestHandleAllocsContextAttrsNoRecordAttrs(t *testing.T) {
	log := slog.New(NewHandler(noopHandler{}))
	ctx := ctxWithFourAttrs(t)

	allocs := testing.AllocsPerRun(200, func() {
		log.LogAttrs(ctx, slog.LevelInfo, "m")
	})
	assert.Zero(t, allocs, "appending ctx attrs into the record's inline array is allocation-free")
}

func TestHandleAllocsContextAttrsWithRecordAttrs(t *testing.T) {
	log := slog.New(NewHandler(noopHandler{}))
	ctx := ctxWithFourAttrs(t)

	// 2 record + 4 ctx attrs spill the record's inline array: 1 alloc. With
	// disjoint keys notShadowed must pass the ctx slice through uncopied.
	allocs := testing.AllocsPerRun(200, func() {
		log.LogAttrs(ctx, slog.LevelInfo, "m", slog.String("path", "/v1"), slog.Int("status", 200))
	})
	assert.LessOrEqual(t, allocs, 1.0, "no-shadowing records must not pay for a filtered copy of the ctx attrs")
}

func TestHandleAllocsExtractorNoConflict(t *testing.T) {
	log := slog.New(NewHandler(noopHandler{}, WithExtractor(func(context.Context) []slog.Attr {
		return []slog.Attr{slog.String("trace_id", "t1"), slog.String("span_id", "s1")}
	})))
	ctx := ctxWithFourAttrs(t)

	// 1 is the extractor's own result slice, 1 the merged ctx+extracted
	// slice, 1 the record spill. The concat+re-dedup machinery (two more
	// allocations) must not run when no key conflicts.
	allocs := testing.AllocsPerRun(200, func() {
		log.LogAttrs(ctx, slog.LevelInfo, "m")
	})
	assert.LessOrEqual(t, allocs, 3.0, "the conflict-free extractor merge is a single append")
}

func TestHandleAllocsBoundKeysNoRecordAttrs(t *testing.T) {
	bound := make([]any, 10)
	for i := range bound {
		bound[i] = slog.String("b"+strconv.Itoa(i), "v")
	}
	log := slog.New(NewHandler(noopHandler{})).With(bound...)
	ctx := ctxWithFourAttrs(t)

	// The shadowing check must not build a lookup set per record: past eight
	// keys such a set spills to the heap on every log call of the logger.
	allocs := testing.AllocsPerRun(200, func() {
		log.LogAttrs(ctx, slog.LevelInfo, "m")
	})
	assert.Zero(t, allocs, "shadowing against many bound keys is allocation-free")
}

func TestHandleAllocsShadowedContextAttr(t *testing.T) {
	log := slog.New(NewHandler(noopHandler{}))
	ctx := ctxWithFourAttrs(t)

	// The one allocation is the filtered copy of the ctx attrs.
	allocs := testing.AllocsPerRun(200, func() {
		log.LogAttrs(ctx, slog.LevelInfo, "m", slog.String("tenant", "call"))
	})
	assert.LessOrEqual(t, allocs, 1.0, "a shadowed key costs the filtered copy and nothing more")
}

func TestHandleAllocsOptionsMiss(t *testing.T) {
	for name, opt := range map[string]Option{
		"redact": WithRedact("password"),
		"codec":  WithCodec(func(d time.Duration) slog.Value { return slog.StringValue(d.String()) }),
	} {
		t.Run(name, func(t *testing.T) {
			log := slog.New(NewHandler(noopHandler{}, opt))
			ctx := t.Context()

			// Nothing matches, so the record must pass through unrebuilt.
			allocs := testing.AllocsPerRun(200, func() {
				log.LogAttrs(ctx, slog.LevelInfo, "m", slog.String("path", "/v1"), slog.Int("status", 200))
			})
			assert.Zero(t, allocs, "a configured option that touches no attribute must cost nothing")
		})
	}
}

func TestHandleAllocsOptionsMissLargeRecord(t *testing.T) {
	log := slog.New(NewHandler(noopHandler{}, WithRedact("password")))
	ctx := t.Context()
	attrs := make([]slog.Attr, 10)
	for i := range attrs {
		attrs[i] = slog.Int("n"+strconv.Itoa(i), i)
	}

	// The one allocation is the record's own spill past its inline array,
	// which the no-option path pays too.
	allocs := testing.AllocsPerRun(200, func() {
		log.LogAttrs(ctx, slog.LevelInfo, "m", attrs...)
	})
	assert.LessOrEqual(t, allocs, 1.0, "an untouched large record must not be rebuilt attribute by attribute")
}

func TestHandleAllocsExtractorOnly(t *testing.T) {
	log := slog.New(NewHandler(noopHandler{}, WithExtractor(func(context.Context) []slog.Attr {
		return []slog.Attr{slog.String("trace_id", "t1"), slog.String("span_id", "s1")}
	})))
	ctx := t.Context()

	// The one allocation is the extractor's own result slice: with no ctx
	// attrs to merge into, the handler uses it as is.
	allocs := testing.AllocsPerRun(200, func() {
		log.LogAttrs(ctx, slog.LevelInfo, "m")
	})
	assert.LessOrEqual(t, allocs, 1.0, "the extractor's result must not be copied when nothing merges into it")
}

func TestContextWithAttrsAllocs(t *testing.T) {
	ctx := ctxWithFourAttrs(t)

	// One allocation for the merged slice, two for context.WithValue (the
	// value boxing and the context itself); the dedup machinery must not run
	// when no key conflicts.
	allocs := testing.AllocsPerRun(200, func() {
		ContextWithAttrs(ctx, slog.String("path", "/v1"), slog.Int("status", 200))
	})
	assert.LessOrEqual(t, allocs, 3.0, "the conflict-free append is a single allocation over context.WithValue's own")
}
