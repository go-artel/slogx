package slogx_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/go-artel/slogx"
)

// stdoutHandler returns a JSON handler with the time attribute dropped, so
// example output is deterministic.
func stdoutHandler() slog.Handler {
	return slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && a.Key == slog.TimeKey {
				return slog.Attr{}
			}

			return a
		},
	})
}

func ExampleNewHandler() {
	log := slog.New(slogx.NewHandler(stdoutHandler()))

	ctx := slogx.ContextWithAttrs(context.Background(), slog.String("request_id", "abc"))
	log.InfoContext(ctx, "handled")
	// Output: {"level":"INFO","msg":"handled","request_id":"abc"}
}

func ExampleContextWithAttrs() {
	ctx := slogx.ContextWithAttrs(context.Background(),
		slog.String("request_id", "abc"),
		slog.String("tenant", "acme"),
	)
	ctx = slogx.ContextWithAttrs(ctx, slog.String("request_id", "xyz")) // overrides "request_id"

	fmt.Println(slogx.ContextAttrs(ctx))
	fmt.Println(slogx.ContextAttrs(slogx.ContextWithoutAttrs(ctx, "tenant")))
	// Output:
	// [tenant=acme request_id=xyz]
	// [request_id=xyz]
}

func ExampleWithExtractor() {
	// A stand-in for a tracing extractor: it reads a value that some other
	// layer put into the context under its own key.
	type requestKey struct{}
	extract := func(ctx context.Context) []slog.Attr {
		id, ok := ctx.Value(requestKey{}).(string)
		if !ok {
			return nil
		}

		return []slog.Attr{slog.String("request_id", id)}
	}

	log := slog.New(slogx.NewHandler(stdoutHandler(), slogx.WithExtractor(extract)))

	ctx := context.WithValue(context.Background(), requestKey{}, "abc")
	log.InfoContext(ctx, "handled")
	// Output: {"level":"INFO","msg":"handled","request_id":"abc"}
}

func ExampleNamed() {
	log := slogx.Named(slog.New(stdoutHandler()), "gateway")
	sub := slogx.Named(log, "isapi")

	sub.Info("connected")
	// Output: {"level":"INFO","msg":"connected","logger":"gateway.isapi"}
}

func ExampleWithCodec() {
	type userID uint64

	log := slog.New(slogx.NewHandler(stdoutHandler(),
		slogx.WithCodec(func(id userID) slog.Value {
			return slog.Uint64Value(uint64(id))
		})))

	log.Info("seen", slog.Any("user", userID(42)))
	// Output: {"level":"INFO","msg":"seen","user":42}
}

func ExampleWithCodec_nativeKind() {
	// time.Duration reaches a handler as slog.KindDuration, not as its dynamic
	// type; the codec matches the kind, so every duration renders through it.
	log := slog.New(slogx.NewHandler(stdoutHandler(),
		slogx.WithCodec(func(d time.Duration) slog.Value {
			return slog.StringValue(d.String())
		})))

	log.Info("done", slog.Duration("elapsed", 1500*time.Millisecond))
	// Output: {"level":"INFO","msg":"done","elapsed":"1.5s"}
}

func ExampleWithRedact() {
	log := slog.New(slogx.NewHandler(stdoutHandler(), slogx.WithRedact("password")))

	log.Info("login", slog.String("user", "bob"), slog.String("password", "hunter2"))
	// Output: {"level":"INFO","msg":"login","user":"bob","password":"***"}
}

func ExampleSecret() {
	log := slog.New(stdoutHandler())

	log.Info("login", slog.Any("password", slogx.Secret("hunter2")))
	// Output: {"level":"INFO","msg":"login","password":"***"}
}

func ExampleError() {
	log := slog.New(stdoutHandler())

	log.Info("failed", slogx.Error(errors.New("boom")))
	log.Info("fine", slogx.Error(nil))
	// Output:
	// {"level":"INFO","msg":"failed","error":"boom"}
	// {"level":"INFO","msg":"fine"}
}
