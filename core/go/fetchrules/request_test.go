package fetchrules

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/rulerequest"
)

// elixirPlaybook is a small playbook with the Elixir stack, one core file and a second stack.
var elixirPlaybook = map[string]string{
	"core/rules/README.md":              "## Globs per stack\n\n| Stack | `core-time.md` |\n|---|---|\n| Elixir | `lib/my_app/**`, `test/**` |\n| Go | `**/internal/**` |\n",
	"core/rules/core-time.md":           "# Time\n",
	"stacks/elixir/rules/README.md":     "not a rule file\n",
	"stacks/elixir/rules/digest.md":     "<!-- not copied\n-->\n\n# Digest\n",
	"stacks/elixir/rules/liveview.md":   "---\npaths:\n  - \"lib/my_app_web/**\"\n---\n<!-- not copied -->\n# LiveView\n\nold line\n",
	"stacks/elixir/rules/testing.md":    "---\npaths:\n  - \"test/**\"\n  - \"config/test.exs\"\n---\n# Testing\n\n<!-- copied -->\n",
	"stacks/elixir/modules/oban.md":     "---\npaths:\n  - \"lib/**/workers/**\"\n---\n# Oban\n",
	"stacks/elixir/modules/unlisted.md": "# Unlisted\n",
	"stacks/elixir/modules/testing.md":  "# The name of a rule file\n",
	"stacks/go/rules/api.md":            "---\npaths:\n  - \"**/*.go\"\n---\n# Go\n",
}

// elixirProject is a project of the test with its request.
type elixirProject struct {
	t         *testing.T
	root, sha string
	req       *rulerequest.Request
}

func newElixirProject(t *testing.T, config string) *elixirProject {
	t.Helper()
	return newElixirProjectOf(t, elixirPlaybook, config)
}

func newElixirProjectOf(t *testing.T, playbook map[string]string, config string) *elixirProject {
	t.Helper()
	repo, sha := playbookOf(t, playbook)
	p := &elixirProject{t: t, root: t.TempDir(), sha: sha}
	p.req = &rulerequest.Request{Version: 1, By: "mix buenzli.rules_sync", Formerly: []string{"mix former.sync"}, App: "shop",
		Playbook: rulerequest.Package{Name: "buenzli_elixir", Path: repo, Version: sha},
		Packages: []rulerequest.Package{{Name: "phoenix", Path: filepath.Join(p.root, "deps", "phoenix"), Version: "1.8.1"}}}
	p.write("deps/phoenix/usage-rules/liveview.md", "<!-- kept -->\r\n# Upstream\r\n\r\nold advice\r\n\r\nmore\r\n")
	p.config(config)
	return p
}

func (p *elixirProject) config(text string) { writeCfg(p.t, p.root, "stacks = [\"elixir\"]\n"+text) }

