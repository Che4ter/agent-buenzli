package refresh

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/ownrules"
)

// Replaced is a rule that own rules of the project replace, and that is not what it was when they
// were written.
type Replaced struct {
	ID  string   // as the own rule writes it
	Now string   // what the refresh did to it, or that no rule has this id
	By  []string // the own rules, each as "<id> in <file>"
}

// replacedRules returns the rules that own replaces and that differ between before and after, or are
// in neither, by id.
func replacedRules(own []ownrules.Rule, before, after map[string]string) []Replaced {
	var out []Replaced
	for _, rule := range own {
		by := rule.ID + " in " + rule.File
		for _, id := range rule.Replaces {
			if i := slices.IndexFunc(out, func(r Replaced) bool { return r.ID == id }); i >= 0 {
				if !slices.Contains(out[i].By, by) {
					out[i].By = append(out[i].By, by)
				}
			} else if now := replacedNow(id, before, after); now != "" {
				out = append(out, Replaced{ID: id, Now: now, By: []string{by}})
			}
		}
	}
	slices.SortFunc(out, func(a, b Replaced) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// replacedNow says what became of the rule id, "" for one that is as it was, or new.
func replacedNow(id string, before, after map[string]string) string {
	old, was := before[id]
	text, is := after[id]
	switch {
	case !was && !is:
		return "unknown: in no rule file here, before or after"
	case !is:
		return "gone"
	case !was || old == text:
		return ""
	case strings.HasPrefix(text, "Retired:"):
		return "retired"
	}
	return "changed"
}
