package fetchrules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// The validator's refusals, byte for byte, one case per message (every message the validator can give is pinned here or in config_test.go).
func TestValidateMessagesPinned(t *testing.T) {
	const files = "[[elixir.files]]\nname = \"liveview.md\"\nsources = [\"x\"]\n"
	cases := []struct{ name, text, want string }{
		{"stacks absent", "repo = \"x\"\nref = \"v\"\n", "buenzli.toml: `stacks` must be a list of strings (an empty list means core rules only)"},
		{"stacks not a list", "stacks = 3\n", "buenzli.toml: `stacks` must be a list of strings (an empty list means core rules only)"},
		{"stacks item not a string", "stacks = [1]\n", "buenzli.toml: `stacks` must be a list of strings (an empty list means core rules only)"},
		{"stack name", "stacks = [\"A\"]\n", "buenzli.toml: invalid stack name 'A'"},
		{"core type", androidCfg + "core = 1\n", "buenzli.toml: `core` must be true or false"},
		{"elixir with repo", elixirCfg + "repo = \"x\"\n", "buenzli.toml: `repo` is refused when \"elixir\" is listed: mix.lock pins the playbook sha (the dependency checkout); remove it"},
		{"elixir with ref", elixirCfg + "ref = \"x\"\n", "buenzli.toml: `ref` is refused when \"elixir\" is listed: mix.lock pins the playbook sha (the dependency checkout); remove it"},
		{"otp_app absent", "stacks = [\"elixir\"]\n", "buenzli.toml: \"elixir\" with core rules needs `otp_app = \"<otp_app>\"` (a lowercase letter, then lowercase letters, digits and _): it replaces `my_app` in the core globs"},
		{"otp_app bad without core", "stacks = [\"elixir\"]\ncore = false\notp_app = 1\n", "buenzli.toml: \"elixir\" with core rules needs `otp_app = \"<otp_app>\"` (a lowercase letter, then lowercase letters, digits and _): it replaces `my_app` in the core globs"},
		{"repo absent", "stacks = [\"a\"]\nref = \"v\"\n", "buenzli.toml: `repo` must be a non-empty string"},
		{"repo empty", "stacks = [\"a\"]\nrepo = \"\"\nref = \"v\"\n", "buenzli.toml: `repo` must be a non-empty string"},
		{"ref not a string", "stacks = [\"a\"]\nrepo = \"x\"\nref = 1\n", "buenzli.toml: `ref` must be a non-empty string"},
		{"repo dash", "stacks = [\"a\"]\nrepo = \"-x\"\nref = \"v\"\n", "buenzli.toml: `repo` must not start with '-'"},
		{"ref dash", "stacks = [\"a\"]\nrepo = \"x\"\nref = \"-v\"\n", "buenzli.toml: `ref` must not start with '-'"},
		{"otp_app without elixir", androidCfg + "otp_app = \"x\"\n", "buenzli.toml: `otp_app` is allowed only with \"elixir\" in `stacks`"},
		{"elixir table without elixir", androidCfg + "[elixir]\n", "buenzli.toml: [elixir] is allowed only with \"elixir\" in `stacks`"},
		{"modules not a table", androidCfg + "modules = 3\n", "buenzli.toml: [modules] maps a listed stack to a list of module names"},
		{"modules elixir key", androidCfg + "[modules]\nelixir = []\n", "buenzli.toml: [modules] takes no `elixir` key: the Elixir rule files are listed in [[elixir.files]]"},
		{"modules unlisted stack", androidCfg + "[modules]\ngo = []\n", "buenzli.toml: [modules] maps a listed stack to a list of module names"},
		{"modules not a list", androidCfg + "[modules]\nandroid = \"x\"\n", "buenzli.toml: [modules] maps a listed stack to a list of module names"},
		{"module name", androidCfg + "[modules]\nandroid = [\"Bad\"]\n", "buenzli.toml: invalid module name 'Bad' for stack 'android' (a-z, 0-9, _ and -)"},
		{"overrides not a table", androidCfg + "overrides = 3\n", "buenzli.toml: [overrides] maps an output name to a table"},
		{"override name", androidCfg + "[overrides.\"Bad\"]\n", "buenzli.toml: invalid override name 'Bad' (an output name such as android-testing.md)"},
		{"override not a table", androidCfg + "[overrides]\n\"a.md\" = 1\n", "buenzli.toml: [overrides.\"a.md\"] allows only `paths` and `skip`"},
		{"override paths", androidCfg + "[overrides.\"a.md\"]\npaths = \"x\"\n", "buenzli.toml: [overrides.\"a.md\"] paths must be a list of strings"},
		{"override of an elixir file", elixirCfg + files + "[overrides.\"liveview.md\"]\nskip = true\n", "buenzli.toml: [overrides.\"liveview.md\"] names an [[elixir.files]] file: set its `paths` in [[elixir.files]] (the mix task writes it)"},
		{"elixir not a table", elixirCfg + "elixir = 3\n", "buenzli.toml: `elixir` must be the [elixir] table"},
		{"elixir unknown key", elixirCfg + "[elixir]\nx = 1\n", "buenzli.toml: [elixir]: unknown key(s) 'x'; allowed: edits_file, files, house_dir"},
		{"house_dir empty", elixirCfg + "[elixir]\nhouse_dir = \"\"\n", "buenzli.toml: [elixir] `house_dir` must be a non-empty string"},
		{"edits_file type", elixirCfg + "[elixir]\nedits_file = 1\n", "buenzli.toml: [elixir] `edits_file` must be a non-empty string"},
		{"house_dir outside", elixirCfg + "[elixir]\nhouse_dir = \"../x\"\n", "buenzli.toml: [elixir] `house_dir` must be a relative path inside the project, without whitespace (got '../x'; the header names it)"},
		{"files not a list", elixirCfg + "[elixir]\nfiles = 3\n", "buenzli.toml: [elixir] `files` must be [[elixir.files]] tables"},
		{"files item not a table", elixirCfg + "[elixir]\nfiles = [1]\n", "buenzli.toml: [elixir] `files` must be [[elixir.files]] tables"},
		{"file name", elixirCfg + "[[elixir.files]]\nname = \"x.txt\"\nsources = [\"x\"]\n", "buenzli.toml: [[elixir.files]] #1: `name` must be a file name such as liveview.md (a-z, 0-9, then also _ . -, ending .md), got 'x.txt'"},
		{"file name absent", elixirCfg + "[[elixir.files]]\nsources = [\"x\"]\n", "buenzli.toml: [[elixir.files]] #1: `name` must be a file name such as liveview.md (a-z, 0-9, then also _ . -, ending .md), got None"},
		{"file name collides", elixirCfg + "[[elixir.files]]\nname = \"core-x.md\"\nsources = [\"x\"]\n", "buenzli.toml: [[elixir.files]] 'core-x.md': the name collides with the core-*.md files that fetch-rules writes; pick another name"},
		{"file name duplicate", elixirCfg + files + files, "buenzli.toml: [[elixir.files]] 'liveview.md': duplicate name"},
		{"file unknown key", elixirCfg + files + "x = 1\n", "buenzli.toml: [[elixir.files]] 'liveview.md': unknown key(s) 'x'; allowed: house, name, paths, sources"},
		{"file sources", elixirCfg + "[[elixir.files]]\nname = \"liveview.md\"\n", "buenzli.toml: [[elixir.files]] 'liveview.md': `sources` must be a non-empty list of strings"},
		{"file paths", elixirCfg + files + "paths = \"x\"\n", "buenzli.toml: [[elixir.files]] 'liveview.md': `paths` must be a list of strings"},
		{"file paths shorthand", elixirCfg + files + "paths = [\":foo\"]\n", "buenzli.toml: [[elixir.files]] 'liveview.md': unknown `paths` shorthand ':foo'; the only shorthand is :oban_workers"},
		{"file house", elixirCfg + files + "house = 1\n", "buenzli.toml: [[elixir.files]] 'liveview.md': `house` must be a string"},
		{"spec not a table", androidCfg + "spec = 3\n", "buenzli.toml: `spec` must be the [spec] table"},
		{"spec unknown key", androidCfg + "[spec]\nx = 1\n", "buenzli.toml: [spec]: unknown key(s) 'x'; allowed: choice, format, gate_allow, plans, specs, ui"},
		{"spec ui not a bool", androidCfg + "[spec]\nui = \"no\"\n", "buenzli.toml: [spec]: ui must be true or false"},
		{"spec specs", androidCfg + "[spec]\nspecs = []\n", "buenzli.toml: [spec] `specs` must be a non-empty list of strings"},
		{"spec choice", androidCfg + "[spec]\nchoice = \"x\"\n", "buenzli.toml: [spec] `choice` must be \"own\" or \"playbook\", got 'x'"},
		{"spec format", androidCfg + "[spec]\nchoice = \"own\"\nformat = 0\n", "buenzli.toml: [spec] `format` must be a positive integer, got 0"},
		{"spec format without choice", androidCfg + "[spec]\nformat = 1\n", "buenzli.toml: [spec] `format` is set without `choice`: add [spec] choice = \"own\" or \"playbook\", or remove `format`"},
		{"docs not a table", androidCfg + "docs = 3\n", "buenzli.toml: `docs` must be the [docs] table"},
		{"docs unknown key", androidCfg + "[docs]\nx = 1\n", "buenzli.toml: [docs]: unknown key(s) 'x'; allowed: choice, format"},
		{"docs choice", androidCfg + "[docs]\nchoice = 1\n", "buenzli.toml: [docs] `choice` must be \"own\" or \"playbook\", got 1"},
		{"docs format", androidCfg + "[docs]\nchoice = \"own\"\nformat = 1.5\n", "buenzli.toml: [docs] `format` must be a positive integer, got 1.5"},
		{"docs format too large", androidCfg + "[docs]\nchoice = \"own\"\nformat = 2147483648\n", "buenzli.toml: [docs] `format` must be a positive integer, got 2147483648"},
		{"docs format without choice", androidCfg + "[docs]\nformat = 1\n", "buenzli.toml: [docs] `format` is set without `choice`: add [docs] choice = \"own\" or \"playbook\", or remove `format`"},
		{"duplicate key", androidCfg + "stacks = [\"b\"]\n", "buenzli.toml: toml: line 4 (last key \"stacks\"): Key 'stacks' has already been defined."},
		{"key too deep", androidCfg + strings.Repeat("a.", 32) + "a = 1\n", "buenzli.toml: line 4: keys nested deeper than 32 levels; shorten the dotted key"},
		{"core_stack", androidCfg + "core_stack = \"x\"\n", "buenzli.toml: `core_stack` was removed in 0.4.0: list \"elixir\" in `stacks` with `otp_app` and run `mix buenzli.rules_sync`, which writes the core rules too (the 0.4.0 entry of CHANGELOG.md describes the conversion)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := refused(t, c.text); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

// Two faults in one file: the validator reports the one it checks first, whatever the document
// order. One case per table and per step boundary of validate (the precedence is the
// validator's, not the struct decoder's).
func TestValidateTwoFaultsReportTheFirstCheck(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"top keys before stacks", "stacks = 3\nzz = 1\n", "buenzli.toml: unknown key(s) 'zz'; allowed: code, core, docs, elixir, modules, otp_app, overrides, ref, refresh, repo, spec, stacks"},
		{"stacks before core", "core = 1\nstacks = [\"A\"]\n", "buenzli.toml: invalid stack name 'A'"},
		{"core before repo", "repo = \"x\"\ncore = 1\nstacks = [\"elixir\"]\n", "buenzli.toml: `core` must be true or false"},
		{"repo before otp_app", "otp_app = \"Bad\"\nref = \"x\"\nrepo = \"x\"\nstacks = [\"elixir\"]\n", "buenzli.toml: `repo` is refused when \"elixir\" is listed: mix.lock pins the playbook sha (the dependency checkout); remove it"},
		{"repo before ref", "ref = 1\nrepo = 1\nstacks = [\"a\"]\n", "buenzli.toml: `repo` must be a non-empty string"},
		{"ref before otp_app", "otp_app = \"x\"\nstacks = [\"a\"]\nrepo = \"x\"\n", "buenzli.toml: `ref` must be a non-empty string"},
		{"otp_app before elixir table", androidCfg + "otp_app = \"x\"\n[elixir]\n", "buenzli.toml: `otp_app` is allowed only with \"elixir\" in `stacks`"},
		{"elixir table before modules", androidCfg + "[elixir]\n[modules]\ngo = []\n", "buenzli.toml: [elixir] is allowed only with \"elixir\" in `stacks`"},
		{"modules elixir key before unlisted stack", androidCfg + "[modules]\ngo = []\nelixir = []\n", "buenzli.toml: [modules] takes no `elixir` key: the Elixir rule files are listed in [[elixir.files]]"},
		{"modules before overrides", androidCfg + "[overrides.\"Bad\"]\n[modules]\ngo = []\n", "buenzli.toml: [modules] maps a listed stack to a list of module names"},
		{"module names in document order", "stacks = [\"a\", \"b\"]\nrepo = \"x\"\nref = \"v\"\n[modules]\nb = [\"B2\"]\na = [\"A1\"]\n", "buenzli.toml: invalid module name 'B2' for stack 'b' (a-z, 0-9, _ and -)"},
		{"overrides in document order", androidCfg + "[overrides.\"zz.md\"]\nbad = 1\n[overrides.\"Bad\"]\n", "buenzli.toml: [overrides.\"zz.md\"] allows only `paths` and `skip`"},
		{"override keys before paths type", androidCfg + "[overrides.\"a.md\"]\npaths = 1\nbad = 1\n", "buenzli.toml: [overrides.\"a.md\"] allows only `paths` and `skip`"},
		{"overrides before elixir table", elixirCfg + "[elixir]\nx = 1\n[overrides.\"Bad\"]\n", "buenzli.toml: invalid override name 'Bad' (an output name such as android-testing.md)"},
		{"elixir unknown key before house_dir", elixirCfg + "[elixir]\nhouse_dir = \"\"\nx = 1\n", "buenzli.toml: [elixir]: unknown key(s) 'x'; allowed: edits_file, files, house_dir"},
		{"house_dir before edits_file", elixirCfg + "[elixir]\nedits_file = 1\nhouse_dir = 1\n", "buenzli.toml: [elixir] `house_dir` must be a non-empty string"},
		{"edits_file before house_dir path", elixirCfg + "[elixir]\nhouse_dir = \"/abs\"\nedits_file = 1\n", "buenzli.toml: [elixir] `edits_file` must be a non-empty string"},
		{"house_dir path before files", elixirCfg + "[elixir]\nfiles = 3\nhouse_dir = \"/abs\"\n", "buenzli.toml: [elixir] `house_dir` must be a relative path inside the project, without whitespace (got '/abs'; the header names it)"},
		{"files shape before a file's name", elixirCfg + "[elixir]\nfiles = [{ name = \"X\" }, 1]\n", "buenzli.toml: [elixir] `files` must be [[elixir.files]] tables"},
		{"first file before second", elixirCfg + "[[elixir.files]]\nname = \"a.md\"\n[[elixir.files]]\nname = \"X\"\n", "buenzli.toml: [[elixir.files]] 'a.md': `sources` must be a non-empty list of strings"},
		{"file name before unknown key", elixirCfg + "[[elixir.files]]\nx = 1\nname = \"X\"\n", "buenzli.toml: [[elixir.files]] #1: `name` must be a file name such as liveview.md (a-z, 0-9, then also _ . -, ending .md), got 'X'"},
		{"file collision before unknown key", elixirCfg + "[[elixir.files]]\nx = 1\nname = \"core-a.md\"\n", "buenzli.toml: [[elixir.files]] 'core-a.md': the name collides with the core-*.md files that fetch-rules writes; pick another name"},
		{"file duplicate before unknown key", elixirCfg + "[[elixir.files]]\nname = \"a.md\"\nsources = [\"x\"]\n[[elixir.files]]\nx = 1\nname = \"a.md\"\n", "buenzli.toml: [[elixir.files]] 'a.md': duplicate name"},
		{"file unknown key before sources", elixirCfg + "[[elixir.files]]\nname = \"a.md\"\nx = 1\n", "buenzli.toml: [[elixir.files]] 'a.md': unknown key(s) 'x'; allowed: house, name, paths, sources"},
		{"file sources before paths", elixirCfg + "[[elixir.files]]\nhouse = 1\npaths = 1\nname = \"a.md\"\n", "buenzli.toml: [[elixir.files]] 'a.md': `sources` must be a non-empty list of strings"},
		{"file paths before house", elixirCfg + "[[elixir.files]]\nhouse = 1\npaths = 1\nname = \"a.md\"\nsources = [\"x\"]\n", "buenzli.toml: [[elixir.files]] 'a.md': `paths` must be a list of strings"},
		{"file shorthand before house", elixirCfg + "[[elixir.files]]\nhouse = 1\npaths = [\":x\"]\nname = \"a.md\"\nsources = [\"x\"]\n", "buenzli.toml: [[elixir.files]] 'a.md': unknown `paths` shorthand ':x'; the only shorthand is :oban_workers"},
		{"elixir table before override collision", elixirCfg + "[overrides.\"liveview.md\"]\n[elixir]\nx = 1\n", "buenzli.toml: [elixir]: unknown key(s) 'x'; allowed: edits_file, files, house_dir"},
		{"override collision before spec", elixirCfg + "[spec]\nx = 1\n[overrides.\"a.md\"]\n[[elixir.files]]\nname = \"a.md\"\nsources = [\"x\"]\n", "buenzli.toml: [overrides.\"a.md\"] names an [[elixir.files]] file: set its `paths` in [[elixir.files]] (the mix task writes it)"},
		{"spec unknown key before specs", androidCfg + "[spec]\nspecs = []\nx = 1\n", "buenzli.toml: [spec]: unknown key(s) 'x'; allowed: choice, format, gate_allow, plans, specs, ui"},
		{"spec specs before plans", androidCfg + "[spec]\nplans = []\nspecs = []\n", "buenzli.toml: [spec] `specs` must be a non-empty list of strings"},
		{"spec lists before choice", androidCfg + "[spec]\nchoice = 1\ngate_allow = []\n", "buenzli.toml: [spec] `gate_allow` must be a non-empty list of strings"},
		{"spec choice before format", androidCfg + "[spec]\nformat = 0\nchoice = 1\n", "buenzli.toml: [spec] `choice` must be \"own\" or \"playbook\", got 1"},
		{"spec before docs", androidCfg + "[docs]\nx = 1\n[spec]\ny = 1\n", "buenzli.toml: [spec]: unknown key(s) 'y'; allowed: choice, format, gate_allow, plans, specs, ui"},
		{"docs unknown key before choice", androidCfg + "[docs]\nchoice = 1\nx = 1\n", "buenzli.toml: [docs]: unknown key(s) 'x'; allowed: choice, format"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := refused(t, c.text); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

// The lenient readers (Spec, Choices) validate only their tables: a fault elsewhere does not reach
// them, and between their own tables the first check wins.
func TestPartialReadersTwoFaults(t *testing.T) {
	pc, err := ParseConfig([]byte("stacks = [\"A\"]\ncore = 1\n[docs]\nchoice = 1\n[spec]\nspecs = [\"s/*.md\"]\nchoice = \"own\"\n"), ConfigName)
	if err != nil {
		t.Fatal(err)
	}
	st, err := pc.Spec()
	if err != nil {
		t.Errorf("Spec() error = %v, want the [spec] table", err)
	}
	if diff := cmp.Diff(&SpecTable{Specs: []string{"s/*.md"}, Choice: Choice{Value: "own", Set: true}}, st); diff != "" {
		t.Errorf("Spec() mismatch (-want +got):\n%s", diff)
	}
	want := "buenzli.toml: [docs] `choice` must be \"own\" or \"playbook\", got 1"
	if _, err := pc.Choices(); err == nil || err.Error() != want {
		t.Errorf("Choices error = %v, want %s", err, want)
	}
	pc, err = ParseConfig([]byte("[docs]\nchoice = \"own\"\nformat = 2\n[spec]\nplans = [\"p\"]\nchoice = \"playbook\"\n"), ConfigName)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pc.Choices()
	wantChoices := Choices{Docs: Choice{Value: "own", Format: 2, Set: true}, Spec: Choice{Value: "playbook", Set: true}}
	if err != nil || got != wantChoices {
		t.Errorf("Choices = %+v, %v, want %+v", got, err, wantChoices)
	}
}

// TestValidatedConfigFields pins the result of a full config: every field the struct decoding
// fills, the defaults and the nil-or-empty forms.
func TestValidatedConfigFields(t *testing.T) {
	text := "stacks = [\"elixir\", \"android\"]\notp_app = \"demo_app\"\ncore = true\n" +
		"[modules]\nandroid = [\"compose\", \"room\"]\n" +
		"[overrides.\"zz.md\"]\nskip = 1\n[overrides.\"aa.md\"]\npaths = []\n[overrides.\"bb.md\"]\npaths = [\"x/**\"]\nskip = \"\"\n" +
		"[elixir]\nhouse_dir = \"rules/mine\"\n" +
		"[[elixir.files]]\nname = \"liveview.md\"\nsources = [\"phoenix:liveview\"]\n" +
		"[[elixir.files]]\nname = \"oban.md\"\nsources = [\"oban:workers\", \"x\"]\npaths = [\":oban_workers\"]\nhouse = \"\"\n" +
		"[spec]\ngate_allow = [\"docs/**\"]\nchoice = \"own\"\nformat = 1\n" +
		"[docs]\nchoice = \"playbook\"\n"
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ConfigName), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	otp, empty := "demo_app", ""
	want := &Config{
		Stacks: []string{"elixir", "android"}, Core: true, OTPApp: &otp,
		Modules:       map[string][]string{"android": {"compose", "room"}},
		OverrideNames: []string{"zz.md", "aa.md", "bb.md"},
		Overrides: map[string]Override{
			"zz.md": {Skip: int64(1), HasSkip: true},
			"aa.md": {Paths: []string{}, HasPaths: true},
			"bb.md": {Paths: []string{"x/**"}, HasPaths: true, Skip: "", HasSkip: true},
		},
		Elixir: &ElixirTable{HouseDir: "rules/mine", HouseDirSet: true, EditsFile: "rules/upstream_edits.exs", Files: []ElixirFile{
			{Name: "liveview.md", Sources: []string{"phoenix:liveview"}, Paths: []string{}},
			{Name: "oban.md", Sources: []string{"oban:workers", "x"}, Paths: []string{":oban_workers"}, House: &empty},
		}},
		Spec: &SpecTable{GateAllow: []string{"docs/**"}, Choice: Choice{Value: "own", Format: 1, Set: true}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Load(full config) mismatch (-want +got):\n%s", diff)
	}
	got = accepted(t, "stacks = []\nrepo = \"r\"\nref = \"v\"\ncore = false\n[modules]\n")
	want = &Config{Repo: "r", Ref: "v", Stacks: []string{}, Modules: map[string][]string{}, Overrides: map[string]Override{}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Load(minimal config) mismatch (-want +got):\n%s", diff)
	}
	got = accepted(t, androidCfg+"[modules]\nandroid = []\n")
	if names, ok := got.Modules["android"]; !ok || names != nil {
		t.Errorf("empty module list = %#v, %v, want a nil list under the key", names, ok)
	}
	got = accepted(t, elixirCfg)
	if got.Elixir == nil || got.Elixir.Files != nil || got.Elixir.HouseDir != "rules/house" {
		t.Errorf("elixir defaults = %#v", got.Elixir)
	}
}
