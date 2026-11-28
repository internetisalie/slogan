package celfilter_test

import (
	"testing"

	"code.internetisalie.net/slogan/pkg/celfilter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilterEvaluatesNativeAttributeMap(t *testing.T) {
	filter, err := celfilter.Compile(`has(attrs.count) && attrs.count > 2`)
	require.NoError(t, err)
	for _, tc := range []struct {
		name  string
		attrs map[string]any
		want  bool
	}{
		{name: "absent"},
		{name: "below threshold", attrs: map[string]any{"count": 1}},
		{name: "above threshold", attrs: map[string]any{"count": 3}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			match, err := filter.Evaluate(tc.attrs)
			require.NoError(t, err)
			assert.Equal(t, tc.want, match)
		})
	}
}

func TestCompileRefusesInvalidFilters(t *testing.T) {
	for _, tc := range []struct{ name, expr string }{
		{name: "syntax", expr: `attrs.count >`},
		{name: "undeclared", expr: `foo > 2`},
		{name: "non-boolean", expr: `attrs`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := celfilter.Compile(tc.expr)
			require.ErrorIs(t, err, celfilter.ErrInvalidFilter)
		})
	}
}