func (p *elixirProject) write(rel, text string) {
	p.t.Helper()
	path := filepath.Join(p.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

func (p *elixirProject) run(args ...string) (code int, stdout, stderr string) {
	p.t.Helper()
	data, err := json.Marshal(p.req)
	if err != nil {
		p.t.Fatal(err)
	}
	file := filepath.Join(p.t.TempDir(), "request.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		p.t.Fatal(err)
	}
	return runMainWith(p.t, Options{}, p.root, append([]string{"--request", file}, args...)...)
}

// written runs a write that has to work and returns what it said on stderr.
func (p *elixirProject) written() string {
	p.t.Helper()
	code, _, errs := p.run()
	if code != 0 {
		p.t.Fatalf("write = %d %q", code, errs)
	}
	return errs
}

func (p *elixirProject) read(name string) string {
	p.t.Helper()
	data, err := os.ReadFile(filepath.Join(p.root, ".claude", "rules", name))
	if err != nil {
		p.t.Fatal(err)
	}
	return string(data)
}

func (p *elixirProject) table() map[string][]string {
	p.t.Helper()
	var table map[string][]string
	if err := json.Unmarshal([]byte(p.read("glob-table.json")), &table); err != nil {
		p.t.Fatal(err)
	}
	return table
}

// refuses runs a write and a check that both have to be refused with want, nothing written.
func (p *elixirProject) refuses(want string) {
	p.t.Helper()
	before := snapshot(p.t, p.root)
	for _, args := range [][]string{nil, {"--check"}} {
		if code, out, errs := p.run(args...); code != 2 || !strings.Contains(errs, want) {
			p.t.Errorf("run(%v) = %d %q %q, want 2 and %q", args, code, out, errs, want)
		}
	}
	if diff := cmp.Diff(before, snapshot(p.t, p.root)); diff != "" {
		p.t.Errorf("a refused run changed files (-before +after):\n%s", diff)
	}
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestRequestWritesEveryFile: the whole text of each kind of file, the table, and a check that finds
// nothing.
func TestRequestWritesEveryFile(t *testing.T) {
	p := newElixirProject(t, "[modules]\nelixir = [\"oban\"]\n"+
		"[overrides.\"liveview.md\"]\nupstream = [\"phoenix:liveview\"]\n"+
		"[overrides.\"testing.md\"]\nhouse = \"tests.md\"\nadd_paths = [\"bench/**\", \"test/**\"]\n"+
		"[overrides.\"oban.md\"]\nadd_paths = [\":oban_workers\"]\n"+
		"[overrides.\"own.md\"]\nupstream = [\"phoenix:liveview\"]\npaths = [\"lib/\\\"q\\\"/**\"]\n")
	p.write("rules/house/liveview.md", "\n# House\n\n")
	p.write("rules/house/tests.md", "# House tests")
	p.write("bench/a.exs", "")
	p.req.Lists = map[string][]string{":oban_workers": {"lib/shop/mail.ex"}}
	p.req.Edits = []rulerequest.Edit{
		{Source: "phoenix:liveview", Action: rulerequest.Drop, Match: "old advice\n"},
		{Source: "rules/liveview.md", Action: rulerequest.Drop, Match: "old line"},
	}
	p.written()
	head := func(sources ...string) string {
		return "<!-- GENERATED v1 by mix buenzli.rules_sync; do not edit. Edit the playbook or rules/house/. Sources, in order:\n  " +
			strings.Join(sources, "\n  ") + "\n-->\n\n"
	}
	const upstream = "<!-- kept -->\n# Upstream\n\nmore\n"
	for name, want := range map[string]string{
		"core-time.md": "---\npaths:\n  - \"lib/shop/**\"\n  - \"test/**\"\n---\n" + header(p.sha, "core/rules/core-time.md") + "\n\n# Time\n",
		"digest.md":    head("buenzli_elixir "+p.sha+" stacks/elixir/rules/digest.md") + "# Digest\n",
		"liveview.md": "---\npaths:\n  - \"lib/shop_web/**\"\n---\n" +
			head("phoenix 1.8.1 usage-rules/liveview.md", "buenzli_elixir "+p.sha+" stacks/elixir/rules/liveview.md", "house - rules/house/liveview.md") +
			upstream + "\n# LiveView\n\n# House\n",
		"testing.md": "---\npaths:\n  - \"test/**\"\n  - \"config/test.exs\"\n  - \"bench/**\"\n---\n" +
			head("buenzli_elixir "+p.sha+" stacks/elixir/rules/testing.md", "house - rules/house/tests.md") + "# Testing\n\n<!-- copied -->\n\n# House tests\n",
		"oban.md": "---\npaths:\n  - \"lib/**/workers/**\"\n  - \"lib/shop/mail.ex\"\n---\n" + head("buenzli_elixir "+p.sha+" stacks/elixir/modules/oban.md") + "# Oban\n",
		"own.md":  "---\npaths:\n  - \"lib/\\\"q\\\"/**\"\n---\n" + head("phoenix 1.8.1 usage-rules/liveview.md") + upstream,
	} {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(want, p.read(name)); diff != "" {
				t.Errorf("%s mismatch (-want +got):\n%s", name, diff)
			}
		})
	}
	want := map[string][]string{"core-time.md": {"lib/shop/**", "test/**"}, "liveview.md": {"lib/shop_web/**"}, "testing.md": {"test/**", "config/test.exs", "bench/**"},
		"oban.md": {"lib/**/workers/**", "lib/shop/mail.ex"}, "own.md": {"lib/\"q\"/**"}}
	if diff := cmp.Diff(want, p.table()); diff != "" {
		t.Errorf("table mismatch (-want +got):\n%s", diff)
	}
	if code, out, errs := p.run("--check"); code != 0 || out != "rules: generated files are up to date\n" {
		t.Errorf("check = %d %q %q", code, out, errs)
	}
}

// TestRequestOtpAppAndCoreOff: `otp_app` names the folder where it is not the app's name.
func TestRequestOtpAppAndCoreOff(t *testing.T) {
	p := newElixirProject(t, "otp_app = \"store\"\ncore = false\n")
	p.written()
	if diff := cmp.Diff(map[string][]string{"liveview.md": {"lib/store_web/**"}, "testing.md": {"test/**", "config/test.exs"}}, p.table()); diff != "" {
		t.Errorf("table mismatch (-want +got):\n%s", diff)
	}
}

// TestRequestHouseDir: the folder is named in its short form in the header.
func TestRequestHouseDir(t *testing.T) {
	p := newElixirProject(t, "[elixir]\nhouse_dir = \"./own//rules/\"\n")
	p.write("own/rules/testing.md", "# House\n")
	p.written()
	if got := p.read("testing.md"); !strings.Contains(got, "Edit the playbook or own/rules/. Sources") || !strings.Contains(got, "\n  house - own/rules/testing.md\n") {
		t.Errorf("testing.md = %q, want the folder as own/rules", got)
	}
}

// TestRequestSkip: `skip` wins over every other key, and nothing of the file is read.
func TestRequestSkip(t *testing.T) {
	p := newElixirProject(t, "[overrides.\"liveview.md\"]\nskip = true\nupstream = [\"none:x\"]\nhouse = \"none.md\"\nadd_paths = [\":oban_workers\"]\n")
	p.written()
	if _, err := os.Stat(filepath.Join(p.root, ".claude/rules/liveview.md")); err == nil {
		t.Error("the skipped file is written")
	}
}

// TestRequestUmbrella: the globs per app, for the core files too; what stays at the root; a file
// that no app has a place for is not written, because without globs it would load everywhere.
func TestRequestUmbrella(t *testing.T) {
	p := newElixirProject(t, "")
	p.req.App, p.req.Apps = "", []rulerequest.App{{Name: "shop", Path: "apps/shop"}, {Name: "shop_web", Path: "apps/shop_web"}}
	p.written()
	want := map[string][]string{
		"core-time.md": {"apps/shop/lib/shop/**", "apps/shop/test/**", "apps/shop_web/test/**"},
		"liveview.md":  {"apps/shop_web/lib/shop_web/**"},
		"testing.md":   {"apps/shop/test/**", "apps/shop_web/test/**", "config/test.exs"},
	}
	if diff := cmp.Diff(want, p.table()); diff != "" {
		t.Errorf("table mismatch (-want +got):\n%s", diff)
	}
	p.req.Apps = p.req.Apps[:1]
	if errs := p.written(); !strings.Contains(errs, "note: liveview.md is not written: no app of the umbrella has a folder it is for") ||
		!strings.Contains(errs, "deleted .claude/rules/liveview.md") {
		t.Errorf("stderr %q", errs)
	}
	p.config("[overrides.\"liveview.md\"]\nadd_paths = [\"apps/shop/lib/pages/**\"]\n")
	p.written()
	if diff := cmp.Diff([]string{"apps/shop/lib/pages/**"}, p.table()["liveview.md"]); diff != "" {
		t.Errorf("an own glob keeps the file (-want +got):\n%s", diff)
	}
	p.config("otp_app = \"shop\"\n")
	p.refuses("remove `otp_app` (`mix buenzli.rules_sync --convert` does it): in an umbrella Mix names the apps")
}

// TestRequestNewRuleFile: a file added to the playbook arrives without a change of the config.
func TestRequestNewRuleFile(t *testing.T) {
	p := newElixirProject(t, "")
	p.written()
	repo := p.req.Playbook.Path
	if err := os.WriteFile(filepath.Join(repo, "stacks/elixir/rules/fresh.md"), []byte("---\npaths:\n  - \"lib/my_app/**\"\n---\n# Fresh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p.refuses("the dependency checkout " + repo) // HEAD is the sha, but the file is not part of it
	mustGit(t, repo, "add", "-A")
	mustGit(t, repo, "commit", "-q", "-m", "fresh")
	p.req.Playbook.Version = mustGit(t, repo, "rev-parse", "HEAD")
	p.written()
	if diff := cmp.Diff([]string{"lib/shop/**"}, p.table()["fresh.md"]); diff != "" {
		t.Errorf("globs of the new file (-want +got):\n%s", diff)
	}
}

// TestRequestSecondStack: one plan holds the files of every listed stack.
func TestRequestSecondStack(t *testing.T) {
	p := newElixirProject(t, "")
	writeCfg(t, p.root, "stacks = [\"elixir\", \"go\"]\n[overrides.\"go-api.md\"]\nadd_paths = [\"cmd/**\"]\n")
	p.written()
	if diff := cmp.Diff([]string{"**/*.go", "cmd/**"}, p.table()["go-api.md"]); diff != "" {
		t.Errorf("globs of go-api.md (-want +got):\n%s", diff)
	}
	if got := p.read("go-api.md"); !strings.Contains(got, "GENERATED v1 by core/scripts/fetch-rules;") {
		t.Errorf("go-api.md = %q, want fetch-rules' own header", got)
	}
	if diff := cmp.Diff([]string{"lib/shop/**", "test/**", "**/internal/**"}, p.table()["core-time.md"]); diff != "" {
		t.Errorf("globs of core-time.md (-want +got):\n%s", diff)
	}
}

// TestRequestCodeGlobs: the [code] globs of a second stack reach a marked core file.
func TestRequestCodeGlobs(t *testing.T) {
	playbook := map[string]string{}
	for rel, text := range elixirPlaybook {
		playbook[rel] = text
	}
	playbook["core/rules/core-time.md"] = "---\ncode: true\n---\n# Time\n"
	p := newElixirProjectOf(t, playbook, "")
	writeCfg(t, p.root, "stacks = [\"elixir\", \"go\"]\n[code]\ngo = [\"auth/**/*.go\"]\n")
	p.written()
	if diff := cmp.Diff([]string{"lib/shop/**", "test/**", "**/internal/**", "auth/**/*.go"}, p.table()["core-time.md"]); diff != "" {
		t.Errorf("globs of core-time.md (-want +got):\n%s", diff)
	}
}

// TestRequestReadsOnlyTheCheckout: neither BUENZLI_CHECKOUT nor the cache plays a part, and a change
// in the checkout outside the folders of the config does not matter.
func TestRequestReadsOnlyTheCheckout(t *testing.T) {
	p := newElixirProject(t, "core = false\n")
	junk := filepath.Join(t.TempDir(), "junk")
	t.Setenv("BUENZLI_CHECKOUT", junk)
	t.Setenv("XDG_CACHE_HOME", junk)
	for _, rel := range []string{"stray.txt", "core/rules/core-stray.md"} {
		if err := os.WriteFile(filepath.Join(p.req.Playbook.Path, filepath.FromSlash(rel)), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p.written()
	if _, err := os.Stat(junk); err == nil {
		t.Error("the run made the cache folder")
	}
}

// TestRequestLists: a shorthand without a file is told beside globs and refused alone.
func TestRequestLists(t *testing.T) {
	p := newElixirProject(t, "[modules]\nelixir = [\"oban\"]\n[overrides.\"oban.md\"]\nadd_paths = [\":oban_workers\"]\n")
	if errs := p.written(); !strings.Contains(errs, "note: oban.md: \":oban_workers\" stands for no file of the project yet; only the globs apply") {
		t.Errorf("stderr %q", errs)
	}
	p.config("[modules]\nelixir = [\"oban\"]\n[overrides.\"oban.md\"]\npaths = [\":oban_workers\"]\n")
	p.refuses("[overrides.\"oban.md\"] paths: :oban_workers stands for no file of the project, so the rule file would have no globs")
	p.config("[overrides.\"testing.md\"]\npaths = []\n") // written by the user: loads everywhere
	p.written()
	if got := p.read("testing.md"); !strings.HasPrefix(got, "<!-- GENERATED") {
		t.Errorf("testing.md = %q, want no frontmatter", got)
	}
}

// TestRequestRefusals: each is found before the first write.
func TestRequestRefusals(t *testing.T) {
	const liveview = "[overrides.\"liveview.md\"]\n"
	for name, c := range map[string]struct {
		config string
		change func(p *elixirProject)
		want   string
	}{
		"unknown module":        {config: "[modules]\nelixir = [\"none\"]\n", want: "stacks/elixir/modules/none.md does not exist"},
		"unknown override":      {config: "[overrides.\"none.md\"]\nadd_paths = [\"x\"]\n", want: "[overrides] names no generated file: none.md\n"},
		"own file, no paths":    {config: "[overrides.\"own.md\"]\nupstream = [\"phoenix:liveview\"]\n", want: "own.md; a file of the project's own needs `upstream` and `paths`"},
		"unknown package":       {config: liveview + "upstream = [\"none:x\"]\n", want: "the project has no package none"},
		"missing upstream text": {config: liveview + "upstream = [\"phoenix:none\"]\n", want: "missing source"},
		"named overlay":         {config: liveview + "house = \"none.md\"\n", want: "cannot read the overlay rules/house/none.md"},
		"overlay is a folder": {change: func(p *elixirProject) { p.write("rules/house/liveview.md/x", "") },
			want: "cannot read the overlay rules/house/liveview.md"},
		"overlay not UTF-8":                    {change: func(p *elixirProject) { p.write("rules/house/liveview.md", "\xff") }, want: "cannot read the overlay rules/house/liveview.md"},
		"named house folder":                   {config: "[elixir]\nhouse_dir = \"none\"\n", want: "house_dir \"none\" is not a folder"},
		"house around the rules":               {config: "[elixir]\nhouse_dir = \"x/../.claude\"\n", want: "holds the generated files"},
		"house is the rules folder":            {config: "[elixir]\nhouse_dir = \".claude/rules/\"\n", want: "holds the generated files"},
		"house is the project":                 {config: "[elixir]\nhouse_dir = \".\"\n", want: "holds the generated files"},
		"edit of an unused source":             {change: editOf("phoenix:other", "x"), want: "the drop entry for phoenix:other no longer matches its upstream text (no rule file takes its source)"},
		"edit of the package's text":           {config: liveview + "upstream = [\"phoenix:liveview\"]\n", change: editOf("phoenix:liveview", "gone"), want: "the drop entry for phoenix:liveview no longer matches"},
		"edit of the playbook's text":          {change: editOf("stacks/elixir/rules/testing.md", "gone"), want: "the drop entry for stacks/elixir/rules/testing.md no longer matches"},
		"playbook at another commit":           {change: func(p *elixirProject) { p.req.Playbook.Version = strings.Repeat("a", 40) }, want: "does not match HEAD"},
		"no checkout":                          {change: func(p *elixirProject) { p.req.Playbook.Path += "-none" }, want: "is not a directory: run `mix deps.get`"},
		"hand-written file":                    {change: func(p *elixirProject) { p.write(".claude/rules/testing.md", "# mine\n") }, want: "has no GENERATED header (a hand-written file)"},
		"the way out of it":                    {change: func(p *elixirProject) { p.write(".claude/rules/testing.md", "# mine\n") }, want: "set `skip = true` in [overrides.\"testing.md\"]"},
		"file of an older generator":           {change: func(p *elixirProject) { p.write(".claude/rules/testing.md", "<!-- GENERATED by x -->\n") }, want: "carries the header of an older generator"},
		"file of another generator":            {change: func(p *elixirProject) { p.write(".claude/rules/testing.md", "<!-- GENERATED v1 by x; -->\n") }, want: "was generated by x"},
		"unknown header version":               {change: func(p *elixirProject) { p.write(".claude/rules/other.md", "<!-- GENERATED v2 by x; -->\n") }, want: "unknown generated-header version v2"},
		"the old list":                         {config: "[[elixir.files]]\nname = \"a.md\"\nsources = [\"x\"]\n", want: "run `mix buenzli.rules_sync --convert`"},
		"request of another version":           {change: func(p *elixirProject) { p.req.Version = 9 }, want: "of different releases"},
		"config without the stack":             {change: func(p *elixirProject) { writeCfg(p.t, p.root, "repo = \"x\"\nref = \"v1\"\nstacks = []\n") }, want: "need \"elixir\" in `stacks`"},
		"playbook without the stack":           {change: func(p *elixirProject) { writeCfg(p.t, p.root, "stacks = [\"elixir\", \"rust\"]\n") }, want: "stacks/rust/ not found in the dependency checkout"},
		"a rule file and a module of one name": {config: "[modules]\nelixir = [\"testing\"]\n", want: "two rule files would be written to testing.md: stacks/elixir/rules/testing.md and stacks/elixir/modules/testing.md"},
		"own file with a core name":            {config: "[overrides.\"core-own.md\"]\nupstream = [\"phoenix:liveview\"]\npaths = [\"x\"]\n", want: "[overrides.\"core-own.md\"] allows only `paths`"},
		"more globs for a file without":        {config: "[overrides.\"digest.md\"]\nadd_paths = [\"lib/**\"]\n", want: "[overrides.\"digest.md\"] add_paths: the file has no globs, it loads everywhere"},
		"edit through a short name":            {change: editOf("rules/testing.md", "gone"), want: "the drop entry for rules/testing.md no longer matches"},
		"edit of a left out rule file":         {config: "[overrides.\"testing.md\"]\nskip = true\n", change: editOf("stacks/elixir/rules/testing.md", "# Testing"), want: "no rule file takes its source"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newElixirProject(t, c.config)
			if c.change != nil {
				c.change(p)
			}
			p.refuses(c.want)
		})
	}
	t.Run("a link as the folder", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("links need a privilege on Windows")
		}
		p := newElixirProject(t, "")
		p.write("elsewhere/x", "")
		p.write(".claude/x", "")
		if err := os.Symlink("../elsewhere", filepath.Join(p.root, ".claude/rules")); err != nil {
			t.Fatal(err)
		}
		p.refuses(".claude/rules is a symlink")
	})
	t.Run("a link", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("links need a privilege on Windows")
		}
		p := newElixirProject(t, "")
		p.write(".claude/rules/x.md", "<!-- GENERATED v1 by mix buenzli.rules_sync; -->\n")
		if err := os.Symlink("x.md", filepath.Join(p.root, ".claude/rules/testing.md")); err != nil {
			t.Fatal(err)
		}
		p.refuses("testing.md is a symlink")
	})
}

