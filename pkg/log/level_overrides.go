package log

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"code.internetisalie.net/slogan/pkg/celfilter"
)

// LevelRule supplies a threshold until ExpiresAt. A zero expiry never expires.
// Expression uses celfilter.Compile's syntax over ContextWithLogAttrs values.
type LevelRule struct {
	Expression string
	Level      slog.Level
	ExpiresAt  time.Time
}

type compiledLevelRule struct {
	filter *celfilter.Filter
	level  slog.Level
	expiry time.Time
}

type levelRules []compiledLevelRule

// LevelOverrides is a replaceable ordered list of CEL rules. Its zero value has
// no rules; concurrent readers and setters see complete snapshots. Do not copy it.
type LevelOverrides struct{ rules atomic.Pointer[levelRules] }

// SetRules compiles and atomically replaces the rules. An empty list clears the
// overrides. On error (including celfilter.ErrInvalidFilter), the old rules stay active.
func (o *LevelOverrides) SetRules(rules ...LevelRule) error {
	if len(rules) == 0 {
		o.rules.Store(nil)
		return nil
	}
	compiled := make(levelRules, 0, len(rules))
	for i, rule := range rules {
		filter, err := celfilter.Compile(rule.Expression)
		if err != nil {
			return fmt.Errorf("set level rule %d: %w", i+1, err)
		}
		compiled = append(compiled, compiledLevelRule{filter: filter, level: rule.Level, expiry: rule.ExpiresAt})
	}
	o.rules.Store(&compiled)
	return nil
}

// Wrap checks the first unexpired matching rule before calling next.Enabled.
// A match owns the threshold; no match delegates. An evaluation error reports
// a diagnostic to stderr and disables that call without applying any other rule.
func (o *LevelOverrides) Wrap(next slog.Handler) slog.Handler {
	return &overrideHandler{Handler: next, overrides: o}
}

type overrideHandler struct {
	slog.Handler
	overrides *LevelOverrides
}

func (h *overrideHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if rules := h.overrides.rules.Load(); rules != nil {
		min, matched, err := matchLevel(ctx, *rules, time.Now())
		if err != nil {
			reportLoggingFailure(errLevelEvaluation)
			return false
		}
		if matched {
			return level >= min
		}
	}
	return h.Handler.Enabled(ctx, level)
}

// Avoid printing evaluation errors, which can include user-controlled attribute values.
const errLevelEvaluation loggingRefusal = "slogan: CEL level rule evaluation failed"

func (h *overrideHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return h.overrides.Wrap(h.Handler.WithAttrs(attrs))
}

func (h *overrideHandler) WithGroup(name string) slog.Handler {
	return h.overrides.Wrap(h.Handler.WithGroup(name))
}

func matchLevel(ctx context.Context, rules levelRules, now time.Time) (slog.Level, bool, error) {
	var a map[string]any
	for i := range rules {
		rule := &rules[i]
		if !rule.expiry.IsZero() && !now.Before(rule.expiry) {
			continue
		}
		if a == nil {
			attrs := logAttrsFromContext(ctx)
			a = make(map[string]any, len(attrs))
			collectFilterAttrs(a, attrs)
		}
		matched, err := rule.filter.Evaluate(a)
		if err != nil {
			return 0, false, fmt.Errorf("match level rule %d: %w", i+1, err)
		}
		if matched {
			return rule.level, true, nil
		}
	}
	return 0, false, nil
}

func collectFilterAttrs(dst map[string]any, attrs []slog.Attr) {
	for _, attr := range attrs {
		if attr.Equal(slog.Attr{}) {
			continue
		}
		value := attr.Value.Resolve()
		if value.Kind() != slog.KindGroup {
			dst[attr.Key] = value.Any()
			continue
		}
		group := value.Group()
		if len(group) != 0 {
			collectFilterGroup(dst, attr.Key, group)
		}
	}
}

func collectFilterGroup(dst map[string]any, key string, group []slog.Attr) {
	if key == "" {
		collectFilterAttrs(dst, group)
		return
	}
	nested := make(map[string]any, len(group))
	collectFilterAttrs(nested, group)
	dst[key] = nested
}
