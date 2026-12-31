package fetchrules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/rulerequest"
)

// realElixirPlaybook is the core and Elixir rule files of this repository.
func realElixirPlaybook(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, dir := range []string{"core/rules", "stacks/elixir/rules", "stacks/elixir/modules"} {
		names, err := readDirNames(filepath.Join("..", "..", "..", filepath.FromSlash(dir)))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if !strings.HasSuffix(name, ".md") {
				continue
			}
			data, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(dir), name))
			if err != nil {
				t.Fatal(err)
			}
			files[dir+"/"+name] = string(data)
		}
	}
	return files
}

// listProject is an Elixir project whose whole buenzli.toml is config, inside Git with files.
func listProject(t *testing.T, playbook map[string]string, config string, files ...string) *elixirProject {
	t.Helper()
	p := newElixirProjectOf(t, playbook, "")
	writeCfg(t, p.root, config)
	for _, f := range files {
		p.write(f, "")
	}
	mustGit(t, p.root, "init", "-q")
	return p
}

// convert runs --convert, which has to work, and returns the new config and the report.
func (p *elixirProject) convert() (config, report string) {
	p.t.Helper()
	code, out, errs := p.run("--convert")
	if code != 0 {
		p.t.Fatalf("--convert = %d %q", code, errs)
	}
	data, err := os.ReadFile(filepath.Join(p.root, "buenzli.toml"))
	if err != nil {
		p.t.Fatal(err)
	}
	return string(data), out
}

// entryOf is one [[elixir.files]] table.
func entryOf(name, sources, paths string) string {
	return "[[elixir.files]]\nname = \"" + name + "\"\nsources = [" + sources + "]\npaths = [" + paths + "]\n"
}

const listHead = "stacks = [\"elixir\"]\notp_app = \"shop\"\n[elixir]\n"

// usualList is the list of a project that takes every rule file of elixirPlaybook as it is.
var usualList = entryOf("digest.md", `"stacks/elixir/rules/digest.md"`, "") +
	entryOf("liveview.md", `"stacks/elixir/rules/liveview.md"`, `"lib/shop_web/**"`) +
	entryOf("testing.md", `"stacks/elixir/rules/testing.md"`, `"test/**", "config/test.exs"`)

