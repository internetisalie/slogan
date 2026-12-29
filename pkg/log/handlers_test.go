package log

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"sync"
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
	restoreRootAfterTest(t)
	called := false
	RegisterRemoteHandlerFactory(func() slog.Handler {
		called = true
		return slog.NewTextHandler(io.Discard, nil)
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

// remoteJSONSink registers a JSON remote handler, without times, that writes to the returned buffer.
func remoteJSONSink() *bytes.Buffer {
	out := &bytes.Buffer{}
	handler := slog.NewJSONHandler(out, &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) == 0 && a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}})
	RegisterRemoteHandlerFactory(func() slog.Handler { return handler })
	return out
}

func TestRemoteHandlerReceivesBindingsAsMade(t *testing.T) {
	restoreRootAfterTest(t)
	remote := remoteJSONSink()
	ConfigureRoot(io.Discard)

	NewPackageLogger().WithGroup("request").With("id", 1).Info("grouped", "method", "POST")
	assert.Equal(t, `{"level":"INFO","msg":"grouped","logger":"slogan.pkg.log","request":{"id":1,"method":"POST"}}`+"\n", remote.String())

	remote.Reset()
	NewPackageLogger().With("id", 1).With("id", 2).Info("repeated")
	assert.Equal(t, `{"level":"INFO","msg":"repeated","logger":"slogan.pkg.log","id":1,"id":2}`+"\n", remote.String())
}

func TestRemoteProxySiblingsKeepTheirOwnBindings(t *testing.T) {
	restoreRootAfterTest(t)
	remote := remoteJSONSink()
	// Three bindings leave spare capacity in a slice grown by append.
	parent := slog.New(NewRemoteHandler()).With("a", 1).With("b", 2).With("c", 3)
	first, second := parent.With("first", 1), parent.With("second", 2)
	outer, inner := parent.WithGroup("outer"), parent.WithGroup("inner")

	first.Info("attrs")
	second.Info("attrs")
	assert.Equal(t, `{"level":"INFO","msg":"attrs","a":1,"b":2,"c":3,"first":1}`+"\n"+
		`{"level":"INFO","msg":"attrs","a":1,"b":2,"c":3,"second":2}`+"\n", remote.String())

	remote.Reset()
	outer.Info("group", "id", 1)
	inner.Info("group", "id", 2)
	assert.Equal(t, `{"level":"INFO","msg":"group","a":1,"b":2,"c":3,"outer":{"id":1}}`+"\n"+
		`{"level":"INFO","msg":"group","a":1,"b":2,"c":3,"inner":{"id":2}}`+"\n", remote.String())
}

// The race detector is this test's check.
func TestRemoteFactoryChangesWhileGoroutinesLog(t *testing.T) {
	restoreRootAfterTest(t)
	ConfigureRoot(io.Discard)
	logger := NewPackageLogger().WithGroup("request").With("id", 1)
	handler := slog.NewTextHandler(io.Discard, nil)
	const workers = 4
	var wg sync.WaitGroup
	wg.Add(workers)
	start := make(chan struct{})
	for range workers {
		go emitConcurrently(&wg, start, logger)
	}
	close(start)
	for range concurrentEmissions {
		RegisterRemoteHandlerFactory(func() slog.Handler { return handler })
		RegisterRemoteHandlerFactory(nil)
	}
	wg.Wait()
}
