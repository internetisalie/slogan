package log

import (
	"bytes"
	"context"
	"fmt"
	"io"
	stdlog "log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var earlyPackageLogger = NewPackageLogger()

func TestPackageLoggerFollowsDefaultWithOrderedBindings(t *testing.T) {
	restoreRootAfterTest(t)
	var formatted formatCount
	logger := NewPackageLogger(slog.String("first", "a"))
	child := logger.With("second", "b").WithGroup("outer").With("third", "c").
		WithGroup("inner").With("fourth", &formatted)
	for i, origin := range []string{"initial", "replacement", "second-replacement"} {
		var out bytes.Buffer
		slog.SetDefault(textDefault(&out, origin))
		child.Info("one", "record", "e")
		child.Info("two", "record", "f")
		assert.Equal(t, int64(i+1), formatted.Load(), "format the bound value once per default")
		assert.Equal(t, orderedRecords(origin), out.String())
		t.Log(strings.TrimSpace(out.String()))
		out.Reset()
		logger.Info("parent")
		assert.Equal(t, "level=INFO msg=parent origin="+origin+" logger=slogan.pkg.log first=a\n", out.String())
	}
}

type formatCount struct{ atomic.Int64 }

func (c *formatCount) LogValue() slog.Value {
	c.Add(1)
	return slog.StringValue("d")
}

func orderedRecords(origin string) string {
	const shape = "level=INFO msg=%s origin=%s logger=slogan.pkg.log first=a second=b outer.third=c outer.inner.fourth=d outer.inner.record=%s\n"
	return fmt.Sprintf(shape, "one", origin, "e") + fmt.Sprintf(shape, "two", origin, "f")
}

func textDefault(out io.Writer, origin string) *slog.Logger {
	h := slog.NewTextHandler(out, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}})
	return slog.New(h).With("origin", origin)
}

func TestPackageLoggerConcurrentDefaultChanges(t *testing.T) {
	restoreRootAfterTest(t)
	const workers = 4
	a, b := new(bytes.Buffer), new(bytes.Buffer)
	defaults := [2]*slog.Logger{textDefault(a, "a"), textDefault(b, "b")}
	slog.SetDefault(defaults[0])
	logger := NewPackageLogger().WithGroup("request").With("id", "race")
	var wg sync.WaitGroup
	wg.Add(workers + 1)
	start := make(chan struct{})
	go swapDefaults(&wg, start, defaults)
	for range workers {
		go emitConcurrently(&wg, start, logger)
	}
	close(start)
	wg.Wait()
	assert.Equal(t, workers*concurrentEmissions, strings.Count(a.String()+b.String(), "request.id=race\n"))
}

const concurrentEmissions = 1000

func swapDefaults(wg *sync.WaitGroup, start <-chan struct{}, defaults [2]*slog.Logger) {
	defer wg.Done()
	<-start
	for i := range concurrentEmissions {
		slog.SetDefault(defaults[i%len(defaults)])
	}
}

func emitConcurrently(wg *sync.WaitGroup, start <-chan struct{}, logger *slog.Logger) {
	defer wg.Done()
	<-start
	for range concurrentEmissions {
		logger.Info("concurrent package record")
	}
}

func TestPackageLoggerRefusesRecursiveDefault(t *testing.T) {
	for _, tc := range []struct {
		name string
		wrap func(slog.Handler) slog.Handler
	}{
		{name: "direct", wrap: func(h slog.Handler) slog.Handler { return h }},
		{name: "wrapped", wrap: NewContextAttrsHandler},
	} {
		t.Run(tc.name, func(t *testing.T) { assertRecursiveDefault(t, tc.wrap) })
	}
}

func assertRecursiveDefault(t *testing.T, wrap func(slog.Handler) slog.Handler) {
	t.Helper()
	restoreRootAfterTest(t)
	stderr := captureDiagnostic(t)
	logger := NewPackageLogger()
	slog.SetDefault(slog.New(wrap(logger.Handler())))
	assert.False(t, logger.Enabled(context.Background(), slog.LevelInfo))
	assert.ErrorIs(t, logger.Handler().Handle(context.Background(), slog.Record{Message: "cycle"}), errRecursiveDefault)
	contents, err := os.ReadFile(stderr.Name())
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat(recursionDiagnostic, 2), string(contents), "one line for Enabled, one for Handle")
	t.Log(strings.TrimSpace(string(contents)))
}

const recursionDiagnostic = "slogan: a package logger was called while it was already dispatching on this context; record dropped\n"