// TestConvertExample: the example config of 0.14.0, which was the whole list with the globs of that
// version, has nothing to say in the new form but its modules. It pins the fixed data.
func TestConvertExample(t *testing.T) {
	example, err := os.ReadFile("testdata/list-0.14.0.toml")
	if err != nil {
		t.Fatal(err)
	}
	p := listProject(t, realElixirPlaybook(t), string(example))
	p.req.App = "demo_app"
	got, report := p.convert()
	var lines []string
	for line := range strings.Lines(got) {
		if !strings.HasPrefix(line, "#") && strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	const modules = "\"accessibility\", \"gen-auth-exceptions\", \"i18n\", \"oban\", \"pubsub-payload\", \"pubsub-ping-reread\""
	flat := strings.NewReplacer("\n", "", "  ", "", ",]", "]", "\",\"", "\", \"").Replace(strings.Join(lines, ""))
	if strings.Contains(got, "demo_app") || strings.Contains(got, "sources") || !strings.Contains(got, "# [spec]") {
		t.Errorf("converted example\n%s\nwant the comments about the list gone and the others kept", got)
	}
	if want := `stacks= ["elixir"][modules]elixir = [` + modules + "]"; flat != want {
		t.Errorf("converted example\n%s\nwant\n%s", flat, want)
	}
	if strings.Contains(report, "[overrides") || strings.Contains(report, "add_paths") || strings.Contains(report, "paths`") {
		t.Errorf("report %q tells of a choice", report)
	}
	p.written()
}

// TestConvertKeepsChoices: each kind of entry, its new form and its line in the report.
func TestConvertKeepsChoices(t *testing.T) {
	const upstream = `"phoenix:liveview", `
	for name, c := range map[string]struct {
		list, want string // below the first line of the config
		files      []string
		change     func(p *elixirProject)
		report     []string
	}{
		"nothing own": {list: usualList, want: ""},
		"globs of an earlier version": {
			list: usualList + entryOf("assets-js.md", `"rules/assets-js.md"`, `"assets/js/**"`), want: "",
			report: []string{`assets-js.md: takes the playbook's globs of this version: new "assets/css/**"`},
		},
		"other globs, the same files": {
			list:   strings.Replace(usualList, `"test/**", "config/test.exs"`, `"test/a/**", "config/test.exs"`, 1),
			files:  []string{"test/a/b.exs"},
			want:   "",
			report: []string{`testing.md: its globs "test/a/**", "config/test.exs" reach the same files (1) as the playbook's, which it takes now`},
		},
		"other globs, no file at all": {
			list: strings.Replace(usualList, `"test/**", "config/test.exs"`, `"spec/**"`, 1),
			want: "\n[overrides.\"testing.md\"]\npaths = [\"spec/**\"]\n", report: []string{"testing.md: keeps its own globs in `paths`\n"},
		},
		"fewer globs": {
			list:   strings.Replace(usualList, `"test/**", "config/test.exs"`, `"test/a/**", "x/**"`, 1),
			files:  []string{"test/a/b.exs", "test/c.exs", "x/y"},
			want:   "\n[overrides.\"testing.md\"]\npaths = [\"test/a/**\", \"x/**\"]\n",
			report: []string{"testing.md: keeps its own globs in `paths`; files only the playbook's reach: 1, such as test/c.exs; files only its own reach: 1, such as x/y"},
		},
		"more globs": {
			list: strings.Replace(usualList, `"lib/shop_web/**"`, `"dev/**", "lib/shop_web/**"`, 1), files: []string{"dev/x.ex"},
			want: "\n[overrides.\"liveview.md\"]\nadd_paths = [\"dev/**\"]\n", report: []string{"liveview.md: \"dev/**\" beside the playbook's globs, now in `add_paths`"},
		},
		"everywhere": {
			list: strings.Replace(usualList, `"lib/shop_web/**"`, "", 1),
			want: "\n[overrides.\"liveview.md\"]\npaths = []\n", report: []string{"liveview.md: keeps its own globs in `paths`"},
		},
		"globs where the playbook has none": {
			list: strings.Replace(usualList, "paths = []", `paths = ["lib/**"]`, 1),
			want: "\n[overrides.\"digest.md\"]\npaths = [\"lib/**\"]\n", report: []string{"digest.md: keeps its own globs"},
		},
		"the shorthand": {
			list:   usualList + entryOf("oban.md", `"stacks/elixir/modules/oban.md"`, `"lib/**/workers/**", "config/config.exs", "test/**/workers/**", "config/test.exs", ":oban_workers"`),
			change: func(p *elixirProject) { p.req.Lists = map[string][]string{":oban_workers": {"lib/shop/mail.ex"}} },
			want:   "\n[modules]\nelixir = [\"oban\"]\n\n[overrides.\"oban.md\"]\nadd_paths = [\":oban_workers\"]\n",
		},
		"upstream text and overlay": {
			list: strings.Replace(usualList, `"stacks/elixir/rules/liveview.md"]`, upstream+`"stacks/elixir/rules/liveview.md"]`+"\nhouse = \"web.md\"", 1), files: []string{"rules/house/web.md", "rules/house/testing.md"},
			want: "\n[overrides.\"liveview.md\"]\nupstream = [\"phoenix:liveview\"]\nhouse = \"web.md\"\n",
		},
		"upstream text last": {
			list:   strings.Replace(usualList, `"stacks/elixir/rules/liveview.md"`, `"stacks/elixir/rules/liveview.md", "phoenix:liveview"`, 1),
			want:   "\n[overrides.\"liveview.md\"]\nupstream = [\"phoenix:liveview\"]\n",
			report: []string{"liveview.md: phoenix:liveview now comes before the playbook's text"},
		},
		"upstream text alone": {
			list: usualList + entryOf("phoenix.md", `"phoenix:liveview"`, `"lib/shop_web/**"`),
			want: "\n[overrides.\"phoenix.md\"]\nupstream = [\"phoenix:liveview\"]\npaths = [\"lib/shop_web/**\"]\n",
		},
		"an own name with its overlay": {
			list: strings.Replace(usualList, `name = "liveview.md"`, `name = "web.md"`, 1), files: []string{"rules/house/web.md"},
			want: "\n[overrides.\"liveview.md\"]\nhouse = \"web.md\"\n", report: []string{"web.md: written as liveview.md, the playbook's name"},
		},
		"two playbook files in one": {
			list:   strings.Replace(usualList, `"stacks/elixir/rules/liveview.md"`, `"stacks/elixir/modules/oban.md", "stacks/elixir/rules/liveview.md"`, 1),
			files:  []string{"rules/house/liveview.md", "lib/shop_web/a.ex", "lib/shop/workers/b.ex"},
			want:   "\n[modules]\nelixir = [\"oban\"]\n\n[overrides.\"oban.md\"]\npaths = [\"lib/shop_web/**\"]\n",
			report: []string{"liveview.md: written as oban.md and liveview.md, one file per source"},
		},
		"a file of the project's own where one arrives": {
			list:   strings.Replace(usualList, entryOf("testing.md", `"stacks/elixir/rules/testing.md"`, `"test/**", "config/test.exs"`), "", 1),
			change: func(p *elixirProject) { p.write(".claude/rules/testing.md", "# Our own\n") },
			want:   "\n[overrides.\"testing.md\"]\nskip = true\n",
			report: []string{"testing.md: the project has a file of its own with this name"},
		},
		"left out, from an unknown version": {
			list:   strings.Replace(usualList, entryOf("testing.md", `"stacks/elixir/rules/testing.md"`, `"test/**", "config/test.exs"`), "", 1),
			want:   "",
			report: []string{"testing.md: not in the list, is written from now on; `skip = true` in [overrides.\"testing.md\"] leaves it out"},
		},
		"left out, from a version that had it": {
			list:   strings.Replace(usualList, entryOf("testing.md", `"stacks/elixir/rules/testing.md"`, `"test/**", "config/test.exs"`), "", 1),
			change: generatedBy("7e7d8b02b61cb6cba1744d5c241bef58675ee98c"), // 0.6.0, before review.md
			want:   "\n[overrides.\"assets-js.md\"]\nskip = true\n\n[overrides.\"testing.md\"]\nskip = true\n",
			report: []string{"testing.md: was left out of the list, stays out with `skip = true`", "review.md: not in the list, is written from now on"},
		},
		"left out, from the version that brought it": {
			list: usualList, change: generatedBy("947d293df9a81189146899ffb4b72b7177ea9902"), // 0.7.0
			want: "\n[overrides.\"assets-js.md\"]\nskip = true\n\n[overrides.\"review.md\"]\nskip = true\n",
		},
		"without core rules and app name": {
			list: usualList, change: func(p *elixirProject) {
				writeCfg(p.t, p.root, "stacks = [\"elixir\"]\ncore = false\n[elixir]\n"+usualList)
			}, want: "core = false\n",
		},
		"another folder name": {
			list: usualList, change: func(p *elixirProject) { p.req.App = "store" }, want: "otp_app = \"shop\"\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			playbook := map[string]string{"stacks/elixir/rules/assets-js.md": "---\npaths:\n  - \"assets/js/**\"\n  - \"assets/css/**\"\n---\n# JS\n",
				"stacks/elixir/rules/review.md": "---\npaths:\n  - \"docs/**/specs/*.md\"\n  - \"docs/**/plans/*.md\"\n---\n# Review\n"}
			for rel, text := range elixirPlaybook {
				playbook[rel] = text
			}
			playbook["stacks/elixir/modules/oban.md"] = "---\npaths:\n  - \"lib/**/workers/**\"\n  - \"config/config.exs\"\n  - \"test/**/workers/**\"\n  - \"config/test.exs\"\n---\n# Oban\n"
			p := listProject(t, playbook, listHead+c.list, c.files...)
			if c.change != nil {
				c.change(p)
			}
			got, report := p.convert()
			if want := "stacks = [\"elixir\"]\n" + c.want; got != want {
				t.Errorf("converted config\n%s\nwant\n%s\nreport %s", got, want, report)
			}
			for _, line := range c.report {
				if !strings.Contains(report, line) {
					t.Errorf("report\n%s\nwant the line %q", report, line)
				}
			}
			p.written() // the new form is one the generator takes
			if _, again := p.convert(); again != "buenzli.toml: does not list the rule files, nothing to convert\n" {
				t.Errorf("a second --convert says %q", again)
			}
		})
	}
}

