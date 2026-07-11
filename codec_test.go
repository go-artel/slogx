package slogx

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type deviceID struct {
	vendor string
	serial string
}

type valuedID struct{}

func (valuedID) LogValue() slog.Value {
	return slog.StringValue("own-rendering")
}

func TestWithCodecRendersRegisteredType(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(id deviceID) slog.Value {
			return slog.StringValue(id.vendor + "-" + id.serial)
		})))

	log.InfoContext(t.Context(), "seen", slog.Any("device", deviceID{vendor: "hik", serial: "42"}))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "hik-42", got["device"])
}

func TestWithCodecRecursesIntoGroups(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(id deviceID) slog.Value {
			return slog.StringValue(id.vendor + "-" + id.serial)
		})))

	log.InfoContext(t.Context(), "seen",
		slog.Group("event", slog.Any("device", deviceID{vendor: "hik", serial: "42"})))

	got := decodeLine(t, buf.Bytes())
	group, ok := got["event"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "hik-42", group["device"])
}

func TestWithCodecDoesNotOverrideLogValuer(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(valuedID) slog.Value {
			return slog.StringValue("codec-rendering")
		})))

	log.InfoContext(t.Context(), "seen", slog.Any("id", valuedID{}))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "own-rendering", got["id"], "a type's own LogValuer wins over a codec")
}

func TestWithRedactMasksKey(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("password", "token")))

	log.InfoContext(t.Context(), "login",
		slog.String("user", "bob"),
		slog.String("password", "hunter2"),
		slog.Group("auth", slog.String("token", "abc")))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "bob", got["user"])
	assert.Equal(t, "***", got["password"])
	group, ok := got["auth"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "***", group["token"], "redaction reaches nested attributes")
	assert.NotContains(t, buf.String(), "hunter2")
}

func TestWithRedactMasksContextAndBoundAttrs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("token"))).
		With(slog.String("token", "bound-secret"))

	ctx := ContextWithAttrs(t.Context(), slog.String("token", "ctx-secret"))
	log.InfoContext(ctx, "hello")

	out := buf.String()
	assert.NotContains(t, out, "bound-secret", "With-bound attrs are redacted")
	assert.NotContains(t, out, "ctx-secret", "context attrs are redacted")
}

func TestWithRedactWinsOverCodec(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(id deviceID) slog.Value {
			return slog.StringValue(id.vendor + "-" + id.serial)
		}),
		WithRedact("device")))

	log.InfoContext(t.Context(), "seen", slog.Any("device", deviceID{vendor: "hik", serial: "42"}))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "***", got["device"], "redaction runs after codecs")
}

func TestWithRedactMasksGroupKey(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("credentials")))

	log.InfoContext(t.Context(), "login",
		slog.Group("credentials", slog.String("user", "bob"), slog.String("password", "hunter2")))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "***", got["credentials"], "a group under a redacted key is masked whole")
	assert.NotContains(t, buf.String(), "hunter2")
}

type credentials struct{}

func (credentials) LogValue() slog.Value {
	return slog.GroupValue(slog.String("password", "hunter2"))
}

func TestWithRedactReachesResolvedLogValuer(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil), WithRedact("password")))

	log.InfoContext(t.Context(), "login", slog.Any("creds", credentials{}))

	got := decodeLine(t, buf.Bytes())
	group, ok := got["creds"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "***", group["password"], "redaction reaches groups produced by a LogValuer")
	assert.NotContains(t, buf.String(), "hunter2")
}

func TestWithRedactReachesCodecOutput(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, nil),
		WithCodec(func(id deviceID) slog.Value {
			return slog.GroupValue(slog.String("serial", id.serial))
		}),
		WithRedact("serial")))

	log.InfoContext(t.Context(), "seen", slog.Any("device", deviceID{vendor: "hik", serial: "42"}))

	got := decodeLine(t, buf.Bytes())
	group, ok := got["device"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "***", group["serial"], "a codec rendering cannot resurface a masked key")
}

func TestWithCodecPanicsOnInterfaceType(t *testing.T) {
	assert.Panics(t, func() {
		WithCodec(func(err error) slog.Value { return slog.StringValue(err.Error()) })
	}, "an interface codec can never match and must fail loudly at construction")
}

func TestSecretRendersMasked(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))

	log.InfoContext(t.Context(), "login", slog.Any("password", Secret("hunter2")))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "***", got["password"])
	assert.NotContains(t, buf.String(), "hunter2")
}