func editOf(source, match string) func(*elixirProject) {
	return func(p *elixirProject) {
		p.req.Edits = []rulerequest.Edit{{Source: source, Action: rulerequest.Drop, Match: match, Reason: "r"}}
	}
}

// TestRequestStaleFiles: the files of this run under each name it had go, those of others stay with
// their row in the table.
func TestRequestStaleFiles(t *testing.T) {
	p := newElixirProject(t, "")
	p.written()
	p.write(".claude/rules/was-mine.md", "<!-- GENERATED v1 by mix former.sync; -->\n# x\n")
	p.write(".claude/rules/was-core.md", "<!-- GENERATED v1 by core/scripts/fetch-rules; -->\n# x\n")
	p.write(".claude/rules/other.md", "<!-- GENERATED v1 by another tool; -->\n# x\n")
	p.write(".claude/rules/mine.md", "# mine\n")
	p.write(".claude/rules/testing.md", "<!-- GENERATED v1 by mix former.sync; -->\n# x\n") // overwritten
	p.write(".claude/rules/glob-table.json", `{"other.md": ["a/**"], "was-mine.md": ["b/**"], "mine.md": ["c/**"]}`)
	code, out, _ := p.run("--check")
	for _, want := range []string{"rules: .claude/rules/was-mine.md is extra", "rules: .claude/rules/was-core.md is extra", "rules: .claude/rules/testing.md is changed", "Run `mix buenzli.rules_sync` to regenerate."} {
		if code != 1 || !strings.Contains(out, want) {
			t.Errorf("check = %d %q, want 1 and %q", code, out, want)
		}
	}
	p.written()
	for name, want := range map[string]bool{"was-mine.md": false, "was-core.md": false, "other.md": true, "mine.md": true} {
		if _, err := os.Stat(filepath.Join(p.root, ".claude/rules", name)); (err == nil) != want {
			t.Errorf("%s is there: %v, want %v", name, err == nil, want)
		}
	}
	table := p.table()
	if table["other.md"] == nil || table["mine.md"] != nil || table["was-mine.md"] != nil {
		t.Errorf("table %v, want the row of other.md only beside the own ones", table)
	}
}

