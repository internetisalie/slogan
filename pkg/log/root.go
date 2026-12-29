package log

import (
	"context"
	"io"
	"log/slog"
	"math"
	"os"
	"slices"
	"sync"
	"sync/atomic"

	slogmulti "github.com/samber/slog-multi"
)

// rootDestination is one configured root destination. A nil writer means os.Stdout,
// the rule NewConsoleHandler applies to a nil writer.
type rootDestination struct {
	writer io.Writer
}

// rootDest is the process's root destination. It is nil until ConfigureRoot is called,
// which means os.Stdout.
var rootDest atomic.Pointer[rootDestination]

// lockedWriter serialises Write calls, so every handler derived from one logger, which
// each hold their own handler, can share one destination without a data race.
type lockedWriter struct {
	mu     sync.Mutex
	writer io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.writer.Write(p)
}

// ConfigureRoot sets the process's root destination to w and makes the root slog logger
// (slog.Default) write to it. A nil w means os.Stdout; it is not an error and not a reset.
//
// Call it at the start of a command, before configuration loads, unless the command
// installs its own default. Package loggers follow the default. NewLogger and
// NewLoggerWithOpts follow the root destination (initially os.Stdout), unless
// built with WithWriter. Records already emitted are not replayed.
//
// Writes to the root destination are serialised, across every logger that follows it and
// the slog default logger, so w need not be safe for concurrent use. A nil w and an
// *os.File are used as they are: each record is one Write on the file, and the handler
// reads the file to tell a terminal.
//
// ConfigureRoot builds no package logger and rebuilds none. An invalid LOG_FORMAT is reported
// once, through slogan's own logger (StandardLogger). It replaces the slog default logger, which
// also routes the standard library's log package to w. The installed chain applies
// per-name levels (INFO for unnamed loggers), context attributes and error enrichment,
// then fans out to the console and any registered remote handler, which must not log back
// through the default (see RegisterRemoteHandlerFactory).
func ConfigureRoot(w io.Writer) {
	if _, isFile := w.(*os.File); w != nil && !isFile {
		w = &lockedWriter{writer: w}
	}
	rootDest.Store(&rootDestination{writer: w})

	ho := slog.HandlerOptions{
		// The outer level handler admits the record; do not filter again at the console.
		Level:       slog.Level(math.MinInt),
		ReplaceAttr: NewTimestampAttrReplacer(NewSanitizerAttrReplacer(nil, nil), FormatTimestampMicro).ReplaceAttr,
	}
	sinks := slogmulti.Fanout(NewConsoleHandler(&ho, w, ""), NewRemoteHandler())
	enrichment := slogmulti.Pipe(NewErrorAttrsMiddleware()).Handler(sinks)
	slog.SetDefault(slog.New(NewLoggerLevelHandler(NewContextAttrsHandler(enrichment))))
}

// handlerOp is one WithAttrs or WithGroup call applied to a rootConsoleHandler or a
// packageHandler: either a non-empty attrs slice or a non-empty group name.
type handlerOp struct {
	attrs []slog.Attr
	group string
}

// rootHandlerCache is the concrete handler built for one root destination.
type rootHandlerCache struct {
	dest    *rootDestination
	handler slog.Handler
}

// rootConsoleHandler is a console handler whose destination is the process's root
// destination. It holds what NewConsoleHandler needs, and the ordered WithAttrs and
// WithGroup calls applied to it, and builds the concrete handler on first use and again
// whenever ConfigureRoot has changed the destination.
//
// Level is answered from the held leveler alone: the root's level is never consulted.
// Terminal detection and LOG_FORMAT are evaluated by NewConsoleHandler for each destination,
// at first use and at each destination change, not when the logger is created.
type rootConsoleHandler struct {
	options slog.HandlerOptions
	format  string
	ops     []handlerOp
	cache   atomic.Pointer[rootHandlerCache]
}

func newRootConsoleHandler(ho *slog.HandlerOptions, format string) *rootConsoleHandler {
	return &rootConsoleHandler{options: *ho, format: format}
}

// Enabled reports whether level passes the held leveler.
func (h *rootConsoleHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.options.Level.Level() <= level
}

// Handle writes the record to the root destination as it is now.
func (h *rootConsoleHandler) Handle(ctx context.Context, record slog.Record) error {
	return h.current().Handle(ctx, record)
}

// WithAttrs returns a handler that carries attrs after the attributes and groups already applied.
func (h *rootConsoleHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	return h.with(handlerOp{attrs: slices.Clone(attrs)})
}

// WithGroup returns a handler that opens the named group after the operations already applied.
func (h *rootConsoleHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return h.with(handlerOp{group: name})
}

func (h *rootConsoleHandler) with(op handlerOp) *rootConsoleHandler {
	return &rootConsoleHandler{
		options: h.options,
		format:  h.format,
		ops:     append(slices.Clone(h.ops), op),
	}
}

// current returns the concrete handler for the present root destination, building it when
// none is cached or the destination has changed.
func (h *rootConsoleHandler) current() slog.Handler {
	dest := rootDest.Load()
	if cached := h.cache.Load(); cached != nil && cached.dest == dest {
		return cached.handler
	}

	handler := h.build(dest)
	h.cache.Store(&rootHandlerCache{dest: dest, handler: handler})
	return handler
}

func (h *rootConsoleHandler) build(dest *rootDestination) slog.Handler {
	var writer io.Writer
	if dest != nil {
		writer = dest.writer
	}

	ho := h.options
	handler := NewConsoleHandler(&ho, writer, h.format)
	for _, op := range h.ops {
		if op.group != "" {
			handler = handler.WithGroup(op.group)
		} else {
			handler = handler.WithAttrs(op.attrs)
		}
	}
	return handler
}
