package pathrules

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
)

// TestExplainSizeIsTheSizeOfTheOutput: the size explain reports for the hook is the size of what
// the hook adds in a real run, its pieces joined by a blank line as the dispatch joins them.
func TestExplainSizeIsTheSizeOfTheOutput(t *testing.T) {
	table, rules := map[string]any{}, map[string]string{}
	for i, name := range []string{"a.md", "b.md", "c.md"} {
		table[name], rules[name] = []string{"lib/**"}, strings.Repeat("ä😀x", 30*(i+1))
	}
	root, _ := newProject(t, table, rules)
	for _, c := range []struct {
		name   string
		budget int
	}{
		{"one block of lines", 0},
		{"a rule and the lines", len([]rune(block("a.md", rules["a.md"])))},
		{"three rules", DefaultBudget},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := env("", map[string]any{"budget_chars": json.Number(strconv.Itoa(c.budget))})
			sent := len(strings.Join(handle(t, event(root, "", "lib/x.ex"), e), "\n\n"))
			got := 0
			e.Explain = explain.New()
			handle(t, event(root, "", "lib/x.ex"), e)
			for _, p := range e.Explain.Pieces() {
				got += p.Size
			}
			if got != sent {
				t.Errorf("explain reports %d bytes, the hook sends %d", got, sent)
			}
		})
	}
}

// TestPathsAsYAMLReadsThem: valid YAML spellings of a `paths:` list, block and flow.
func TestPathsAsYAMLReadsThem(t *testing.T) {
	for _, c := range []struct{ name, front string }{
		// a quote inside a plain scalar is a plain character, so the comment after it is one
		{"apostrophe in a bare glob, then a comment", "paths:\n  - lib/it's/**  # note"},
		{"apostrophe in a bare flow item", "paths: [lib/it's/**, test/**]"},
		{"flow list over several lines", "paths: [\n  \"lib/**\",\n  \"test/**\"\n  ]"},
		{"closing bracket at the margin, comments, another key", "paths: [ # ours\n  test/**, # it's a note\n  # more\n  lib/**,\n]\nowner: me"},
		{"quoted items with a quote, a comma and a hash", "paths: ['it''s, not/**', \"a\\\", #b\", lib/**]"},
		{"flow list that opens on the next line", "paths:\n  [\n    'test/**',\n    \"lib/**\",\n  ]\nowner: me"},
		{"character class at the end of a line", "paths: [\n  test/**,\n  src/[ab],\n  lib/**\n]"},
		{"character class at the end of the last line", "paths: [\n  src/[ab],\n  lib/**, src/[ab]\n  , test/**\n]"},
		{"apostrophe in an inline string", "paths: test/**, lib/it's/** # note"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, logPath := newProject(t, map[string]any{}, map[string]string{"r.md": own(c.front, "BODY")})
			if diff := cmp.Diff([]string{"r.md"}, Matched(context.Background(), root, []string{"lib/it's/a.ex"})); diff != "" {
				t.Errorf("Matched (-want +got):\n%s\nlogged skips: %v", diff, skippedProjectRules(t, logPath))
			}
		})
	}
}
