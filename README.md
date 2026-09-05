# slogx

[![CI](https://github.com/go-artel/slogx/actions/workflows/ci.yml/badge.svg)](https://github.com/go-artel/slogx/actions/workflows/ci.yml)
[![Coverage Status](https://coveralls.io/repos/github/go-artel/slogx/badge.svg?branch=main)](https://coveralls.io/github/go-artel/slogx?branch=main)
[![Go Reference](https://pkg.go.dev/badge/github.com/go-artel/slogx.svg)](https://pkg.go.dev/github.com/go-artel/slogx)
[![Go Report Card](https://goreportcard.com/badge/github.com/go-artel/slogx)](https://goreportcard.com/report/github.com/go-artel/slogx)
[![Go version](https://img.shields.io/github/go-mod/go-version/go-artel/slogx)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

A thin layer over the standard library `log/slog` — context-scoped attributes, component names,
per-type rendering, and secret redaction, with zero dependencies and no new logger type.

`slogx` carries `slog.Attr` values in a `context.Context` and enriches log records with them, so
cross-cutting fields (`request_id`, `trace_id`, ...) attach to every log line without threading
them through every call.

## Philosophy

- **Not a logging framework.** `slogx` adds the few pieces `log/slog` left out and stops there.
  You keep writing `log.InfoContext(ctx, ...)` — there is nothing new to learn at the call site.
- **Plain `*slog.Logger` everywhere.** No wrapper type to thread through your code and no
  interface to depend on: `slogx` is a handler decorator plus a few helpers over the stdlib
  logger, so it composes with any handler and slips into an existing codebase one call site at a
  time — and back out just as easily.
- **Zero dependencies.** The library imports only the standard library (`testify` is test-only),
  so it adds nothing to your dependency tree and nothing to audit.
- **Honors the `slog.Handler` contract.** Values are resolved, empty groups elided, zero attrs
  discarded, records cloned before mutation — verified against `testing/slogtest`, so `slogx`
  behaves exactly like the handlers it wraps.
- **Cheap on the hot path.** A log call with no context attributes and no options passes the
  record through without a single allocation — and so does one whose configured codecs and
  redaction touch no attribute.

## Install

```bash
go get github.com/go-artel/slogx
```

Requires Go 1.24 or newer.

## Quick start

```go
package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/go-artel/slogx"
)

func main() {
	base := slog.NewJSONHandler(os.Stdout, nil)
	log := slog.New(slogx.NewHandler(base))

	ctx := slogx.ContextWithAttrs(context.Background(), slog.String("request_id", "abc"))
	log.InfoContext(ctx, "handled") // ...,"request_id":"abc"
}
```

## Features

### Context attributes — `ContextWithAttrs` / `ContextWithoutAttrs` / `ContextAttrs`

`ContextWithAttrs` returns a context carrying the given attributes appended to those already
carried by `ctx`. When a key repeats, the last occurrence wins, so a later layer overrides an
earlier value under the same name; the survivor keeps its later position, so an override also
moves the key toward the end of the output order. `ContextWithoutAttrs` drops keys, since an
override alone never removes one. `ContextAttrs` returns a copy of what the context carries.

```go
ctx := slogx.ContextWithAttrs(context.Background(),
	slog.String("request_id", "abc"),
	slog.String("tenant", "acme"),
)
ctx = slogx.ContextWithAttrs(ctx, slog.String("request_id", "xyz")) // overrides "request_id"

slogx.ContextAttrs(ctx)                                      // [tenant=acme request_id=xyz]
slogx.ContextAttrs(slogx.ContextWithoutAttrs(ctx, "tenant")) // [request_id=xyz]
```

A zero `Attr` (what `Error(nil)` returns) is discarded. Members of an inline group —
`slog.Group("", ...)`, which `slog` flattens into the current level — compete by key like direct
attributes. Values are stored as given: a `LogValuer` is resolved on every record the context
reaches, not once when stamped.

### Handler-side enrichment — `NewHandler`

A `slog.Handler` decorator that appends `ContextAttrs(ctx)` to every record. Install it once,
wrapping the **root** of the handler chain, and every log call enriches from context
automatically.

```go
log := slog.New(slogx.NewHandler(slog.NewJSONHandler(os.Stdout, nil)))

ctx := slogx.ContextWithAttrs(context.Background(), slog.String("request_id", "abc"))
log.InfoContext(ctx, "handled") // {...,"msg":"handled","request_id":"abc"}
```

When a call-site attribute and a context attribute share a key, the explicit call-site value
wins — the context-carried one is skipped, never emitted as a duplicate key. Attributes bound
with `Logger.With` on the wrapped logger shadow the same way, and members of inline groups
(`slog.Group("", ...)`) count as keys at their own level on both sides. Shadowing compares
whole attributes by key: a group under a shadowed key is skipped whole, its members are not
merged — the same rule a repeated key follows in `ContextWithAttrs`. Attributes bound to the
inner handler *before* `slogx.NewHandler` wrapped it are invisible to the handler entirely —
neither shadowed, redacted, nor encoded — so wrap first, bind after.

Context attributes are appended at `Handle` time, so after `WithGroup` they nest **inside** the
open group rather than at the top level — on grouped loggers that need them at the root, pass the
group as an explicit `slog.Group(...)` attr instead of `WithGroup`.

This is the one mechanism there is — there is no call-site variant to choose or combine. A logger
you received from elsewhere becomes context-aware the same way — attributes already bound on it
stay as they are, outside the handler's reach:

```go
log = slog.New(slogx.NewHandler(log.Handler()))
```

### Context extractors — `WithExtractor`

`ContextWithAttrs` covers values *you* stamp into the context. `WithExtractor` covers values that
already live there under someone else's key — an OpenTelemetry span, a request-scoped principal.
The handler calls the extractor on every record and appends whatever it returns, so correlation
fields attach to every log line with no middleware stamping and no call-site discipline. `slogx`
stays dependency-free: the extractor closes over the dependency in **your** module.

```go
log := slog.New(slogx.NewHandler(base, slogx.WithExtractor(traceFields)))

// traceFields lives in your module — the otel import stays there.
func traceFields(ctx context.Context) []slog.Attr {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return nil
	}

	return []slog.Attr{
		slog.String("trace_id", sc.TraceID().String()),
		slog.String("span_id", sc.SpanID().String()),
	}
}
```

Precedence on a key conflict: an explicit attribute (call-site or bound via `Logger.With`) wins,
then the extractor (it reads the context at `Handle` time, so its value is fresher than a
stamped one), then `ContextWithAttrs`-accumulated attributes; an extractor registered later wins
over an earlier one. A single key is emitted either way — never a duplicate. Redaction and
codecs apply to extracted attributes like to any others.

### Error attribute — `Error`

Puts an error under the conventional `"error"` key. A nil error yields the zero `Attr`, which
handlers discard, so call sites need no nil guard.

```go
if err := svc.Do(ctx); err != nil {
	log.ErrorContext(ctx, "do failed", slogx.Error(err)) // ...,"error":"connection refused"
}
```

### Component names — `Named`

Stamps every record with a `logger` attribute. Nesting chains segments with a dot, so a
subsystem extends its parent's name instead of shadowing it.

```go
gw := slogx.Named(log, "gateway")
gw.Info("up")                          // ...,"logger":"gateway"

isapi := slogx.Named(gw, "isapi")
isapi.Info("connected")                // ...,"logger":"gateway.isapi"
```

Chaining sees through decorators exposing `Unwrap() slog.Handler` (like the one `NewHandler`
returns). Under an opaque decorator the parent name is unreadable — the outer name alone is
stamped, never a duplicate key — and a record already carrying a `logger` attribute (from an
outer `Named` logger, an explicit call-site attr, or one bound via `Logger.With`) passes through
unstamped. A `logger` attr bound on an opaque handler *before* `Named` wrapped it is the one
case the stamp cannot see. `LoggerName(log)` reads the accumulated name back.

The key and the dot separator are fixed; rename them with the sink handler's `ReplaceAttr`. Call
`Named` before `WithGroup` — the attribute is appended at `Handle` time and nests inside an open
group.

### Rendering foreign types — `WithCodec`

Registers a rendering for a foreign type (one that cannot implement `slog.LogValuer` itself),
applied wherever an attribute carries that type — logged, context-carried, bound via `With`, or
nested in a group. A type's own `LogValuer` wins over its codec. Configure per handler; there is
no global registry.

Matching depends on how `slog` stores the type. A type stored as `KindAny` matches by exact
dynamic type (no interface or assignability matching). The seven types with a dedicated kind —
`string`, `bool`, `int64`, `uint64`, `float64`, `time.Time`, `time.Duration` — match by kind
instead, since the dynamic type is gone by the time a handler runs: `WithCodec[time.Duration]`
renders every duration, and `WithCodec[int64]` sees every int width (`slog` converts them all to
`int64`). `*T` is a distinct type from `T`: values logged through a pointer need their own
`WithCodec[*T]`. Registering a type that could never match panics at construction — an interface
type, or a type `slog` converts before a handler runs (`int`, `float32`, `[]slog.Attr`, ...) —
and so does a nil function.

The codec runs at `Handle` time on whichever goroutine logs (and from `Logger.With`), so one that
touches shared state must be safe for concurrent use.

A codec's output is final: it is resolved and redaction reaches inside it, but no codec runs on
it again — so a codec can emit a group carrying its own input type (a duration as `{human, ns}`,
say) without recursing. A later registration for the same type or kind replaces the earlier one.

```go
log := slog.New(slogx.NewHandler(
	slog.NewJSONHandler(os.Stdout, nil),
	slogx.WithCodec(func(u uuid.UUID) slog.Value {
		return slog.StringValue(u.String())
	}),
))

log.Info("created", slog.Any("user_id", userID)) // ...,"user_id":"6ba7b810-9dad-..."
```

### Masking by key — `WithRedact`

Masks the value of every matching attribute key as `"***"` — call-site, context, bound, and
members of groups at any depth, including groups a `LogValuer` or a codec produces. A matching
key is masked before its value is resolved or encoded, so no rendering can resurface it; a group
under a matching key is masked whole. The empty key is ignored.

Only attribute keys are matched. A value `slog` stores as `KindAny` — a struct, a map, a slice —
is opaque: its fields are not inspected and the wrapped handler marshals it as is. Give such a
type a `LogValuer` or a codec that renders it as a group, and redaction reaches inside. Masking
by path or pattern is the wrapped handler's `ReplaceAttr` job.

```go
log := slog.New(slogx.NewHandler(
	slog.NewJSONHandler(os.Stdout, nil),
	slogx.WithRedact("password", "token"),
))

log.Info("login", slog.String("user", "bob"), slog.String("password", "hunter2"))
// ...,"user":"bob","password":"***"
```

### Masking at the call site — `Secret`

A call-site mask for any handler: the attribute always renders `"***"` and the value is not
retained.

```go
log.Info("login", slog.Any("password", slogx.Secret(pwd))) // ...,"password":"***"
```

## logtest

`github.com/go-artel/slogx/logtest` is an in-memory `slog.Handler` that records emitted entries
so tests assert on log output instead of parsing it:

```go
log, rec := logtest.New() // records at every level
// or: log, rec := logtest.NewAt(slog.LevelWarn) — records only Warn and above

svc.Do(ctx, log)

entries := rec.FilterMessage("Request failed")
v, ok := entries[0].Attr("request_id")
```

`Entry.Attrs` resolves attributes (including `LogValuer`s and groups) into a nested map, so
duplicate keys at one level collapse to the last value. Scalars are stored as `slog` resolves
them — every signed int width as `int64`, unsigned as `uint64`, `float32` as `float64` — so
compare against the widened type. The `Recorder` is safe for concurrent use and offers
`All`/`Len`/`Reset`/`FilterMessage`/`FilterLevel`/`FilterAttr`, plus `Filter` with an arbitrary
predicate for level ranges, message substrings, or keys inside groups.


## Alternatives

- [veqryn/slog-context](https://github.com/veqryn/slog-context) — context attributes plus
  logger-in-context storage and logr interop. `slogx` deliberately does less: attributes only, no
  logger-in-context, zero dependencies — and adds the pieces the others don't have (`Named`
  chains, per-type codecs, redaction, a recording test handler).
- [samber/slog-formatter](https://github.com/samber/slog-formatter) — attribute formatting
  middleware, close to `WithCodec`, as part of a larger middleware ecosystem with its own
  dependencies.

## License

[MIT](LICENSE)