// generatedBy puts a rule file in place that the package at commit has written.
func generatedBy(commit string) func(*elixirProject) {
	return func(p *elixirProject) {
		p.write(".claude/rules/liveview.md", "---\npaths:\n  - \"lib/shop_web/**\"\n---\n<!-- GENERATED v1 by mix buenzli.rules_sync; do not edit. Edit the playbook or rules/house/. Sources, in order:\n  buenzli_elixir "+
			commit+" stacks/elixir/rules/liveview.md\n-->\n\n# x\n")
	}
}

// TestConvertUmbrella: globs written per app by hand are the playbook's now, those of the core files
// too; `otp_app` goes.
func TestConvertUmbrella(t *testing.T) {
	config := "stacks = [\"elixir\"]\notp_app = \"shop\" # the core app\n\n[overrides.\"core-time.md\"]\npaths = [\"apps/*/lib/**\", \"apps/*/test/**\"]\n\n[elixir]\n" +
		entryOf("digest.md", `"rules/digest.md"`, "") +
		entryOf("liveview.md", `"rules/liveview.md"`, `"apps/shop_web/lib/shop_web/**"`) +
		entryOf("testing.md", `"rules/testing.md"`, `"apps/*/test/**", "config/test.exs"`)
	p := listProject(t, elixirPlaybook, config, "apps/shop/lib/shop/a.ex", "apps/shop_web/test/b.exs", "apps/shop_web/lib/shop_web/c.ex", "config/test.exs")
	p.req.App, p.req.Apps = "", []rulerequest.App{{Name: "shop", Path: "apps/shop"}, {Name: "shop_web", Path: "apps/shop_web"}}
	got, report := p.convert()
	const kept = "stacks = [\"elixir\"]\n\n[overrides.\"core-time.md\"]\npaths = [\"apps/*/lib/**\", \"apps/*/test/**\"]\n"
	if got != kept { // it reaches shop_web's own code, which the core table does not name
		t.Errorf("converted config\n%s\nwant\n%s", got, kept)
	}
	for _, line := range []string{"testing.md: its globs \"apps/*/test/**\", \"config/test.exs\" reach the same files (2) as the playbook's", "core-time.md: keeps its `paths`; files only its own reach: 1, such as apps/shop_web/lib/shop_web/c.ex", "otp_app: # the core app"} {
		if !strings.Contains(report, line) {
			t.Errorf("report\n%s\nwant the line %q", report, line)
		}
	}
	p.written()

	writeCfg(t, p.root, strings.Replace(config, `"apps/*/lib/**"`, `"apps/shop/lib/**"`, 1))
	if got, report := p.convert(); got != "stacks = [\"elixir\"]\n" || !strings.Contains(report, "what an umbrella gets by itself now, the override is gone") {
		t.Errorf("converted config %q, report %q; want no override", got, report)
	}
}

