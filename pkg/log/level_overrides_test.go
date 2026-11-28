package log_test

import (
	"bytes"
	"context"
	"io"
	stdlog "log"
	"log/slog"
	"testing"
	"time"

	"code.internetisalie.net/slogan/pkg/celfilter"
	"code.internetisalie.net/slogan/pkg/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func usePackageDefault(t testing.TB, h slog.Handler) {
	t.Helper()
	old, w, flags := slog.Default(), stdlog.Writer(), stdlog.Flags()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() {
		slog.SetDefault(old)
		stdlog.SetOutput(w)
		stdlog.SetFlags(flags)
	})
}

func TestPackageLevelOverridePrecedesNameAndPreservesContext(t *testing.T) {
	var rules log.LevelOverrides
	var output bytes.Buffer
	base := slog.NewJSONHandler(&output, nil)
	usePackageDefault(t, rules.Wrap(log.NewLoggerLevelHandler(log.NewContextAttrsHandler(base))))
	l := log.NewPackageLogger().WithGroup("req")
	name := log.PackageLoggerName(1)
	t.Cleanup(func() { log.SetLoggerLevel(name, slog.LevelInfo) })
	log.SetLoggerLevel(name, slog.LevelWarn)
	ctx := log.ContextWithLogAttrs(context.Background(), slog.Group("request", slog.String("id", "canary")))
	assert.False(t, l.Enabled(ctx, slog.LevelInfo))
	log.SetLoggerLevel(name, slog.LevelInfo)
	assert.True(t, l.Enabled(ctx, slog.LevelInfo))
	assert.False(t, l.Enabled(ctx, slog.LevelDebug))
	setMatchingRules(t, &rules)
	l.DebugContext(ctx, "matched override")
	assert.Contains(t, output.String(), `"msg":"matched override","logger":"slogan.pkg.log_test","req":{"request":{"id":"canary"}}`)
	assert.False(t, l.Enabled(context.Background(), slog.LevelDebug))
	require.NoError(t, rules.SetRules())
	assert.False(t, l.Enabled(ctx, slog.LevelDebug))
}

func setMatchingRules(t *testing.T, o *log.LevelOverrides) {
	t.Helper()
	require.NoError(t, o.SetRules(
		log.LevelRule{Expression: `true`, Level: slog.LevelError, ExpiresAt: time.Unix(1, 0)},
		log.LevelRule{Expression: `has(attrs.request) && attrs.request.id == 'canary'`, Level: slog.LevelDebug},
		log.LevelRule{Expression: `true`, Level: slog.LevelInfo},
	))
	require.ErrorIs(t, o.SetRules(log.LevelRule{Expression: `attrs.foo +`}), celfilter.ErrInvalidFilter)
}

func TestLevelOverrideWorksWithoutNameMiddleware(t *testing.T) {
	var overrides log.LevelOverrides
	h := overrides.Wrap(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelWarn}))
	l := slog.New(h).With("scope", "standalone")
	ctx := context.Background()
	assert.False(t, l.Enabled(ctx, slog.LevelInfo))
	require.NoError(t, overrides.SetRules(log.LevelRule{Expression: `true`, Level: slog.LevelInfo}))
	assert.True(t, l.Enabled(ctx, slog.LevelInfo))
}