// TestRequestCheckDrift: missing and changed files are drift; line ends of a Windows checkout are not.
func TestRequestCheckDrift(t *testing.T) {
	p := newElixirProject(t, "")
	p.written()
	p.write(".claude/rules/liveview.md", strings.ReplaceAll(p.read("liveview.md"), "\n", "\r\n"))
	if code, out, errs := p.run("--check"); code != 0 {
		t.Errorf("check with CRLF = %d %q %q, want 0", code, out, errs)
	}
	if err := os.Remove(filepath.Join(p.root, ".claude/rules/digest.md")); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := p.run("--check"); code != 1 || !strings.Contains(out, "rules: .claude/rules/digest.md is missing") {
		t.Errorf("check = %d %q, want 1 and the missing file", code, out)
	}
}

func TestNeeds(t *testing.T) {
	p := newElixirProject(t, "[elixir]\nedits_file = \"e.exs\"\n[overrides.\"liveview.md\"]\nupstream = [\"phoenix:liveview\", \"phoenix:html\"]\n"+
		"[overrides.\"testing.md\"]\nupstream = [\"none:x\"]\nskip = true\n[overrides.\"core-time.md\"]\nadd_paths = [\":oban_workers\"]\n")
	code, out, errs := runMainWith(t, Options{}, p.root, "--needs")
	if want := `{"version":1,"packages":["phoenix"],"edits_file":"e.exs","edits_file_set":true,"lists":[":oban_workers"]}` + "\n"; code != 0 || out != want || errs != "" {
		t.Errorf("--needs = %d %q %q, want %q", code, out, errs, want)
	}
	p.config("")
	if _, out, _ := runMainWith(t, Options{}, p.root, "--needs"); out != `{"version":1,"packages":[],"edits_file":"rules/upstream_edits.exs","edits_file_set":false,"lists":[]}`+"\n" {
		t.Errorf("--needs of an empty config = %q", out)
	}
	for _, args := range [][]string{{"--needs", "--check"}, {"--needs", "--request", "x"}, {"--request", "x", "--check", "--convert"}} {
		if code, _, errs := runMainWith(t, Options{}, p.root, args...); code != 2 || !strings.Contains(errs, "--needs or --request, each with --root") {
			t.Errorf("%v = %d %q, want 2", args, code, errs)
		}
	}
}

