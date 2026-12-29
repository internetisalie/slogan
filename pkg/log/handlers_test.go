package log

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

type mapEnv struct {
	vars map[string]string
}

func (m *mapEnv) Getenv(key string) string {
	return m.vars[key]
}

func (m *mapEnv) Setenv(key, value string) error {
	if m.vars == nil {
		m.vars = make(map[string]string)
	}
	m.vars[key] = value
	return nil
}

func TestNewConsoleHandler_InvalidFormat(t *testing.T) {
	oldEnv := env
	defer func() { env = oldEnv }()

	m := &mapEnv{
		vars: map[string]string{
			"LOG_FORMAT": "invalid-format-123",
		},
	}
	env = m

	// This should trigger the fallback and log an error to StandardLogger
	h := NewConsoleHandler(&slog.HandlerOptions{}, nil, "")
	assert.NotNil(t, h)

	// It should have reset the env var in our mock
	assert.Equal(t, FormatDefault, m.vars["LOG_FORMAT"])
}

func TestRegisterRemoteHandlerFactory(t *testing.T) {
	called := false
	RegisterRemoteHandlerFactory(func() slog.Handler {
		called = true
		return slog.Default().Handler()
	})

	h := NewRemoteHandler()
	assert.NotNil(t, h)
	// Trigger the proxy
	h.Enabled(context.Background(), slog.LevelInfo)
	assert.True(t, called)
}

// remoteSink registers a remote handler that writes to the returned buffer.
func remoteSink() *bytes.Buffer {
	out := &bytes.Buffer{}
	handler := slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug})
	RegisterRemoteHandlerFactory(func() slog.Handler { return handler })
	return out
}

func TestPackageLoggerFollowsAReplacedRemoteFactory(t *testing.T) {
	restoreRootAfterTest(t)
	ConfigureRoot(io.Discard)
	logger := NewPackageLogger()
	grouped := logger.WithGroup("request")

	first := remoteSink()
	logger.Info("one")
	grouped.Info("one grouped", "id", 1)
	second := remoteSink()
	logger.Info("two")
	grouped.Info("two grouped", "id", 2)

	assert.Contains(t, first.String(), "msg=one")
	assert.Contains(t, first.String(), "request.id=1")
	assert.NotContains(t, first.String(), "two")
	assert.Contains(t, second.String(), "msg=two logger=slogan.pkg.log\n")
	assert.Contains(t, second.String(), "logger=slogan.pkg.log request.id=2\n")
}

func TestPackageLoggerStopsAtAnUnregisteredRemoteFactory(t *testing.T) {
	restoreRootAfterTest(t)
	ConfigureRoot(io.Discard)
	logger := NewPackageLogger()

	remote := remoteSink()
	logger.Info("one")
	RegisterRemoteHandlerFactory(nil)
	logger.Info("two")

	assert.Contains(t, remote.String(), "msg=one")
	assert.NotContains(t, remote.String(), "msg=two")
}
