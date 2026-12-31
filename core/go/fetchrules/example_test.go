package fetchrules

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestExampleConfig: the example config of the Elixir package takes every rule file and module of
// this repository, each with its globs, and what stands there in comments is valid too.
func TestExampleConfig(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "stacks", "elixir", "checks", "buenzli.toml.example"))
	if err != nil {
		t.Fatal(err)
	}
	playbook := realElixirPlaybook(t)
	want := map[string][]string{}
	for rel, text := range playbook {
		if !strings.HasPrefix(rel, "stacks/") || strings.HasSuffix(rel, "/README.md") {
			continue
		}
		globs, _, _, err := splitFrontmatter(text)
		if err != nil {
			t.Fatal(err)
		}
		for i, g := range globs {
			globs[i] = strings.ReplaceAll(g, "my_app", "shop")
		}
		want[filepath.Base(rel)] = globs
	}
	p := newElixirProjectOf(t, playbook, "")
	writeCfg(t, p.root, string(data))
	p.written()
	table := p.table()
	for name, globs := range want {
		p.read(name)
		if diff := cmp.Diff(globs, table[name]); diff != "" && len(globs) > 0 {
			t.Errorf("globs of %s (-want +got):\n%s", name, diff)
		}
	}

	key := regexp.MustCompile(`(?m)^# (\[.*\]|\w+ *= .*)$`)
	writeCfg(t, p.root, key.ReplaceAllString(string(data), "$1"))
	p.write("rules/house/liveview.md", "# House\n")
	p.write("rules/upstream_edits.exs", "[]\n")
	p.written()
	if got := p.read("liveview.md"); !strings.Contains(got, "usage-rules/liveview.md") || !strings.Contains(got, "\"lib/other_name_web/**\"") {
		t.Errorf("liveview.md with the commented keys in effect = %q", got[:min(400, len(got))])
	}
	if !slices.Contains(p.table()["oban.md"], "lib/**/workers/**") {
		t.Errorf("oban.md loads on %v, want the playbook's globs beside the shorthand", p.table()["oban.md"])
	}
}