// TestConvertWithoutList: a config without the list keeps all but what this version refuses, and the
// files that are new for the project are told.
func TestConvertWithoutList(t *testing.T) {
	umbrella := func(p *elixirProject) {
		p.req.App, p.req.Apps = "", []rulerequest.App{{Name: "shop", Path: "apps/shop"}, {Name: "shop_web", Path: "apps/shop_web"}}
	}
	const arriving = "\n  new, and loaded from now on: digest.md, liveview.md, testing.md; `skip = true` in [overrides.\"<file>\"] leaves one out\n"
	for name, c := range map[string]struct {
		config, want string
		change       func(*elixirProject)
		report       []string
	}{
		"nothing to change": {config: "# ours\nstacks = [\"elixir\"]\n\n\n", want: "# ours\nstacks = [\"elixir\"]\n\n\n",
			report: []string{"buenzli.toml: does not list the rule files, nothing to convert" + arriving}},
		"the app's name": {config: "stacks = [\"elixir\"]\notp_app = \"shop\"\n", want: "stacks = [\"elixir\"]\n",
			report: []string{"adapted to this version" + arriving, "`otp_app` is gone, Mix names the app"}},
		"another folder name": {config: "stacks = [\"elixir\"]\notp_app = \"store\"\n", want: "stacks = [\"elixir\"]\notp_app = \"store\"\n"},
		"an umbrella": {config: "stacks = [\"elixir\"]\notp_app = \"shop\"\n\n[overrides.\"core-time.md\"]\npaths = [\"apps/shop/lib/**\", \"apps/*/test/**\"]\n",
			change: umbrella, want: "stacks = [\"elixir\"]\n", report: []string{"what an umbrella gets by itself now", "`otp_app` is gone"}},
		"files of the project's own": {config: "stacks = [\"elixir\"]\n", want: "stacks = [\"elixir\"]\n\n[overrides.\"testing.md\"]\nskip = true\n",
			change: func(p *elixirProject) { p.write(".claude/rules/testing.md", "# Our own\n") }, report: []string{"testing.md: the project has a file of its own"}},
		"the form of today": {config: "stacks = [\"elixir\"]\n\n[modules]\nelixir = [\"oban\"]\n\n[overrides.\"liveview.md\"]\nadd_paths = [\"dev/**\"]\n",
			want: "stacks = [\"elixir\"]\n\n[modules]\nelixir = [\"oban\"]\n\n[overrides.\"liveview.md\"]\nadd_paths = [\"dev/**\"]\n"},
	} {
		t.Run(name, func(t *testing.T) {
			p := listProject(t, elixirPlaybook, c.config, "apps/shop/lib/shop/a.ex", "apps/shop_web/test/b.exs", "lib/store/a.ex")
			if c.change != nil {
				c.change(p)
			}
			got, report := p.convert()
			if got != c.want {
				t.Errorf("converted config\n%s\nwant\n%s", got, c.want)
			}
			for _, line := range c.report {
				if !strings.Contains(report, line) {
					t.Errorf("report\n%s\nwant the line %q", report, line)
				}
			}
			p.written()
			if again, report := p.convert(); again != got || report != "buenzli.toml: does not list the rule files, nothing to convert\n" {
				t.Errorf("a second --convert gives\n%s\nand says %q", again, report)
			}
		})
	}
}

