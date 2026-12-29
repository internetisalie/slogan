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

const errRecursiveDefault loggingRefusal = "slogan: a package logger was called while it was already dispatching on this context; record dropped"

type packageDispatchKey struct{}

// packageDispatch marks a context during one dispatch. Handlers may keep the context, so
// done tells a call made after the dispatch returned from a recursive one.
type packageDispatch struct{ done atomic.Bool }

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
	if recursiveDispatch(ctx) {
		reportLoggingFailure(errRecursiveDefault)
		return false
	}
	ctx, dispatch := markPackageDispatch(ctx)
	defer dispatch.done.Store(true)
	return currentPackageHandler(h, slog.Default()).Enabled(ctx, level)
}

func (h *packageHandler) Handle(ctx context.Context, r slog.Record) error {
	if recursiveDispatch(ctx) {
		// slog.Logger ignores a handler's error.
		reportLoggingFailure(errRecursiveDefault)
		return errRecursiveDefault
	}
	ctx, dispatch := markPackageDispatch(ctx)
	defer dispatch.done.Store(true)
	return currentPackageHandler(h, slog.Default()).Handle(ctx, r)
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

func recursiveDispatch(ctx context.Context) bool {
	outer, _ := ctx.Value(packageDispatchKey{}).(*packageDispatch)
	return outer != nil && !outer.done.Load()
}

func markPackageDispatch(ctx context.Context) (context.Context, *packageDispatch) {
	dispatch := new(packageDispatch)
	return context.WithValue(ctx, packageDispatchKey{}, dispatch), dispatch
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
	next := replayOps(d.Handler(), h.ops)
	h.cache.Store(&packageHandlerCache{logger: d, handler: next})
	return next
}

// replayOps applies ops to next in the order they were made.
func replayOps(next slog.Handler, ops []handlerOp) slog.Handler {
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
