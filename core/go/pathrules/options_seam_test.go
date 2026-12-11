package pathrules

import "github.com/Che4ter/agent-buenzli/core/go/model"

// effectiveBudget is the budget the hook uses for the entry options raw; the one place the
// characterization in options_char_test.go meets the options type.
func effectiveBudget(raw map[string]any) int { return readOptions(model.NewOptions(raw)).budgetChars }
