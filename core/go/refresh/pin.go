package refresh

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
)

// maxRefLines bounds the lines of a buenzli.toml that are tried as its `ref` line (policy): each
// try parses the file again.
const maxRefLines = 8

// refSteps is the move of a `ref` to the release tag to, by hand.
func refSteps(to string) []string {
	return []string{
		fmt.Sprintf("set ref = %q in %s", to, fetchrules.ConfigName),
		"run `buenzli fetch-rules --root .`",
		"commit " + fetchrules.ConfigName + " and .claude/rules/",
	}
}

// replaceRef returns data, the text of a buenzli.toml, with the value of its top-level `ref`
// replaced by to; no other byte changes. The answer is proven by parsing it again: it holds what
// data holds except `ref`. A text where no single line can be edited that way is a *Refused.
func replaceRef(data []byte, to string) ([]byte, error) {
	var before map[string]any
	if _, err := tomlfile.Decode(string(data), &before); err != nil {
		return nil, fmt.Errorf("read %s: %w", fetchrules.ConfigName, err)
	}
	refused := func(reason string) error {
		return &Refused{Reason: fetchrules.ConfigName + reason, Steps: refSteps(to)}
	}
	old, ok := before["ref"].(string)
	if !ok {
		return nil, refused(" has no top-level `ref` with a string value")
	}
	line := regexp.MustCompile(`(?m)^\x{FEFF}?[ \t]*ref[ \t]*=[ \t]*["'](` + regexp.QuoteMeta(old) + `)["']`)
	found := line.FindAllSubmatchIndex(data, maxRefLines+1)
	if len(found) > maxRefLines {
		return nil, refused(fmt.Sprintf(" has more than %d lines that look like its `ref` line", maxRefLines))
	}
	before["ref"] = to
	for _, m := range found {
		// m[2]:m[3] is the value
		edited := slices.Concat(data[:m[2]], []byte(to), data[m[3]:])
		var after map[string]any
		if _, err := tomlfile.Decode(string(edited), &after); err == nil && reflect.DeepEqual(before, after) {
			return edited, nil
		}
	}
	return nil, refused(": `ref` is not written as one line `ref = \"<version>\"`")
}
