package slogx

import (
	"bytes"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestErrorAttr(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))

	log.InfoContext(t.Context(), "failed", Error(errors.New("boom")))

	got := decodeLine(t, buf.Bytes())
	assert.Equal(t, "boom", got["error"])
}

func TestErrorAttrNil(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))

	log.InfoContext(t.Context(), "fine", Error(nil))

	got := decodeLine(t, buf.Bytes())
	assert.NotContains(t, got, "error", "nil error must not emit an attribute")
	assert.NotContains(t, got, "", "nil error must not emit an empty-key attribute")
}