func TestPackageLoggerReportsACycleOnlyHandleSees(t *testing.T) {
	restoreRootAfterTest(t)
	stderr := captureDiagnostic(t)
	logger := NewPackageLogger()
	slog.SetDefault(slog.New(NewLoggerLevelHandler(logger.Handler())))
	logger.Error("lost")
	contents, err := os.ReadFile(stderr.Name())
	require.NoError(t, err)
	assert.Equal(t, recursionDiagnostic, string(contents))
}

// contextSink records what it receives and hands each record's context to onHandle.
type contextSink struct {
	slog.Handler
	onHandle func(context.Context)
}

func (s contextSink) Handle(ctx context.Context, r slog.Record) error {
	err := s.Handler.Handle(ctx, r)
	s.onHandle(ctx)
	return err
}

func (s contextSink) WithAttrs(attrs []slog.Attr) slog.Handler {
	return contextSink{Handler: s.Handler.WithAttrs(attrs), onHandle: s.onHandle}
}

func TestPackageLoggerWritesOnAKeptContextAfterTheDispatch(t *testing.T) {
	restoreRootAfterTest(t)
	var out bytes.Buffer
	var kept context.Context
	slog.SetDefault(slog.New(contextSink{
		Handler:  slog.NewTextHandler(&out, nil),
		onHandle: func(ctx context.Context) { kept = ctx },
	}))
	logger := NewPackageLogger()
	logger.Info("first")
	logger.InfoContext(kept, "later")
	assert.Contains(t, out.String(), "msg=later")
}

func TestPackageLoggerRefusesACallDuringTheDispatch(t *testing.T) {
	restoreRootAfterTest(t)
	stderr := captureDiagnostic(t)
	const stop = 3 // ends the recursion when nothing refuses it
	var out bytes.Buffer
	logger := NewPackageLogger()
	calls := 0
	slog.SetDefault(slog.New(contextSink{
		Handler: slog.NewTextHandler(&out, nil),
		onHandle: func(ctx context.Context) {
			if calls++; calls < stop {
				logger.ErrorContext(ctx, "nested")
			}
		},
	}))
	logger.Info("application record")
	contents, err := os.ReadFile(stderr.Name())
	require.NoError(t, err)
	assert.Equal(t, 1, calls)
	assert.Contains(t, out.String(), `msg="application record"`)
	assert.NotContains(t, out.String(), "msg=nested")
	assert.Equal(t, recursionDiagnostic, string(contents))
}

func TestPackageLoggerSiblingsKeepTheirOwnBindings(t *testing.T) {
	restoreRootAfterTest(t)
	var out bytes.Buffer
	slog.SetDefault(textDefault(&out, "x"))
	// Three bindings leave spare capacity in a slice grown by append.
	parent := NewPackageLogger().With("a", 1).With("b", 2)
	first, second := parent.With("first", 1), parent.With("second", 2)
	outer, inner := parent.WithGroup("outer"), parent.WithGroup("inner")

	first.Info("attrs")
	second.Info("attrs")
	const bound = "level=INFO msg=%s origin=x logger=slogan.pkg.log a=1 b=2 %s\n"
	assert.Equal(t, fmt.Sprintf(bound, "attrs", "first=1")+fmt.Sprintf(bound, "attrs", "second=2"), out.String())

	out.Reset()
	outer.Info("group", "id", 1)
	inner.Info("group", "id", 2)
	assert.Equal(t, fmt.Sprintf(bound, "group", "outer.id=1")+fmt.Sprintf(bound, "group", "inner.id=2"), out.String())
}

func captureDiagnostic(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stderr.log"))
	require.NoError(t, err)
	previous := os.Stderr
	os.Stderr = f
	t.Cleanup(func() {
		os.Stderr = previous
		require.NoError(t, f.Close())
	})
	return f
}

func TestEarlyPackageRecordsUseStockDefaultUntilRoot(t *testing.T) {
	restoreRootAfterTest(t)
	var before, after bytes.Buffer
	stdlog.SetOutput(&before) // Observe the stock default without replacing the slog handler.
	stdlog.SetFlags(0)
	earlyPackageLogger.Info("before root", "phase", "early")
	ConfigureRoot(&after)
	ctx := ContextWithLogAttrs(context.Background(), slog.String("phase", "late"))
	earlyPackageLogger.InfoContext(ctx, "after root")
	assert.Equal(t, `INFO before root logger=slogan.pkg.log phase=early`+"\n", before.String())
	assert.Regexp(t, `^time=\S+ level=INFO msg="after root" logger=slogan\.pkg\.log phase=late\n$`, after.String())
	t.Logf("stock: %sroot: %s", before.String(), after.String())
}
