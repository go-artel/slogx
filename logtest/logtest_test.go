package logtest_test

import (
	"log/slog"
	"maps"
	"sync"
	"testing"
	"testing/slogtest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/go-artel/slogx/logtest"
)

func TestRecorderCapturesEntries(t *testing.T) {
	log, rec := logtest.New()

	log.Info("served", slog.String("request_id", "abc"), slog.Int("status", 200))
	log.Warn("slow")

	require.Equal(t, 2, rec.Len())

	all := rec.All()
	assert.Equal(t, slog.LevelInfo, all[0].Level)
	assert.Equal(t, "served", all[0].Message)
	assert.Equal(t, "abc", all[0].Attrs["request_id"])
	assert.Equal(t, int64(200), all[0].Attrs["status"])

	assert.Equal(t, slog.LevelWarn, all[1].Level)
	assert.Equal(t, "slow", all[1].Message)
}

func TestRecorderNestsGroups(t *testing.T) {
	log, rec := logtest.New()

	log.Info("req", slog.Group(
		"request",
		slog.String("method", "GET"),
		slog.Int("status", 204),
	))

	entry := rec.All()[0]
	req, ok := entry.Attr("request")
	require.True(t, ok)

	m, ok := req.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "GET", m["method"])
	assert.Equal(t, int64(204), m["status"])
}

func TestRecorderWithAttrsAndGroup(t *testing.T) {
	log, rec := logtest.New()

	log.With(slog.String("service", "gateway")).
		WithGroup("http").
		Info("hit", slog.String("path", "/v1"))

	entry := rec.All()[0]
	assert.Equal(t, "gateway", entry.Attrs["service"])

	http, ok := entry.Attr("http")
	require.True(t, ok)
	m, ok := http.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "/v1", m["path"])
}

func TestRecorderFilters(t *testing.T) {
	log, rec := logtest.New()

	log.Info("a", slog.String("request_id", "r1"))
	log.Error("b", slog.String("request_id", "r2"))
	log.Info("a", slog.String("request_id", "r3"))

	assert.Len(t, rec.FilterMessage("a"), 2)
	assert.Len(t, rec.FilterLevel(slog.LevelError), 1)

	byAttr := rec.FilterAttr("request_id", "r2")
	require.Len(t, byAttr, 1)
	assert.Equal(t, "b", byAttr[0].Message)

	atLeastWarn := rec.Filter(func(e logtest.Entry) bool { return e.Level >= slog.LevelWarn })
	require.Len(t, atLeastWarn, 1)
	assert.Equal(t, "b", atLeastWarn[0].Message)
}

func TestRecorderFilterReachesGroupMembers(t *testing.T) {
	log, rec := logtest.New()

	log.Info("a", slog.Group("http", slog.String("path", "/v1")))
	log.Info("b", slog.Group("http", slog.String("path", "/v2")))

	got := rec.Filter(func(e logtest.Entry) bool {
		http, ok := e.Attrs["http"].(map[string]any)
		return ok && http["path"] == "/v2"
	})
	require.Len(t, got, 1)
	assert.Equal(t, "b", got[0].Message)
}

func TestRecorderReset(t *testing.T) {
	log, rec := logtest.New()

	log.Info("first")
	require.Equal(t, 1, rec.Len())

	rec.Reset()
	assert.Equal(t, 0, rec.Len())
	assert.Empty(t, rec.All())
}

func TestNewAtGatesByLevel(t *testing.T) {
	log, rec := logtest.NewAt(slog.LevelWarn)

	log.Info("dropped")
	log.Debug("dropped too")
	log.Warn("kept")
	log.Error("kept too")

	all := rec.All()
	require.Len(t, all, 2)
	assert.Equal(t, "kept", all[0].Message)
	assert.Equal(t, "kept too", all[1].Message)
}

func TestLogValuerResolved(t *testing.T) {
	log, rec := logtest.New()

	log.Info("v", slog.Any("info", valuer{}))

	entry := rec.All()[0]
	m, ok := entry.Attrs["info"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "ok", m["kind"])
}

type valuer struct{}

func (valuer) LogValue() slog.Value {
	return slog.GroupValue(slog.String("kind", "ok"))
}

