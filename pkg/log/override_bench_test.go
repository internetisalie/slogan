package log_test

import (
	"io"
	"log/slog"
	"testing"

	"code.internetisalie.net/slogan/pkg/log"
)

func BenchmarkPackageFilter(b *testing.B) {
	const (
		miss = `has(attrs.request_id) && attrs.request_id == 'other'`
		hit  = `!has(attrs.request_id) || attrs.request_id == 'match'`
	)
	for _, tc := range []struct {
		name  string
		count int
		expr  string
	}{
		{name: "NoRules"},
		{name: "OneMiss", count: 1, expr: miss},
		{name: "SixteenMisses", count: 16, expr: miss},
		{name: "OneMatch", count: 1, expr: hit},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var overrides log.LevelOverrides
			rules := make([]log.LevelRule, tc.count)
			for i := range rules {
				rules[i] = log.LevelRule{Expression: tc.expr, Level: slog.LevelWarn}
			}
			if err := overrides.SetRules(rules...); err != nil {
				b.Fatal(err)
			}
			usePackageDefault(b, overrides.Wrap(log.NewLoggerLevelHandler(slog.NewTextHandler(io.Discard, nil))))
			benchmarkPackageFilter(b, log.NewPackageLogger())
		})
	}
}
