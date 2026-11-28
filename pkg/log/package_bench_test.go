package log_test

import (
	"context"
	"log/slog"
	"testing"

	"code.internetisalie.net/slogan/pkg/log"
)

func BenchmarkPackageBaseline(b *testing.B) {
	benchmarkPackageFilter(b, log.NewPackageLogger())
}

func benchmarkPackageFilter(b *testing.B, logger *slog.Logger) {
	b.Helper()
	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{name: "bare", ctx: context.Background()},
		{name: "attrs", ctx: log.ContextWithLogAttrs(context.Background(), slog.String("request_id", "match"))},
	} {
		b.Run(tc.name+"/Enabled", func(b *testing.B) {
			if logger.Enabled(tc.ctx, slog.LevelDebug) {
				b.Fatal("DEBUG must be disabled")
			}
			b.ResetTimer()
			for range b.N {
				logger.Enabled(tc.ctx, slog.LevelDebug)
			}
		})
		b.Run(tc.name+"/DebugContext", func(b *testing.B) {
			if logger.Enabled(tc.ctx, slog.LevelDebug) {
				b.Fatal("DEBUG must be disabled")
			}
			b.ResetTimer()
			for range b.N {
				logger.DebugContext(tc.ctx, "disabled")
			}
		})
	}
}
