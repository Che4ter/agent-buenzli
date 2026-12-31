package fetchrules

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/google/go-cmp/cmp"
)

func TestSelectUI(t *testing.T) {
	const both = "a\n<!-- ui:begin -->\nscreen\n<!-- ui:end -->\nb\n<!-- no-ui:begin -->\nunit\n<!-- no-ui:end -->\nc\n"
	for _, tc := range []struct {
		name, text string
		ui         bool
		want       string
		marked     bool
		problem    string // the start of the error; "" for none
	}{
		{"with a UI", both, true, "a\nscreen\nb\nc\n", true, ""},
		{"without a UI", both, false, "a\nb\nunit\nc\n", true, ""},
		{"no markers", "a\n\nui:begin\n<!-- a comment -->", false, "a\n\nui:begin\n<!-- a comment -->", false, ""},
		{"empty", "", true, "", false, ""},
		{"CRLF", strings.ReplaceAll(both, "\n", "\r\n"), false, "a\r\nb\r\nunit\r\nc\r\n", true, ""},
		{"no final newline", "a\n<!-- ui:begin -->\nb\n<!-- ui:end -->", true, "a\nb\n", true, ""},
		{"nested", "<!-- ui:begin -->\na\n<!-- ui:begin -->\n<!-- ui:end -->\n<!-- ui:end -->\n", true, "a\n", true, "line 3: "},
		{"crossed", "<!-- ui:begin -->\na\n<!-- no-ui:begin -->\n<!-- ui:end -->\nb\n<!-- no-ui:end -->\n", true, "a\nb\n", true, "line 3: "},
		{"wrong end", "<!-- ui:begin -->\na\n<!-- no-ui:end -->\n", false, "a\n", true, "line 3: "},
		{"end without begin", "a\n<!-- ui:end -->\n", true, "a\n", true, "line 2: "},
		{"unclosed", "a\n<!-- no-ui:begin -->\nb\n", true, "a\nb\n", true, "line 2: "},
		{"misspelled word", "<!-- ui:start -->\na\n", true, "a\n", true, "line 1: "},
		{"misspelled name", "<!-- noui:begin -->\na\n", true, "a\n", true, "line 1: "},
		{"another case", "<!-- UI:begin -->\na\n", true, "a\n", true, "line 1: "},
		{"indented", "  <!-- ui:begin -->\na\n", true, "a\n", true, "line 1: "},
		{"trailing blank", "<!-- ui:begin --> \na\n", true, "a\n", true, "line 1: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, marked, err := SelectUI(tc.text, tc.ui)
			if got != tc.want || marked != tc.marked {
				t.Errorf("SelectUI(%q, %v) = %q, %v, want %q, %v", tc.text, tc.ui, got, marked, tc.want, tc.marked)
			}
			if tc.problem == "" {
				if err != nil {
					t.Errorf("SelectUI(%q, %v) error = %v, want none", tc.text, tc.ui, err)
				}
				return
			}
			var refusal *Error
			if !errors.As(err, &refusal) || !strings.HasPrefix(refusal.Error(), tc.problem) {
				t.Errorf("SelectUI(%q, %v) error = %v, want an *Error starting %q", tc.text, tc.ui, err, tc.problem)
			}
		})
	}
}

var realPlaybook = filepath.Join("..", "..", "..")

// specText is the core-spec.md that fetch-rules writes from the real playbook for stacks and ui
// (nil: no [spec] table), and the notes of the run.
func specText(t *testing.T, stacks []string, ui *bool) (string, []string) {
	t.Helper()
	app := "demo"
	cfg := &projconfig.Config{Core: true, Stacks: stacks, OTPApp: &app}
	if ui != nil {
		cfg.Spec = &projconfig.SpecTable{UI: ui}
	}
	files, _, notes, err := job{root: t.TempDir(), cfg: cfg, playbook: realPlaybook, sha: strings.Repeat("a", 40)}.build()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if filepath.Base(f.rel) == "core-spec.md" {
			return f.text, notes
		}
	}
	t.Fatalf("build(%v) wrote no core-spec.md", stacks)
	return "", nil
}

var specIDRe = regexp.MustCompile(`(?m)^- \*\*(SPEC-\d+)\*\*`)

// specIDs is the ids of the rule lines of text, sorted.
func specIDs(text string) []string {
	var ids []string
	for _, m := range specIDRe.FindAllStringSubmatch(text, -1) {
		ids = append(ids, m[1])
	}
	slices.Sort(ids)
	return ids
}