// TestRequestOverlayNobodyTakes: an overlay whose name is that of no Elixir file here is named, and a
// rule in it replaces none, since its text is loaded nowhere. A README.md is no overlay.
func TestRequestOverlayNobodyTakes(t *testing.T) {
	for _, name := range []string{"core-time.md", "live_view.md", "oban.md", "sub/liveview.md"} {
		t.Run(name, func(t *testing.T) {
			playbook := maps.Clone(elixirPlaybook)
			playbook["stacks/elixir/rules/testing.md"] += "\n- **TEST-01** one\n"
			p := newElixirProjectOf(t, playbook, "")
			p.write("rules/house/README.md", "# What this folder is\n")
			if errs := p.written(); errs != "" {
				t.Fatalf("stderr without an overlay = %q, want none", errs)
			}
			p.write("rules/house/"+name, "- **OWN-01** other *(replaces TEST-01)*\n")
			if errs := p.written(); strings.Count(errs, "\n") != 1 || !strings.Contains(errs, "warning: no generated file takes rules/house/"+name) {
				t.Errorf("stderr = %q, want one line that names the overlay", errs)
			}
			if got := p.read("testing.md"); strings.Contains(got, "OWN-01") {
				t.Errorf("testing.md = %q, want no note of a rule that is loaded nowhere", got)
			}
		})
	}
}

