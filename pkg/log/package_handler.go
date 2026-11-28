package log

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sync/atomic"
)

type loggingRefusal string

func (r loggingRefusal) Error() string { return string(r) }
func (loggingRefusal) Refusal() bool   { return true }

const errRecursiveDefault loggingRefusal = "slogan: slog.Default routes back to a package logger"

type packageDispatchKey struct{}

type packageHandlerCache struct {
	logger  *slog.Logger
	handler slog.Handler
}

// packageHandler replays immutable operations onto one snapshot of slog.Default per
// call. The one-entry cache is local to this derived handler, not to the package name.
type packageHandler struct {
	ops   []handlerOp
	cache atomic.Pointer[packageHandlerCache]
}

func (h *packageHandler) Enabled(ctx context.Context, level slog.Level) bool {
	d := slog.Default()
	if recursiveDefault(ctx, d) {
		reportLoggingFailure(errRecursiveDefault)
		return false
	}
	return currentPackageHandler(h, d).Enabled(markPackageDispatch(ctx), level)
}

func (h *packageHandler) Handle(ctx context.Context, r slog.Record) error {
	d := slog.Default()
	if recursiveDefault(ctx, d) {
		return errRecursiveDefault
	}
	return currentPackageHandler(h, d).Handle(markPackageDispatch(ctx), r)
}

func (h *packageHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	return &packageHandler{ops: append(slices.Clip(h.ops), handlerOp{attrs: slices.Clone(attrs)})}
}

func (h *packageHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &packageHandler{ops: append(slices.Clip(h.ops), handlerOp{group: name})}
}

func recursiveDefault(ctx context.Context, d *slog.Logger) bool {
	_, direct := d.Handler().(*packageHandler)
	return direct || ctx.Value(packageDispatchKey{}) != nil
}

func markPackageDispatch(ctx context.Context) context.Context {
	return context.WithValue(ctx, packageDispatchKey{}, true)
}

func reportLoggingFailure(err error) {
	// Do not route the diagnostic through slog or standard log.
	if _, writeErr := fmt.Fprintln(os.Stderr, err); writeErr != nil {
		println("slogan: cannot write logging diagnostic to stderr")
	}
}

func currentPackageHandler(h *packageHandler, d *slog.Logger) slog.Handler {
	if cached := h.cache.Load(); cached != nil && cached.logger == d {
		return cached.handler
	}
	next := replayPackageOps(d.Handler(), h.ops)
	h.cache.Store(&packageHandlerCache{logger: d, handler: next})
	return next
}

func replayPackageOps(next slog.Handler, ops []handlerOp) slog.Handler {
	for _, op := range ops {
		if op.group != "" {
			next = next.WithGroup(op.group)
		} else {
			// The downstream handler owns the slice it receives.
			next = next.WithAttrs(slices.Clone(op.attrs))
		}
	}
	return next
}
