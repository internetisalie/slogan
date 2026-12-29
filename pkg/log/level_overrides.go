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
//
// Values compare by kind: a duration equals duration("5s"), not a number, and a value that
// only prints as text, such as a UUID passed to slog.Any, never equals that text. Attach an
// id as an integer or string attribute.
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
// A match owns the threshold; no match delegates. A rule whose expression cannot
// be evaluated, such as one that reads a key the context lacks or costs too much to
// evaluate, does not match.
func (o *LevelOverrides) Wrap(next slog.Handler) slog.Handler {
	return &overrideHandler{Handler: next, overrides: o}
}

type overrideHandler struct {
	slog.Handler
	overrides *LevelOverrides
}

func (h *overrideHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if rules := h.overrides.rules.Load(); rules != nil {
		if min, matched := matchLevel(ctx, *rules, time.Now()); matched {
			return level >= min
		}
	}
	return h.Handler.Enabled(ctx, level)
}

func (h *overrideHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return h.overrides.Wrap(h.Handler.WithAttrs(attrs))
}

func (h *overrideHandler) WithGroup(name string) slog.Handler {
	return h.overrides.Wrap(h.Handler.WithGroup(name))
}

func matchLevel(ctx context.Context, rules levelRules, now time.Time) (slog.Level, bool) {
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
		// An absent key is an ordinary call, so an evaluation error is not reported.
		if matched, err := rule.filter.Evaluate(a); err == nil && matched {
			return rule.level, true
		}
	}
	return 0, false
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