func TestCoreSpecWithoutUI(t *testing.T) {
	ui := false
	for name, stacks := range map[string][]string{"no stack": {}, "go": {"go"}, "rust": {"rust"}, "elixir": {"elixir"}} {
		t.Run(name, func(t *testing.T) {
			text, notes := specText(t, stacks, &ui)
			if diff := cmp.Diff([]string{"SPEC-05", "SPEC-09", "SPEC-10", "SPEC-11"}, specIDs(text)); diff != "" {
				t.Errorf("rule ids of core-spec.md, ui = false (-want +got):\n%s", diff)
			}
			for _, want := range []string{
				"> **Status (YYYY-MM-DD):** current", "Spec review: <verdict>",
				"`Unit (new/existing) | Responsibility | May depend on | Entry points | Owns data`",
				"`Structure and boundaries: not applicable: <reason>`", "GODESIGN-01 to GODESIGN-04",
				"RSDESIGN-09, RSDESIGN-10, RSDESIGN-11 and RSDESIGN-20 (`rust-design.md`)",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("core-spec.md, ui = false, lacks %q", want)
				}
			}
			for _, unwanted := range []string{"ui:begin", "ui:end", "Screens, actors and data flow", "LiveView"} {
				if strings.Contains(text, unwanted) {
					t.Errorf("core-spec.md, ui = false, contains %q", unwanted)
				}
			}
			if len(notes) != 0 {
				t.Errorf("notes = %q, want none", notes)
			}
		})
	}
}

func TestCoreSpecWithUIKeepsItsText(t *testing.T) {
	yes := true
	for name, ui := range map[string]*bool{"no [spec]": nil, "ui = true": &yes} {
		t.Run(name, func(t *testing.T) {
			text, notes := specText(t, []string{"elixir"}, ui)
			want := []string{"SPEC-01", "SPEC-02", "SPEC-03", "SPEC-04", "SPEC-05", "SPEC-06", "SPEC-07", "SPEC-08", "SPEC-09", "SPEC-11", "SPEC-12"}
			if diff := cmp.Diff(want, specIDs(text)); diff != "" {
				t.Errorf("rule ids of core-spec.md with a UI (-want +got):\n%s", diff)
			}
			for _, unwanted := range []string{"ui:begin", "ui:end", "May depend on", "GODESIGN", "RSDESIGN"} {
				if strings.Contains(text, unwanted) {
					t.Errorf("core-spec.md with a UI contains %q", unwanted)
				}
			}
			if len(notes) != 0 {
				t.Errorf("notes = %q, want none", notes)
			}
		})
	}
}

// TestUIMarkersOfThePlaybook: every rule file of the real playbook has well-formed blocks, and none
// under stacks/elixir has any (mix buenzli.rules_sync copies those without SelectUI).
func TestUIMarkersOfThePlaybook(t *testing.T) {
	for _, glob := range []string{"core/rules/*.md", "stacks/*/rules/*.md", "stacks/*/modules/*.md"} {
		paths, err := filepath.Glob(filepath.Join(realPlaybook, filepath.FromSlash(glob)))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			if filepath.Base(path) == "README.md" {
				continue
			}
			src, err := readText(path)
			if err != nil {
				t.Fatal(err)
			}
			_, marked, err := SelectUI(src, true)
			if err != nil {
				t.Errorf("SelectUI(%s) error = %v, want none", path, err)
			}
			if rel, _ := filepath.Rel(realPlaybook, path); marked && strings.HasPrefix(filepath.ToSlash(rel), "stacks/elixir/") {
				t.Errorf("%s has ui markers; mix buenzli.rules_sync would copy them", rel)
			}
		}
	}
}

// uiPlaybook is a playbook whose one core file is core-spec.md with the given text.
func uiPlaybook(t *testing.T, spec string) (string, string) {
	t.Helper()
	return playbookOf(t, map[string]string{
		"core/rules/README.md":    "## Globs per stack\n\n| Stack | `core-spec.md` |\n|---|---|\n| None | `docs/**/specs/*.md` |\n",
		"core/rules/core-spec.md": spec,
	})
}

