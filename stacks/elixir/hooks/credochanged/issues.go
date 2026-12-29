package credochanged

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// pySpace is the Unicode white-space class of the patterns (see mixscan.PySpace).
const pySpace = `[\t\n\v\f\r \x{1c}-\x{1f}\x{85}\p{Z}]`

var issuesStart = regexp.MustCompile(`\{` + pySpace + `*"issues"`)

// credoIssue is one issue of a Credo report: the fields the hook reads, each in its raw JSON form
// (nil when absent). Credo writes `line_no` as an integer and `check` and `message` as strings,
// but the hook reads every field leniently (lineOf, checkName, credoText), so a field of another
// type is never a decode error. `filename` is not read: the report is of the one file Credo ran on.
type credoIssue struct {
	LineNo  json.RawMessage
	Check   json.RawMessage
	Message json.RawMessage
}

// parseIssues is the `issues` list of the first JSON object in out that starts with an `issues`
// key and holds a list there, else found false. err is errIssueNotObject when that list holds
// something other than a JSON object.
func parseIssues(out string) (issues []credoIssue, found bool, err error) {
	for _, loc := range issuesStart.FindAllStringIndex(out, -1) {
		var obj map[string]json.RawMessage
		if json.NewDecoder(strings.NewReader(out[loc[0]:])).Decode(&obj) != nil {
			continue
		}
		var list []json.RawMessage
		if raw := obj["issues"]; len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &list) != nil {
			continue
		}
		issues = make([]credoIssue, len(list))
		for n, raw := range list {
			if issues[n], err = newIssue(raw); err != nil {
				return nil, true, err
			}
		}
		return issues, true, nil
	}
	return nil, false, nil
}

// newIssue is the issue of one JSON object (keys match exactly, the last of a repeated key wins), or
// errIssueNotObject.
func newIssue(raw json.RawMessage) (credoIssue, error) {
	var fields map[string]json.RawMessage
	if raw[0] != '{' || json.Unmarshal(raw, &fields) != nil {
		return credoIssue{}, errIssueNotObject
	}
	return credoIssue{LineNo: fields["line_no"], Check: fields["check"], Message: fields["message"]}, nil
}

// checkName is the part of an issue's check name after the last dot ("" when absent). A present
// check that is not a JSON string is errCheckNotString; the hook asks only for the issues it reports.
func (i credoIssue) checkName() (string, error) {
	if i.Check == nil {
		return "", nil
	}
	var s string
	if i.Check[0] != '"' || json.Unmarshal(i.Check, &s) != nil {
		return "", errCheckNotString
	}
	return s[strings.LastIndex(s, ".")+1:], nil
}

// credoCheck is the name of a check that Credo ships: they lie in these five categories (credo
// 1.7.19, lib/credo/check/). A project can name its own check Credo.Check.<something else>.
var credoCheck = regexp.MustCompile(`^(?:Elixir\.)?Credo\.Check\.(?:Consistency|Design|Readability|Refactor|Warning)\.`)

// fromCredo reports whether the issue is of a check that Credo ships, by its name.
func (i credoIssue) fromCredo() bool {
	var s string
	if json.Unmarshal(i.Check, &s) != nil {
		return false // no name to go by
	}
	return credoCheck.MatchString(s)
}

// credoText is the text of a raw JSON value in the report line: a string unquoted, a number as
// written, null and an absent field as None, booleans as True and False, a list or an object as
// compact JSON with sorted keys (kept byte-identical with 0.4.0 output, tests pin it).
func credoText(raw json.RawMessage) string {
	switch {
	case raw == nil || string(raw) == "null":
		return "None"
	case string(raw) == "true":
		return "True"
	case string(raw) == "false":
		return "False"
	case raw[0] == '"':
		var s string
		_ = json.Unmarshal(raw, &s) // valid: the report decoded
		return s
	case raw[0] == '{' || raw[0] == '[':
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		_ = dec.Decode(&v) // valid: the report decoded
		b, _ := json.Marshal(v)
		return string(b)
	}
	return string(raw) // a number, as written
}