// TestConvertDropsOldAdvice: the text of the former --init tells how to write a list, so it goes; a
// line of the project's own stays.
func TestConvertDropsOldAdvice(t *testing.T) {
	p := listProject(t, elixirPlaybook, "# In the `paths` globs we replace nothing\nstacks = [\"elixir\"]\notp_app = \"shop\"\n\n[elixir]\n\n"+
		"# Modules are opt-in and none is listed here: accessibility.md, gen-auth-exceptions.md, i18n.md,\n"+
		"# oban.md, pubsub-payload.md, pubsub-ping-reread.md (exactly one of the two pubsub modules). Copy\n"+
		"# their entries from deps/buenzli_elixir/stacks/elixir/checks/buenzli.toml.example.\n\n"+usualList)
	if got, _ := p.convert(); got != "# In the `paths` globs we replace nothing\nstacks = [\"elixir\"]\n" {
		t.Errorf("converted config\n%s\nwant only the own comment and the stacks", got)
	}
}

// TestMissingFolder: an app whose code is in a folder with another name is told, with the way out.
func TestMissingFolder(t *testing.T) {
	apps := []rulerequest.App{{Name: "shop", Path: "apps/shop"}, {Name: "shop_web", Path: "apps/shop_web"}}
	for name, c := range map[string]struct {
		config, file, want string
		apps               []rulerequest.App
	}{
		"its own folder":  {file: "lib/shop/a.ex"},
		"no folder":       {file: "lib/shop.ex"},
		"only the web's":  {file: "lib/shop_web/a.ex"},
		"another folder":  {file: "lib/store/a.ex", want: "warning: lib has no folder shop but store, so the rules for the app's own code load for no file: set `otp_app = \"store\"`"},
		"named in config": {file: "lib/store/a.ex", config: "otp_app = \"store\"\n"},
		"an umbrella":     {file: "apps/shop/lib/store/a.ex", apps: apps, want: "warning: apps/shop/lib has no folder shop but store, so the rules for the app's own code load for no file: give the rules for it `paths`"},
		"an umbrella with paths": {file: "apps/shop/lib/store/a.ex", apps: apps,
			config: "[overrides.\"testing.md\"]\npaths = [\"apps/shop/lib/store/**\"]\n"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newElixirProject(t, c.config)
			if c.apps != nil {
				p.req.App, p.req.Apps = "", c.apps
			}
			p.write(c.file, "")
			if errs := p.written(); !strings.Contains(errs, c.want) || c.want == "" && strings.Contains(errs, "has no folder") {
				t.Errorf("stderr %q, want %q", errs, c.want)
			}
		})
	}
}

