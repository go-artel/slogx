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
  record through without a single allocation.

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

### Context attributes — `ContextWithAttrs` / `ContextAttrs`

`ContextWithAttrs` returns a context carrying the given attributes appended to those already
carried by `ctx`. When a key repeats, the last occurrence wins, so a later layer overrides an
earlier value under the same name. `ContextAttrs` returns a copy of what the context carries.

```go
ctx := slogx.ContextWithAttrs(context.Background(),
	slog.String("request_id", "abc"),
	slog.String("tenant", "acme"),
)
ctx = slogx.ContextWithAttrs(ctx, slog.String("tenant", "globex")) // overrides "tenant"

slogx.ContextAttrs(ctx) // [request_id=abc tenant=globex]
```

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
with `Logger.With` on the wrapped logger shadow the same way. (Attributes bound to the inner
handler *before* `slogx.NewHandler` wrapped it are invisible to this check — wrap first, bind
after.)

Context attributes are appended at `Handle` time, so after `WithGroup` they nest **inside** the
open group rather than at the top level — on grouped loggers that need them at the root, pass the
group as an explicit `slog.Group(...)` attr instead of `WithGroup`.

This is the one mechanism there is — there is no call-site variant to choose or combine. A logger
you received from elsewhere becomes context-aware the same way:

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
unstamped.

Call `Named` before `WithGroup` — the attribute is appended at `Handle` time and nests inside an
open group.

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
`int64`). Registering a type that could never match panics at construction — an interface type,
or a type `slog` converts before a handler runs (`int`, `float32`, `[]slog.Attr`, ...).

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

Masks the value of every matching attribute key as `"***"`, at any nesting depth — including
groups produced by a `LogValuer` or a codec. A matching key is masked before its value is
resolved or encoded, so no rendering can resurface it; a group under a matching key is masked
whole.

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
duplicate keys at one level collapse to the last value; the `Recorder` is safe for concurrent
use and offers `All`/`Len`/`Reset`/`FilterMessage`/`FilterLevel`/`FilterAttr`.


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
