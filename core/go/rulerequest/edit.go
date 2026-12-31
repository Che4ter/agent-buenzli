package rulerequest

import (
	"strings"
	"unicode"

	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// Action is what an Edit does with its match.
type Action string

// The actions of an edit.
const (
	Replace Action = "replace"
	Drop    Action = "drop"
)

// Edit is one change of the text of a source: Match, which must stand in it exactly once, is
// replaced by With or dropped. Reason says why, for the one who has to update it.
type Edit struct {
	Source string  `json:"source"`
	Action Action  `json:"action"`
	Match  string  `json:"match"`
	With   *string `json:"with"`
	Reason string  `json:"reason"`
}

// problem says what is wrong with the edit itself, "" for nothing.
func (e Edit) problem() string {
	switch {
	case e.Source == "":
		return "needs a source"
	case e.Action != Replace && e.Action != Drop:
		return "needs an action, replace or drop"
	case strings.TrimSpace(e.Match) == "":
		return "needs a non-empty match"
	case e.Action == Replace && e.With == nil:
		return "a replace needs a with"
	}
	return ""
}

// stale is the refusal of an edit that has nothing to change.
func (e Edit) stale(why string) error {
	match := []rune(e.Match)
	return errf("the %s entry for %s no longer matches its upstream text (%s). Remove or update it in your upstream edits file. Match: %q",
		e.Action, e.Source, why, string(match[:min(80, len(match))]))
}

// Unused is the refusal of an edit whose source no file takes: it would never apply and never say so.
func (e Edit) Unused() error {
	return e.stale("no rule file takes its source")
}

// Apply returns text, with line feeds as line ends, after the edit. An edit whose match is not
// there exactly once, or that changes nothing, is an *Error.
func (e Edit) Apply(text string) (string, error) {
	match := trimEnd(e.Match)
	if strings.Count(text, match) != 1 {
		return "", e.stale(e.Reason)
	}
	before, rest, _ := strings.Cut(text, match)
	if e.Action == Replace {
		if with := trimEnd(*e.With); with != match {
			return before + with + rest, nil
		}
		return "", e.stale(e.Reason)
	}
	return drop(before, rest), nil
}

// drop joins what stood before and after a dropped match. The line end after the match goes with it,
// and the blank lines around the gap become one, there and nowhere else.
func drop(before, rest string) string {
	rest = strings.TrimPrefix(rest, "\n")
	head, tail := strings.TrimRight(before, "\n"), strings.TrimLeft(rest, "\n")
	breaks := len(before) - len(head) + len(rest) - len(tail)
	if len(tail) < len(rest) && breaks >= 3 {
		return head + "\n\n" + tail
	}
	return before + rest
}

// trimEnd is text with line feeds as line ends and without the white space at its end.
func trimEnd(text string) string {
	return strings.TrimRightFunc(pycompat.UniversalNewlines(text), unicode.IsSpace)
}
