package pathrules

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// rawOptions decodes the options object {rest, "name": value} as dispatch.json is decoded
// (json.Number for numbers); value "" leaves the option out.
func rawOptions(t *testing.T, name, value, rest string) map[string]any {
	t.Helper()
	parts := []string{}
	if rest != "" {
		parts = append(parts, rest)
	}
	if value != "" {
		parts = append(parts, `"`+name+`": `+value)
	}
	text := "{" + strings.Join(parts, ", ") + "}"
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("rawOptions(%s) = %v", text, err)
	}
	return m
}

// TestOptionCoercionBudgetChars pins the budget the hook uses for each JSON value of
// options.budget_chars: a non-negative JSON integer, saturated at the int range; anything else is
// DefaultBudget.
func TestOptionCoercionBudgetChars(t *testing.T) {
	cases := []struct {
		value string
		want  int
	}{
		{`-1`, DefaultBudget},
		{`0`, 0},
		{`true`, DefaultBudget},
		{`false`, DefaultBudget},
		{`"100"`, DefaultBudget},
		{`"x"`, DefaultBudget},
		{`1.5`, DefaultBudget},
		{`null`, DefaultBudget},
		{`[]`, DefaultBudget},
		{`{}`, DefaultBudget},
		{``, DefaultBudget},
		{`100`, 100},
		{`1e2`, DefaultBudget},
		{`1.0`, DefaultBudget},
		{`-0`, 0},
		{`99999999999999999999`, math.MaxInt64},
		{`-99999999999999999999`, DefaultBudget},
	}
	for _, c := range cases {
		got := effectiveBudget(rawOptions(t, "budget_chars", c.value, ""))
		if diff := cmp.Diff(c.want, got); diff != "" {
			t.Errorf("effectiveBudget(budget_chars=%s) (-want +got):\n%s", c.value, diff)
		}
	}
}
