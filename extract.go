package slogx

import (
	"context"
	"log/slog"
)

// WithExtractor registers a context source: on every record the Handler calls
// extract(ctx) and appends the returned attributes, so a value that lives in
// the context itself — an OpenTelemetry span, a request-scoped principal —
// attaches to every log line without a middleware stamping it. slogx stays
// free of those dependencies: the extractor closes over them in the caller's
// module.
//
// Extractors run after the ContextWithAttrs-accumulated attributes and win
// key conflicts: extract reads the context at Handle time, so its value is
// fresher than one stamped earlier. An explicit attribute — call-site or
// Logger.With-bound — still wins over both, and an extractor registered later
// wins over an earlier one. Returning nil or an empty slice adds nothing.
// Redaction and codecs apply to extracted attributes like to any others. The
// handler only reads the returned slice and does not retain it past the call.
//
// The handler calls extract at Handle time on whichever goroutine logs; an
// extractor that touches shared state must be safe for concurrent use.
//
//	log := slog.New(slogx.NewHandler(base, slogx.WithExtractor(traceFields)))
//
//	// traceFields lives in the caller's module — the otel import stays there.
//	func traceFields(ctx context.Context) []slog.Attr {
//		sc := trace.SpanContextFromContext(ctx)
//		if !sc.IsValid() {
//			return nil
//		}
//
//		return []slog.Attr{
//			slog.String("trace_id", sc.TraceID().String()),
//			slog.String("span_id", sc.SpanID().String()),
//		}
//	}
func WithExtractor(extract func(context.Context) []slog.Attr) Option {
	if extract == nil {
		panic("slogx: WithExtractor: nil extract function")
	}

	return func(c *config) {
		c.extractors = append(c.extractors, extract)
	}
}
