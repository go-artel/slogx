// Package slogx extends the standard library log/slog with context-scoped
// attributes and attribute rewriting, depending only on the standard library.
//
// Context attributes: ContextWithAttrs carries slog.Attr values in a
// context.Context and Handler (or With, at the call site) enriches log records
// with them, so cross-cutting fields (request_id, trace_id, ...) attach to
// every log line without threading them through every call.
//
// Attribute rewriting: WithCodec gives foreign types a canonical log rendering
// at one place, WithRedact and Secret mask sensitive values, and Named stamps
// records with a dot-chained logger name.
//
// The logtest subpackage records emitted entries in memory so tests assert on
// log output instead of parsing it.
package slogx
