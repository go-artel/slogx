package slogx

import "log/slog"

// Error returns an attribute holding err under the conventional "error" key.
// On a nil err it returns the zero Attr, which handlers discard, so call sites
// need no nil guard.
func Error(err error) slog.Attr {
	if err == nil {
		return slog.Attr{}
	}

	return slog.Any("error", err)
}
