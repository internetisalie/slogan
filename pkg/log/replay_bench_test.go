package log

import (
	"context"
	"io"
	"log/slog"
	"testing"
)

func BenchmarkPackageReplay(b *testing.B) {
	defaults := [2]*slog.Logger{
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for _, tc := range []struct {
		name    string
		resolve func(*packageHandler, *slog.Logger) slog.Handler
		shift   int
	}{
		{name: "Hit", resolve: currentPackageHandler},
		{name: "Miss", resolve: currentPackageHandler, shift: 1},
		{name: "NoCache", resolve: func(h *packageHandler, d *slog.Logger) slog.Handler {
			return replayPackageOps(d.Handler(), h.ops)
		}},
	} {
		b.Run(tc.name, func(b *testing.B) { benchmarkPackageReplay(b, defaults, tc.resolve, tc.shift != 0) })
	}
}

func benchmarkPackageReplay(b *testing.B, defaults [2]*slog.Logger, resolve func(*packageHandler, *slog.Logger) slog.Handler, change bool) {
	b.Helper()
	h := NewPackageLogger().WithGroup("request").With("id", "bench").Handler().(*packageHandler)
	r := slog.Record{Level: slog.LevelInfo, Message: "replay"}
	ctx := context.Background()
	currentPackageHandler(h, defaults[0]) // Warm the hit; the miss starts at defaults[1].
	mask := 0
	if change {
		mask = 1
	}
	b.ResetTimer()
	for i := range b.N {
		ctx, _ := markPackageDispatch(ctx)
		if err := resolve(h, defaults[(i+1)&mask]).Handle(ctx, r); err != nil {
			b.Fatal(err)
		}
	}
}