// TestRequestOverlayThatIsPointedTo: a file that an overlay in use names by its path is a text to look up,
// left out on purpose: no warning, and a rule in it still replaces none. A name alone is no path.
func TestRequestOverlayThatIsPointedTo(t *testing.T) {
	playbook := maps.Clone(elixirPlaybook)
	playbook["stacks/elixir/rules/testing.md"] += "\n- **TEST-01** one\n"
	p := newElixirProjectOf(t, playbook, "")
	p.write("rules/house/decisions.md", "- **OWN-01** other *(replaces TEST-01)*\n")
	p.write("rules/house/liveview.md", "Why we do it so: `rules/house/decisions.md`.\n")
	if errs := p.written(); errs != "" {
		t.Errorf("stderr = %q, want none for a file that an overlay points to", errs)
	}
	if got := p.read("testing.md"); strings.Contains(got, "OWN-01") {
		t.Errorf("testing.md = %q, want no note of a rule that is loaded nowhere", got)
	}
	p.write("rules/house/liveview.md", "Our decisions.md is long.\n")
	if errs := p.written(); !strings.Contains(errs, "warning: no generated file takes rules/house/decisions.md") {
		t.Errorf("stderr = %q, want the warning where only the name is in the text", errs)
	}
}

// TestRequestRuleInAReadme: no text of a README.md in the overlay folder is loaded, so an example line
// in it replaces no rule.
func TestRequestRuleInAReadme(t *testing.T) {
	playbook := maps.Clone(elixirPlaybook)
	playbook["stacks/elixir/rules/testing.md"] += "\n- **TEST-01** one\n"
	p := newElixirProjectOf(t, playbook, "")
	p.write("rules/house/README.md", "- **OWN-01** other *(replaces TEST-01)*\n")
	if errs := p.written(); errs != "" {
		t.Errorf("stderr = %q, want none", errs)
	}
	if got := p.read("testing.md"); strings.Contains(got, "OWN-01") {
		t.Errorf("testing.md = %q, want no note of a rule that is loaded nowhere", got)
	}
}

// TestRequestOverlayByItsPlace: one that `house` names is taken, and a folder below .claude/rules is
// loaded as it is.
func TestRequestOverlayByItsPlace(t *testing.T) {
	p := newElixirProject(t, "[overrides.\"liveview.md\"]\nhouse = \"views.md\"\n")
	p.write("rules/house/views.md", "# Views\n")
	if errs := p.written(); errs != "" {
		t.Errorf("stderr with a named overlay = %q, want none", errs)
	}
	p = newElixirProject(t, "[elixir]\nhouse_dir = \".claude/rules/house\"\n")
	p.write(".claude/rules/house/more.md", "# More\n")
	if errs := p.written(); errs != "" {
		t.Errorf("stderr with the folder below .claude/rules = %q, want none", errs)
	}
}
