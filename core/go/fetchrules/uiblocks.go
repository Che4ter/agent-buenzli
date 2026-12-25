package fetchrules

import (
	"regexp"
	"strings"
)

// The block markers of a rule source, each alone on its line: `<!-- ui:begin -->` and
// `<!-- ui:end -->` enclose text for a project with a UI, `<!-- no-ui:begin -->` and
// `<!-- no-ui:end -->` text for one without.
var (
	uiMarkerRe     = regexp.MustCompile(`^<!-- (ui|no-ui):(begin|end) -->$`)
	uiMarkerLikeRe = regexp.MustCompile(`(?i)^\s*<!--\s*(?:no-?)?ui\s*:`) // also a misspelled marker
)

// SelectUI returns the text of a rule source for a project with a UI (ui) or without one: the lines
// outside the ui and no-ui blocks and those of the matching blocks, without the marker lines. The
// bool reports whether the source has markers; a source without them is returned as it is. A
// misspelled, nested, crossed or unclosed marker is an *Error naming the line; the text is then the
// whole source without its marker lines, for a caller that goes on.
func SelectUI(text string, ui bool) (string, bool, error) {
	want := "no-ui"
	if ui {
		want = "ui"
	}
	var chosen, all strings.Builder
	var problem error
	open, openLine, marked := "", 0, false
	n := 0
	for line := range strings.SplitAfterSeq(text, "\n") {
		n++
		content := strings.TrimRight(line, "\r\n")
		if !uiMarkerLikeRe.MatchString(content) {
			all.WriteString(line)
			if open == "" || open == want {
				chosen.WriteString(line)
			}
			continue
		}
		marked = true
		if problem != nil {
			continue
		}
		m := uiMarkerRe.FindStringSubmatch(content)
		switch {
		case m == nil:
			problem = errf("line %d: not a ui or no-ui block marker: %s", n, content)
		case m[2] == "begin" && open != "":
			problem = errf("line %d: a %s block begins inside the %s block of line %d", n, m[1], open, openLine)
		case m[2] == "begin":
			open, openLine = m[1], n
		case m[1] != open:
			problem = errf("line %d: the end of a %s block that is not open", n, m[1])
		default:
			open = ""
		}
	}
	if problem == nil && open != "" {
		problem = errf("line %d: the %s block is never closed", openLine, open)
	}
	if problem != nil {
		return all.String(), marked, problem
	}
	return chosen.String(), marked, nil
}
