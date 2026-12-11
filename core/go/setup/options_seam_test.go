package setup

import (
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// The one place the characterization in options_char_test.go meets the options type.

// parsedItems is what parseItems takes from the entry options raw.
func parsedItems(raw map[string]any) []itemView {
	var out []itemView
	for _, it := range parseItems(hooklog.Logger{Muted: true}, model.NewOptions(raw)) {
		v := itemView{ID: it.ID, Stack: it.Stack, Detect: it.Detect, Scope: it.Scope, Message: it.Message, Fix: it.Fix,
			Optional: it.Optional, Requires: it.Requires}
		v.OptionV = it.Options.String("v", "")
		out = append(out, v)
	}
	return out
}

// expandVar is text expanded for an item with the options raw and the detector's vars.
func expandVar(raw map[string]any, text string, vars map[string]string) string {
	e := evaluated{it: item{Options: model.NewOptions(raw)}, res: Result{Vars: vars}}
	return expand(hooklog.Logger{}, text, e, "/b", "/r")
}

// ciProbe is a probe at top (also the root of the stack "x") with the item options raw.
func ciProbe(raw map[string]any, top string) Probe {
	return Probe{Harness: "claude", Start: top, Top: top, StackRoots: map[string]string{"x": top}, Options: model.NewOptions(raw)}
}