// TestConvertText: what is not the list stays as it is written, and the comments that go are told.
func TestConvertText(t *testing.T) {
	const before = "# top\nstacks = [\"elixir\", \"go\"] # two\notp_app = \"shop\"\n\n[modules] # chosen\nelixir = []\ngo = []\n\n[spec]\nui = false # no screens\n\n[elixir]\n# where\nhouse_dir = \"rules/house\"\n\n" +
		"# why\n[[elixir.files]]\nname = \"digest.md\" # a # b\nsources = [\"rules/digest.md\"]\n\n[[elixir.files]]\nname = \"oban.md\"\nsources = [\n  \"modules/oban.md\", # jobs\n]\npaths = [\"x#y/**\"]\n\n# go on\n[overrides.\"go-api.md\"]\nadd_paths = [\"cmd/**\"]\n"
	const after = "# top\nstacks = [\"elixir\", \"go\"] # two\n\n[modules] # chosen\nelixir = [\"oban\"]\ngo = []\n\n[spec]\nui = false # no screens\n\n[elixir]\n# where\nhouse_dir = \"rules/house\"\n\n" +
		"# go on\n[overrides.\"go-api.md\"]\nadd_paths = [\"cmd/**\"]\n\n[overrides.\"oban.md\"]\npaths = [\"x#y/**\"]\n"
	for name, end := range map[string]string{"LF": "\n", "CRLF": "\r\n"} {
		t.Run(name, func(t *testing.T) {
			p := listProject(t, elixirPlaybook, strings.ReplaceAll(strings.Replace(before, "add_paths", "paths", 1), "\n", end), "rules/house/x.md")
			got, report := p.convert()
			if diff := cmp.Diff(strings.ReplaceAll(strings.Replace(after, "add_paths", "paths", 1), "\n", end), got); diff != "" {
				t.Errorf("converted config (-want +got):\n%s", diff)
			}
			if want := "Comments that stood in what is gone:\n  digest.md: # why\n  digest.md: # a # b\n  oban.md: # jobs\n"; !strings.HasSuffix(report, want) {
				t.Errorf("report %q, want the end %q", report, want)
			}
		})
	}
}

