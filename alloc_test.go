// Race instrumentation allocates on its own, so the budgets below hold only
// in uninstrumented builds; `make test` runs this file in a separate no-race
// pass.
//go:build !race

package slogx

import (
	"context"
	"log/slog"
	"testing"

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
