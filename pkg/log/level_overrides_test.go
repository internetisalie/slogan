package log_test

import (
	"bytes"
	"context"
	"io"
	stdlog "log"
	"log/slog"
	"strings"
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

func TestLevelOverrideRuleThatCannotBeEvaluatedDoesNotMatch(t *testing.T) {
	var overrides log.LevelOverrides
	var output bytes.Buffer
	l := slog.New(overrides.Wrap(slog.NewTextHandler(&output, nil)))
	needsKey := log.LevelRule{Expression: `attrs["sim.system.id"] == 5`, Level: slog.LevelError + 4}
	without := context.Background()

	require.NoError(t, overrides.SetRules(needsKey))
	l.ErrorContext(without, "names no system")
	assert.Contains(t, output.String(), `level=ERROR msg="names no system"`)

	require.NoError(t, overrides.SetRules(needsKey, log.LevelRule{Expression: `true`, Level: slog.LevelDebug}))
	l.DebugContext(without, "later rule decides")
	assert.Contains(t, output.String(), `level=DEBUG msg="later rule decides"`)

	with := log.ContextWithLogAttrs(without, slog.Int("sim.system.id", 5))
	assert.False(t, l.Enabled(with, slog.LevelError))
}

func TestLevelOverrideRuleOverTheCostLimitDoesNotMatch(t *testing.T) {
	var overrides log.LevelOverrides
	l := slog.New(overrides.Wrap(slog.NewTextHandler(io.Discard, nil)))
	// True after 60*60*60 steps.
	list := "[" + strings.Repeat("1,", 59) + "1]"
	expensive := list + ".all(a, " + list + ".all(b, " + list + ".all(c, true)))"
	require.NoError(t, overrides.SetRules(log.LevelRule{Expression: expensive, Level: slog.LevelDebug}))
	assert.False(t, l.Enabled(context.Background(), slog.LevelDebug))
}