// TestConvertRefusals: what has no new form, and what the conversion cannot name; nothing is written.
func TestConvertRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		config string
		files  []string
		want   string
	}{
		"a source of no Elixir file": {config: listHead + entryOf("a.md", `"docs/a.md"`, `"x"`), want: "the source \"docs/a.md\" is no rule file or module"},
		"the same file twice":        {config: listHead + usualList + entryOf("b.md", `"rules/testing.md"`, `"x"`), want: "would both become testing.md"},
		"a playbook name for another text": {config: listHead + entryOf("liveview.md", `"phoenix:liveview"`, `"x"`),
			want: "has the name of a playbook file. Give the entry a name of its own"},
		"an overlay that was not used": {config: listHead + strings.Replace(usualList, `name = "liveview.md"`, `name = "web.md"`, 1), files: []string{"rules/house/liveview.md"},
			want: "liveview.md would take the overlay rules/house/liveview.md from now on, which no rule file used so far. Rename or delete that overlay"},
		"a module that is gone": {config: listHead + usualList + entryOf("x.md", `"modules/x.md"`, `"x"`), want: "stacks/elixir/modules/x.md does not exist"},
		"written in another way": {config: "stacks = [\"elixir\"]\notp_app = \"shop\"\n[elixir]\nfiles = [{name = \"digest.md\", sources = [\"rules/digest.md\"]}]\n",
			want: "the conversion would leave the list in the file"},
		"modules written in another way": {config: "stacks = [\"elixir\", \"go\"]\notp_app = \"shop\"\nmodules = { go = [] }\n[elixir]\n" + entryOf("oban.md", `"modules/oban.md"`, `"x"`),
			want: "Move the list by hand to this form:\n\n[modules]\nelixir = [\"oban\"]"},
		"a list that is not valid": {config: listHead + entryOf("core-x.md", `"rules/digest.md"`, ""), want: "collides with the core-*.md files"},
	} {
		t.Run(name, func(t *testing.T) {
			p := listProject(t, elixirPlaybook, c.config, c.files...)
			before := snapshot(t, p.root)
			if code, out, errs := p.run("--convert"); code != 2 || !strings.Contains(errs, c.want) {
				t.Errorf("--convert = %d %q %q, want 2 and %q", code, out, errs, c.want)
			}
			if diff := cmp.Diff(before, snapshot(t, p.root)); diff != "" {
				t.Errorf("a refused conversion changed files (-before +after):\n%s", diff)
			}
		})
	}
}

// TestNeedsOfList: --needs --convert reads the list, without --convert it is refused.
func TestNeedsOfList(t *testing.T) {
	p := listProject(t, elixirPlaybook, listHead+entryOf("a.md", `"phoenix:liveview", "rules/liveview.md"`, `":oban_workers"`))
	code, out, errs := runMainWith(t, Options{}, p.root, "--needs", "--convert")
	var got needs
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil {
		t.Fatalf("--needs --convert = %d %q %q", code, out, errs)
	}
	want := needs{Version: 1, Packages: []string{"phoenix"}, EditsFile: "rules/upstream_edits.exs", Lists: []string{":oban_workers"}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("--needs --convert mismatch (-want +got):\n%s", diff)
	}
	if code, _, errs := runMainWith(t, Options{}, p.root, "--needs"); code != 2 || !strings.Contains(errs, "run `mix buenzli.rules_sync --convert`") {
		t.Errorf("--needs = %d %q, want 2 and the way over", code, errs)
	}
}
