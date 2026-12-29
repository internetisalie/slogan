// Package celfilter compiles and evaluates boolean CEL filters over attributes.
package celfilter

import (
	"fmt"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
)

type refusal string

func (r refusal) Error() string { return string(r) }
func (refusal) Refusal() bool   { return true }

// ErrInvalidFilter identifies a rule that cannot be compiled as a boolean filter.
const ErrInvalidFilter refusal = "invalid CEL filter"

const attributeVariable = "attrs"

// costLimit bounds one evaluation, in CEL's runtime cost units. Evaluate stops a rule that
// goes over it and returns an error, so a costly rule cannot stall its caller.
const costLimit = 10000

// Filter is a compiled condition safe to evaluate concurrently. Obtain one with Compile.
type Filter struct{ program cel.Program }

// Compile accepts a CEL expression of type bool over attrs, a map of string keys
// to dynamic values. Use has(attrs.key) to check for an optional key. Invalid
// expressions return ErrInvalidFilter (possibly wrapped); no filter is published.
func Compile(expr string) (*Filter, error) {
	env, err := cel.NewEnv(cel.Variable(attributeVariable, cel.MapType(cel.StringType, cel.DynType)))
	if err != nil {
		return nil, fmt.Errorf("create filter environment: %w", err)
	}
	parsed, issues := env.Compile(expr)
	if err := issues.Err(); err != nil {
		return nil, fmt.Errorf("compile filter: %w: %w", ErrInvalidFilter, err)
	}
	if parsed.OutputType() != cel.BoolType {
		return nil, fmt.Errorf("compile filter: %w: expression must return bool", ErrInvalidFilter)
	}
	program, err := env.Program(parsed, cel.CostLimit(costLimit))
	if err != nil {
		return nil, fmt.Errorf("plan filter: %w: %w", ErrInvalidFilter, err)
	}
	return &Filter{program: program}, nil
}

// Evaluate reports whether the given attributes match. A nil map has no keys.
// It returns an error if evaluation fails: for example, on an unguarded missing key, or when
// the expression costs too much to evaluate.
func (f *Filter) Evaluate(attrs map[string]any) (bool, error) {
	result, _, err := f.program.Eval(map[string]any{attributeVariable: attrs})
	if err != nil {
		return false, fmt.Errorf("evaluate CEL filter: %w", err)
	}
	return result == types.True, nil
}