// named is an issue on a changed line with its check name.
type named struct {
	credoIssue
	check string
}

// The first line of each file's message: blocking and advisory.
const (
	blockingPrefix = "Credo (blocking checks) on the lines you just changed; fix before continuing:\n"
	advisoryPrefix = "Credo on the lines you just changed (advisory; `mix credo --strict` is the gate, see .claude/rules/digest.md):\n"
	moreLine       = "\n(+NN more)" // the closing line in its two-digit form, kept free when not every issue fits
)

// render is the text for the issues on changed lines (blocking ones first, at most maxIssues, as
// many as fit in room units of b after the message's first line and the closing count, then a
// count of the rest), whether any is blocking and the issues the text names, or errCheckNotString
// when one of them has a check that is not a string. A blocking issue is named whatever the room
// (b.Max 0 = no cap, room is ignored). The text is empty when no issue is named.
func render(mine []credoIssue, rel string, b model.Budget, room int) (text string, isBlocking bool, shown []credoIssue, err error) {
	var first, rest []named
	for _, i := range mine {
		check, err := i.checkName()
		if err != nil {
			return "", false, nil, err
		}
		if blocking[check] {
			first = append(first, named{i, check})
		} else {
			rest = append(rest, named{i, check})
		}
	}
	ordered := append(first, rest...)
	capped := ordered[:min(len(ordered), maxIssues)]
	lines := make([]string, len(capped))
	for n, i := range capped {
		lines[n] = fmt.Sprintf("%s:%s: [%s] %s", rel, credoText(i.LineNo), i.check, credoText(i.Message))
	}
	prefix := advisoryPrefix
	if len(first) > 0 {
		prefix = blockingPrefix
	}
	room -= b.Len(prefix)
	n := b.Fit(lines, "\n", room)
	if n < len(ordered) { // the "more" line is printed
		n = b.Fit(lines, "\n", room-b.Len(moreLine))
	}
	n = max(n, min(len(first), len(capped)))
	if n == 0 {
		return "", false, nil, nil
	}
	for _, i := range capped[:n] {
		shown = append(shown, i.credoIssue)
	}
	text = strings.Join(lines[:n], "\n")
	if len(ordered) > n {
		text += fmt.Sprintf("\n(+%d more)", len(ordered)-n)
	}
	return text, len(first) > 0, shown, nil
}

// lineOf is an issue's line number as the changed-line lookup counts it: an integer, an integral
// float, or a boolean (true is 1).
func lineOf(issue credoIssue) (int, bool) {
	switch raw := string(issue.LineNo); {
	case raw == "true":
		return 1, true
	case raw == "false":
		return 0, true
	case raw == "" || raw[0] == '"' || raw[0] == '{' || raw[0] == '[' || raw == "null":
		return 0, false
	default: // a number, as written
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return int(n), true
		}
		if f, err := strconv.ParseFloat(raw, 64); err == nil && f == math.Trunc(f) && math.Abs(f) < 1<<31 {
			return int(f), true
		}
	}
	return 0, false
}

// onChangedLines is the issues on a changed line (all of them when all is true); an issue with no
// line number is kept only for the whole file. The result is a new slice; the input is never
// returned.
func onChangedLines(issues []credoIssue, lines map[int]bool, all bool) []credoIssue {
	if all {
		return slices.Clone(issues)
	}
	var out []credoIssue
	for _, is := range issues {
		if n, has := lineOf(is); has && lines[n] {
			out = append(out, is)
		}
	}
	return out
}

// errIssueNotObject is a Credo report whose issues list holds something other than a JSON object.
var errIssueNotObject = errkind.New(errkind.Decode, "credo issue is not a JSON object")

// errCheckNotString is a reported Credo issue whose "check" is not a JSON string.
var errCheckNotString = errkind.New(errkind.Decode, "credo issue check is not a string")
