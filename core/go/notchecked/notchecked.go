// Package notchecked words the lines with which a hook names what it did not check and counts the
// findings it does not repeat, so that silence never reads as no findings.
package notchecked

import (
	"fmt"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// Line is "Not checked (<reason>): <what>", the names of what separated by commas.
func Line(reason string, what ...string) string {
	return head(reason) + strings.Join(what, ", ")
}

func head(reason string) string { return "Not checked (" + reason + "): " }

// Append is text with the Line of reason and what below it (the line alone for an empty text), cut
// to the room env leaves: a list too long for it names as many as fit and ends with "(N more)".
// When not even the count fits it returns text and false.
func Append(env model.HookEnv, text, reason string, what []string) (string, bool) {
	prefix := ""
	if text != "" {
		prefix = text + "\n"
	}
	next := prefix + Line(reason, what...)
	b := env.Budget
	if b.Max == 0 || b.Len(next) <= env.Room {
		return next, true
	}
	const more = "(%d more)"
	start := prefix + head(reason)
	n := b.Fit(what, ", ", env.Room-b.Len(start)-b.Len(fmt.Sprintf(" "+more, len(what))))
	named := strings.Join(what[:n], ", ")
	next = start + strings.TrimPrefix(named+fmt.Sprintf(" "+more, len(what)-n), " ")
	if b.Len(next) > env.Room {
		return text, false
	}
	return next, true
}

// StillOpen is the line for n findings of tool that the agent was told before and that are still on
// the lines its commit changes.
func StillOpen(tool string, n int) string {
	if n == 1 {
		return tool + ": 1 finding told before is still open on the lines this commit changes."
	}
	return fmt.Sprintf("%s: %d findings told before are still open on the lines this commit changes.", tool, n)
}