func TestNoUINoteForAnOlderRef(t *testing.T) {
	const note = "note: [spec] ui = false: core-spec.md at this ref predates the text for a project without a UI"
	const marked = "<!-- ui:begin -->\nscreen\n<!-- ui:end -->\n"
	for _, tc := range []struct {
		name, spec, table string
		notes             int
	}{
		{"older ref, ui = false", "# S\n", "[spec]\nui = false\n", 1},
		{"older ref, skipped file", "# S\n", "[spec]\nui = false\n[overrides.\"core-spec.md\"]\nskip = true\n", 0},
		{"older ref, a UI", "# S\n", "", 0},
		{"marked source, ui = false", marked, "[spec]\nui = false\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, sha := uiPlaybook(t, tc.spec)
			root := t.TempDir()
			writeCfg(t, root, "repo = "+jsonStr(repo)+"\nref = \""+sha+"\"\nstacks = []\n"+tc.table)
			code, _, errs := runMain(t, root)
			if got := strings.Count(errs, note); code != 0 || got != tc.notes {
				t.Errorf("fetch-rules = %d, stderr %q; want 0 and %d note(s)", code, errs, tc.notes)
			}
		})
	}
}

// TestMalformedMarkerIsRefused: exit 2 naming file and line, nothing written.
func TestMalformedMarkerIsRefused(t *testing.T) {
	repo, sha := uiPlaybook(t, "---\npaths: []\n---\n# S\n<!-- ui:begin -->\nscreen\n")
	root := t.TempDir()
	writeCfg(t, root, "repo = "+jsonStr(repo)+"\nref = \""+sha+"\"\nstacks = []\n")
	code, _, errs := runMain(t, root)
	if want := "core/rules/core-spec.md: line 5: the ui block is never closed"; code != 2 || !strings.Contains(errs, want) {
		t.Errorf("fetch-rules = %d, stderr %q; want 2, %q", code, errs, want)
	}
	if _, err := os.Lstat(filepath.Join(root, ".claude")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("fetch-rules wrote .claude: Lstat error = %v, want not exist", err)
	}
}

var shBlockRe = regexp.MustCompile("(?s)\n```sh\n(.*?)```\n")

// TestHandCopyRecipe runs the `sh` block of core/rules/README.md for both kinds of project: each
// copy has the body that SelectUI gives.
func TestHandCopyRecipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the recipe is a POSIX shell script")
	}
	readme, err := readText(filepath.Join(realPlaybook, "core", "rules", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	blocks := shBlockRe.FindAllStringSubmatch(readme, -1)
	if len(blocks) != 1 {
		t.Fatalf("core/rules/README.md has %d sh blocks, want 1", len(blocks))
	}
	src, err := filepath.Abs(realPlaybook)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, drop string
		ui         bool
	}{{"with a UI", "no-ui", true}, {"without a UI", "ui", false}} {
		t.Run(tc.name, func(t *testing.T) {
			script := blocks[0][1]
			for _, r := range [][2]string{{"<scratch>/agent-buenzli", "'" + src + "'"}, {"app=<app>", "app=demo"}, {"drop=no-ui", "drop=" + tc.drop}} {
				if strings.Count(script, r[0]) != 1 {
					t.Fatalf("the recipe has %q %d times, want once", r[0], strings.Count(script, r[0]))
				}
				script = strings.Replace(script, r[0], r[1], 1)
			}
			dir := t.TempDir()
			rules := filepath.Join(dir, ".claude", "rules")
			if err := os.MkdirAll(rules, 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), "sh", "-c", script+"\nexit 0\n") // the last grep finds nothing: exit 1
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
				t.Fatalf("recipe: %v, output %q; want no error and no output", err, out)
			}
			sources, err := filepath.Glob(filepath.Join(src, "core", "rules", "core-*.md"))
			if err != nil || len(sources) == 0 {
				t.Fatalf("core rule files: %v, %v", sources, err)
			}
			for _, source := range sources {
				text, err := readText(source)
				if err != nil {
					t.Fatal(err)
				}
				chosen, _, err := SelectUI(text, tc.ui)
				if err != nil {
					t.Fatal(err)
				}
				copied, err := readText(filepath.Join(rules, filepath.Base(source)))
				if err != nil {
					t.Fatal(err)
				}
				_, _, want, _ := splitFrontmatter(chosen)
				_, _, got, _ := splitFrontmatter(copied)
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("copy of %s (-want +got):\n%s", filepath.Base(source), diff)
				}
			}
			left, err := filepath.Glob(filepath.Join(rules, "*.bak"))
			if err != nil || len(left) != 0 {
				t.Errorf("backup files left: %v, %v", left, err)
			}
		})
	}
}