func TestSlogtestCompliance(t *testing.T) {
	log, rec := logtest.New()

	err := slogtest.TestHandler(log.Handler(), func() []map[string]any {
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
}

func TestRecorderElidesEmptyGroups(t *testing.T) {
	log, rec := logtest.New()

	log.WithGroup("http").WithGroup("req").Info("hit")

	_, ok := rec.All()[0].Attr("http")
	assert.False(t, ok, "a group with no attributes must not appear, as stdlib handlers elide it")
}

func TestRecorderKeepsEmptyKeyAttr(t *testing.T) {
	log, rec := logtest.New()

	log.Info("m", slog.String("", "x"))

	v, ok := rec.All()[0].Attr("")
	require.True(t, ok, "an empty key with a non-empty value is real output")
	assert.Equal(t, "x", v)
}

func TestFilterAttrUncomparableValues(t *testing.T) {
	log, rec := logtest.New()

	log.Info("m", slog.Any("ids", []int64{1, 2}))

	entries := rec.FilterAttr("ids", []int64{1, 2})
	require.Len(t, entries, 1, "slice values must match instead of panicking")
}

type counterValuer struct{ n *int }

func (c counterValuer) LogValue() slog.Value {
	*c.n++
	return slog.IntValue(*c.n)
}

func TestHandlerWithAttrsEmptyReturnsSame(t *testing.T) {
	log, _ := logtest.New()
	h := log.Handler()

	// slog.Logger.With short-circuits on no args, so exercise the handler directly.
	assert.Same(t, h, h.WithAttrs(nil), "binding no attrs must return the same handler")
}

func TestHandlerWithGroupEmptyReturnsSame(t *testing.T) {
	log, _ := logtest.New()
	h := log.Handler()

	// slog.Logger.WithGroup short-circuits on an empty name, so call the handler directly.
	assert.Same(t, h, h.WithGroup(""), "an empty group name must return the same handler")
}

func TestRecorderElidesNamedGroupWithNoEffectiveMembers(t *testing.T) {
	log, rec := logtest.New()

	// slog's GroupValue drops fully-empty groups before the handler sees them,
	// but a group whose sole member is a zero Attr survives to Handle. That
	// member writes nothing, so the group resolves to no keys and must be elided.
	log.Info("m", slog.Group("outer", slog.Attr{}))

	_, ok := rec.All()[0].Attr("outer")
	assert.False(t, ok, "a named group whose members all produce nothing must be elided")
}

func TestRecorderConcurrentUse(t *testing.T) {
	log, rec := logtest.New()

	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 100 {
				log.Info("m", slog.Int("n", i*1000+j))
			}
		}()
	}
	// A goroutine mutating returned entries and another filtering must not
	// race or observe each other — All hands out isolated copies.
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 50 {
			if entries := rec.All(); len(entries) > 0 {
				delete(entries[0].Attrs, "n")
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 50 {
			rec.FilterAttr("n", int64(1))
		}
	}()
	wg.Wait()

	assert.Equal(t, 400, rec.Len())
}

func TestRecorderAllReturnsIsolatedCopies(t *testing.T) {
	log, rec := logtest.New()

	log.Info("m", slog.String("request_id", "abc"), slog.Group("http", slog.String("path", "/v1")))

	first := rec.All()
	delete(first[0].Attrs, "request_id")
	group, ok := first[0].Attrs["http"].(map[string]any)
	require.True(t, ok)
	delete(group, "path")

	entry := rec.All()[0]
	assert.Equal(t, "abc", entry.Attrs["request_id"], "mutating a returned entry must not corrupt the recorder")
	http, ok := entry.Attrs["http"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "/v1", http["path"], "nested group maps are copies too")
}

func TestWithAttrsResolvesGroupMembersOnce(t *testing.T) {
	n := 0
	log, rec := logtest.New()

	l := log.With(slog.Group("g", slog.Any("n", counterValuer{n: &n})))
	l.Info("a")
	l.Info("b")

	all := rec.All()
	first, _ := all[0].Attr("g")
	second, _ := all[1].Attr("g")
	assert.Equal(t, first, second, "a LogValuer nested in a bound group resolves once at binding time")
	assert.Equal(t, 1, n)
}

func TestWithAttrsResolvesOnce(t *testing.T) {
	n := 0
	log, rec := logtest.New()

	l := log.With("n", counterValuer{n: &n})
	l.Info("a")
	l.Info("b")

	all := rec.All()
	first, _ := all[0].Attr("n")
	second, _ := all[1].Attr("n")
	assert.Equal(t, first, second, "a WithAttrs-bound LogValuer resolves once at binding time")
	assert.Equal(t, 1, n)
}

func TestNewAtFollowsLevelVar(t *testing.T) {
	var level slog.LevelVar
	level.Set(slog.LevelWarn)
	log, rec := logtest.NewAt(&level)

	log.Info("dropped")
	level.Set(slog.LevelInfo)
	log.Info("kept")

	all := rec.All()
	require.Len(t, all, 1)
	assert.Equal(t, "kept", all[0].Message, "the level is consulted per call, not captured at construction")
}

func TestRecorderCollapsesDuplicateKeysToLast(t *testing.T) {
	log, rec := logtest.New()

	log.Info("m", slog.String("k", "first"), slog.String("k", "last"))

	all := rec.All()
	require.Len(t, all, 1)
	assert.Equal(t, map[string]any{"k": "last"}, all[0].Attrs)
}

func TestRecorderWidensScalars(t *testing.T) {
	log, rec := logtest.New()

	log.Info("m", slog.Int("status", 200), slog.Any("ratio", float32(0.5)), slog.Any("small", uint8(7)))

	all := rec.All()
	require.Len(t, all, 1)
	assert.Equal(t, map[string]any{"status": int64(200), "ratio": float64(0.5), "small": uint64(7)}, all[0].Attrs,
		"values are stored as slog resolves them, so FilterAttr must compare against the widened type")
	assert.Empty(t, rec.FilterAttr("status", 200))
	assert.Len(t, rec.FilterAttr("status", int64(200)), 1)
}
