package credochanged

import (
	"encoding/json"
	"regexp"
	"strings"
)

// issue is one issue of a Credo report (credo 1.7.19, Credo.CLI.Output.Formatter.JSON). The report is
// of the one file Credo ran on.
type issue struct {
	Line    int    `json:"line_no"` // 0 = the report has null: the issue is of the file
	Check   string `json:"check"`
	Message string `json:"message"`
}

// reportStart is where a report may start: the output holds what the compiler prints too.
var reportStart = regexp.MustCompile(`\{\s*"issues"`)

// parseIssues is the issues of the first report in out; found is false without one.
func parseIssues(out string) (issues []issue, found bool) {
	type report struct {
		Issues []issue `json:"issues"`
	}
	r, found := firstJSON(out, reportStart, func(r report) bool { return r.Issues != nil })
	return r.Issues, found
}

// infoStart is where the answer of `credo info --verbose` may start (credo 1.7.19,
// Credo.CLI.Command.Info.InfoCommand).
var infoStart = regexp.MustCompile(`\{\s*"(?:config|system)"`)

// parseFiles is the files that `credo info --verbose` lists, nil without its answer.
func parseFiles(out string) []string {
	type info struct {
		Config struct {
			Files []string `json:"files"`
		} `json:"config"`
	}
	i, _ := firstJSON(out, infoStart, func(i info) bool { return i.Config.Files != nil })
	return i.Config.Files
}

// firstJSON is the first value in out that starts where start matches and is one that whole accepts.
func firstJSON[T any](out string, start *regexp.Regexp, whole func(T) bool) (value T, found bool) {
	for _, at := range start.FindAllStringIndex(out, -1) {
		var v T
		if json.NewDecoder(strings.NewReader(out[at[0]:])).Decode(&v) == nil && whole(v) {
			return v, true
		}
	}
	return value, false
}

// name is the check's name without its module path.
func (i issue) name() string { return i.Check[strings.LastIndex(i.Check, ".")+1:] }

// credoCheck is the name of a check that Credo ships: they lie in these five categories (credo
// 1.7.19, lib/credo/check/). A project can name its own check Credo.Check.<something else>.
var credoCheck = regexp.MustCompile(`^(?:Elixir\.)?Credo\.Check\.(?:Consistency|Design|Readability|Refactor|Warning)\.`)

// fromCredo reports whether the issue is of a check that Credo ships, by its name.
func (i issue) fromCredo() bool { return credoCheck.MatchString(i.Check) }
