package mixrefresh

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/refresh"
	"github.com/Che4ter/agent-buenzli/core/go/refreshplan"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/google/go-cmp/cmp"
)

const (
	oldTag = "v0.7.0"
	newTag = "v0.8.0"
)

// project writes files, by slash-separated path, and returns their folder.
func project(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// deps is a mix.exs with the text of its deps list.
func deps(list string) string {
	return "defmodule Demo.MixProject do\n  use Mix.Project\n\n  def project, do: [app: :demo]\n\n  defp deps do\n    [" + list + "]\n  end\nend\n"
}

const umbrella = "defmodule U.MixProject do\n  def project, do: [apps_path: \"apps\"]\nend\n"

// checkRefused fails unless err is a *refresh.Refused whose reason holds reason and whose first and
// last step name file.
func checkRefused(t *testing.T, call string, err error, reason, file string) {
	t.Helper()
	var r *refresh.Refused
	if !errors.As(err, &r) {
		t.Fatalf("%s: error %v, want a *refresh.Refused", call, err)
	}
	if !strings.Contains(r.Reason, reason) {
		t.Errorf("%s: reason %q, want it to hold %q", call, r.Reason, reason)
	}
	want := []string{
		`set tag: "v0.8.0" on the :buenzli_elixir dependency in ` + file + `, in place of any ref:, branch: or path:`,
		"run `mix deps.update buenzli_elixir` and `mix deps.get`",
		"run `mix buenzli.rules_sync --convert` (it brings a buenzli.toml written before 0.15 to the new form)",
		"run `mix buenzli.rules_sync`",
		"read the diff of mix.lock: only the entry buenzli_elixir should differ",
		"commit " + file + ", mix.lock, buenzli.toml and .claude/rules/",
	}
	if diff := cmp.Diff(want, r.Steps); diff != "" {
		t.Errorf("%s: steps (-want +got):\n%s", call, diff)
	}
}

func TestPinEdit(t *testing.T) {
	readme := "\n      {:buenzli_elixir,\n       git: \"https://example.com/p.git\", tag: \"{}\", depth: 1,\n       subdir: \"stacks/elixir/checks\", only: [:dev, :test], runtime: false},\n      {:credo, \"~> 1.7\", only: [:dev, :test], runtime: false}\n    "
	// {} is the value that changes; every other byte stays.
	for _, tc := range []struct{ name, text string }{
		{"the form of the README", deps(readme)},
		{"CRLF", strings.ReplaceAll(deps(readme), "\n", "\r\n")},
		{"CRLF on some lines", strings.Replace(deps(readme), "\n", "\r\n", 3)},
		{"a multi-byte character before it on its line", deps("{:ä, \"日本\"}, {:buenzli_elixir, git: \"é\", tag: \"{}\"}")},
		{"a byte order mark", "\uFEFF" + deps("{:buenzli_elixir, git: \"x\", tag: \"{}\"}")},
		{"no newline at the end", strings.TrimSuffix(deps("{:buenzli_elixir, git: \"x\", tag: \"{}\"}"), "\n")},
		{"on the first line", "[{:buenzli_elixir, tag: \"{}\"}]"},
		{"options in a list", deps("{ :buenzli_elixir , [git: \"x\", tag: \"{}\"] }")},
		{"a list over lines with a last comma", deps("{:buenzli_elixir,\n [\n  git: \"x\",\n  tag: \"{}\",\n ]\n}")},
		{"a version requirement", deps("{:buenzli_elixir, \">= 0.0.0\", git: \"x\", tag: \"{}\"}")},
		{"the value on the next line", deps("{:buenzli_elixir, tag:\n  \"{}\", git: \"x\"}")},
		{"a comment behind the value", deps("{:buenzli_elixir, git: \"x\", tag: \"{}\" # was tag: \"v0.6.0\"\n}")},
		{"a comment before the option", deps("{:buenzli_elixir, git: \"x\",\n # tag: \"v0.6.0\", ref: \"abc\"\n tag: \"{}\"}")},
		{"the tuple in a comment, a string and a heredoc too", "# {:buenzli_elixir, tag: \"v0.7.0\"}\n@a \"{:buenzli_elixir, tag: 1}\"\n@b \"\"\"\n{:buenzli_elixir, tag: \"v0.7.0\"}\n\"\"\"\n" + deps("{:buenzli_elixir, tag: \"{}\"}")},
		{"the old version elsewhere", deps("{:a, tag: \"v0.7.0\"}, {:buenzli_elixir, git: \"v0.7.0\", tag: \"{}\"}, {:b, tag: \"v0.7.0\"}")},
		{"options that only end or nest in the names", deps("{:buenzli_elixir, my_ref: 1, only: [tag: 1, ref: 2, path: 3], tag: \"{}\"}")},
		{"calls and tuples as values", deps("{:buenzli_elixir, git: url(\"a\", 1), system_env: [{\"A\", \"b\"}], tag: \"{}\"}")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := project(t, map[string]string{mixExs: strings.Replace(tc.text, "{}", oldTag, 1)})
			p, found, err := readPin(t.Context(), refreshplan.Dir(root), newTag)
			if err != nil || !found {
				t.Fatalf("readPin = found %v, error %v, want the pin", found, err)
			}
			if p.File != mixExs || p.Version != oldTag {
				t.Errorf("readPin = %q in %q, want %q in %q", p.Version, p.File, oldTag, mixExs)
			}
			if diff := cmp.Diff(strings.Replace(tc.text, "{}", newTag, 1), string(p.replace(newTag))); diff != "" {
				t.Errorf("replace (-want +got):\n%s", diff)
			}
		})
	}

	const form, noString = "form that is not read", "a tag: that is not a plain string"
	for _, tc := range []struct{ name, text, reason string }{
		{"no tag", deps("{:buenzli_elixir, git: \"x\"}"), "has 0 options tag:"},
		{"a version requirement alone", deps("{:buenzli_elixir, \"~> 0.7\"}"), "has 0 options tag:"},
		{"no options", deps("{:buenzli_elixir}"), "has 0 options tag:"},
		{"tag only inside another option", deps("{:buenzli_elixir, only: [tag: \"v0.7.0\"]}"), "has 0 options tag:"},
		{"two tags", deps("{:buenzli_elixir, tag: \"v0.7.0\", tag: \"v0.7.0\"}"), "has 2 options tag:"},
		{"ref", deps("{:buenzli_elixir, git: \"x\", ref: \"abc\"}"), "has the option ref:"},
		{"ref beside a tag", deps("{:buenzli_elixir, tag: \"v0.7.0\", ref: \"abc\"}"), "has the option ref:"},
		{"branch", deps("{:buenzli_elixir, git: \"x\", branch: \"main\"}"), "has the option branch:"},
		{"path in a list", deps("{:buenzli_elixir, [path: \"../p\"]}"), "has the option path:"},
		{"a module attribute", deps("{:buenzli_elixir, tag: @tag}"), noString},
		{"an interpolation", deps("{:buenzli_elixir, tag: \"v#{@v}\"}"), noString},
		{"an escape", deps("{:buenzli_elixir, tag: \"v0.7.\\x30\"}"), noString},
		{"a joined string", deps("{:buenzli_elixir, tag: \"v0.7.0\" <> @pre}"), noString},
		{"a sigil", deps("{:buenzli_elixir, tag: ~s(v0.7.0)}"), noString},
		{"a charlist", deps("{:buenzli_elixir, tag: 'v0.7.0'}"), noString},
		{"a heredoc", deps("{:buenzli_elixir, tag: \"\"\"\nv0.7.0\n\"\"\"}"), noString},
		{"an empty string", deps("{:buenzli_elixir, tag: \"\"}"), noString},
		{"a comment before the value", deps("{:buenzli_elixir, tag: # tag: \"v0.6.0\"\n \"v0.7.0\"}"), noString},
		{"a tag that is no release", deps("{:buenzli_elixir, tag: \"nightly\"}"), `pins the tag "nightly", not a release`},
		{"options in a variable", deps("{:buenzli_elixir, opts}"), form},
		{"a list with something added", deps("{:buenzli_elixir, [tag: \"v0.7.0\"] ++ opts}"), form},
		{"a list in the list", deps("{:buenzli_elixir, [[tag: \"v0.7.0\"]]}"), form},
		{"an option written as a tuple", deps("{:buenzli_elixir, [{:ref, \"abc\"}, tag: \"v0.7.0\"]}"), form},
		{"a quoted option name", deps("{:buenzli_elixir, \"ref\": \"abc\", tag: \"v0.7.0\"}"), form},
		{"an atom that goes on", deps("{:buenzli_elixir@x, tag: \"v0.7.0\"}"), form},
		{"a tuple that does not end", "[{:buenzli_elixir, tag: \"v0.7.0\"", form},
		{"a lone CR", deps("{:buenzli_elixir, tag: \"v0.7.0\"}") + "# a\rb\n", "carriage return"},
		{"invalid UTF-8", "# \xff\n" + deps("{:buenzli_elixir, tag: \"v0.7.0\"}"), "not valid UTF-8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, found, err := readPin(t.Context(), refreshplan.Dir(project(t, map[string]string{mixExs: tc.text})), newTag)
			if found {
				t.Errorf("readPin = %q, want none", p.Version)
			}
			checkRefused(t, "readPin", err, tc.reason, mixExs)
		})
	}
}

func TestNoDependencyIsNotFound(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"no mix.exs":                      {"README.md": "x\n"},
		"no mix.exs beside an app's":      {"apps/web/mix.exs": deps("{:buenzli_elixir, tag: \"v0.7.0\"}")},
		"no dependency":                   {mixExs: deps("{:credo, \"~> 1.7\"}")},
		"only a comment":                  {mixExs: deps("# {:buenzli_elixir, tag: \"v0.7.0\"}\n")},
		"an app of a project no umbrella": {mixExs: deps(""), "apps/web/mix.exs": deps("{:buenzli_elixir, tag: \"v0.7.0\"}")},
		"an umbrella without it":          {mixExs: umbrella, "apps/web/mix.exs": deps("")},
	} {
		t.Run(name, func(t *testing.T) {
			if p, found, err := readPin(t.Context(), refreshplan.Dir(project(t, files)), newTag); found || err != nil {
				t.Errorf("readPin = %q, found %v, error %v, want none", p.Version, found, err)
			}
		})
	}
}

func TestUmbrellaPinInAnApp(t *testing.T) {
	const app = "{:buenzli_elixir, git: \"é\", tag: \"v0.7.0\"}"
	root := project(t, map[string]string{
		mixExs:                      strings.Replace(umbrella, `"apps"`, `"./services/apps/"`, 1),
		"services/apps/README.md":   "a file beside the apps\n",
		"services/apps/a/mix.exs":   deps(""),
		"services/apps/doc/x.md":    "a folder that is no app\n",
		"services/apps/web/mix.exs": deps(app),
		"apps/old/mix.exs":          deps(app),
	})
	p, found, err := readPin(t.Context(), refreshplan.Dir(root), newTag)
	if err != nil || !found {
		t.Fatalf("readPin = found %v, error %v, want the pin", found, err)
	}
	if p.File != "services/apps/web/mix.exs" || p.Version != oldTag {
		t.Errorf("readPin = %q in %q, want %q in services/apps/web/mix.exs", p.Version, p.File, oldTag)
	}
	if want := strings.Replace(deps(app), oldTag, newTag, 1); string(p.replace(newTag)) != want {
		t.Errorf("replace = %q, want %q", p.replace(newTag), want)
	}
	// The steps of a refusal name the app's file.
	root = project(t, map[string]string{mixExs: umbrella, "apps/web/mix.exs": deps("{:buenzli_elixir, tag: @t}")})
	_, _, err = readPin(t.Context(), refreshplan.Dir(root), newTag)
	checkRefused(t, "readPin", err, "in apps/web/mix.exs", "apps/web/mix.exs")
	root = project(t, map[string]string{mixExs: umbrella, "apps/web/mix.exs": deps("{:buenzli_elixir, tag: \"x\"}")})
	_, _, err = readPin(t.Context(), refreshplan.Dir(root), newTag)
	checkRefused(t, "readPin", err, "apps/web/mix.exs pins", "apps/web/mix.exs")
	root = project(t, map[string]string{mixExs: umbrella, "apps/web/mix.exs": "# \xff\n" + deps(app)})
	_, _, err = readPin(t.Context(), refreshplan.Dir(root), newTag)
	checkRefused(t, "readPin", err, "apps/web/mix.exs is not valid UTF-8", "apps/web/mix.exs")
	root = project(t, map[string]string{mixExs: umbrella, "apps/web/mix.exs": "# a\rb\n" + deps(app)})
	_, _, err = readPin(t.Context(), refreshplan.Dir(root), newTag)
	checkRefused(t, "readPin", err, "apps/web/mix.exs holds a carriage return", "apps/web/mix.exs")
}

// Only an option of the project makes an umbrella or lists its apps.
func TestNamesNearTheUmbrellaOptions(t *testing.T) {
	for _, tc := range []struct{ name, root, want string }{
		{"a longer name, a comment and a string", "def project, do: [plt_add_apps: [:mix], y: [{:apps_path_old, 1}, {:apps_old, 1}], x: \"apps: [:b]\", # apps: [:b], apps_path: \"b\"\n apps_path: \"apps\"\t# the apps\n , version: \"1\"]\n", "apps/a/mix.exs"},
		{"quoted names that are no option names", "def project, do: [y: [\"apps\", \"apps_path\"], x: \"\\\"apps\\\": 1\", # \"apps\": [:b], {:\"apps_path\", 1}\n apps_path: \"apps\"]\n", "apps/a/mix.exs"},
		{"a quoted apps without an umbrella", "def project, do: [\"apps\": [:b]]\n" + deps("{:buenzli_elixir, tag: \"v0.7.0\"}"), mixExs},
		{"an option that only ends in apps_path", "def project, do: [my_apps_path: \"apps\"]\n" + deps("{:buenzli_elixir, tag: \"v0.7.0\"}"), mixExs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := project(t, map[string]string{mixExs: tc.root, "apps/a/mix.exs": deps("{:buenzli_elixir, tag: \"v0.7.0\"}")})
			p, found, err := readPin(t.Context(), refreshplan.Dir(root), newTag)
			if err != nil || !found || p.File != tc.want {
				t.Errorf("readPin = %q, found %v, error %v, want the pin in %q", p.File, found, err, tc.want)
			}
		})
	}
}

func TestTwoPinsAreRefused(t *testing.T) {
	const one = "{:buenzli_elixir, tag: \"v0.7.0\"}"
	for _, tc := range []struct {
		name  string
		files map[string]string
		where string
	}{
		{"in one file", map[string]string{mixExs: deps(one + ", " + one)}, mixExs},
		{"in two apps", map[string]string{mixExs: umbrella, "apps/a/mix.exs": deps(one), "apps/b/mix.exs": deps(one)}, "apps/a/mix.exs and apps/b/mix.exs"},
		{"in a hidden folder of the apps", map[string]string{mixExs: umbrella, "apps/.a/mix.exs": deps(one), "apps/b/mix.exs": deps(one)}, "apps/.a/mix.exs and apps/b/mix.exs"},
		{"in the root and an app", map[string]string{mixExs: umbrella + deps(one), "apps/b/mix.exs": deps(one)}, "mix.exs and apps/b/mix.exs"},
		{"the second in a form that is not read", map[string]string{mixExs: deps(one + ", {:buenzli_elixir, x}")}, mixExs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, found, err := readPin(t.Context(), refreshplan.Dir(project(t, tc.files)), newTag)
			if found {
				t.Error("readPin found a pin, want none")
			}
			checkRefused(t, "readPin", err, "2 :buenzli_elixir dependencies, not one, in "+tc.where, tc.where)
		})
	}
}

func TestAppsPathThatCannotBeReadIsRefused(t *testing.T) {
	const noFolder, noString, listed = "names no folder in HEAD", "an apps_path: that is not one plain string", "names its apps with apps:"
	for _, tc := range []struct{ name, options, reason string }{
		{"above the project", `apps_path: "../apps"`, noFolder},
		{"absolute", `apps_path: "/apps"`, noFolder},
		{"not in HEAD", `apps_path: "services"`, noFolder},
		{"a file", `apps_path: "file"`, noFolder},
		{"a variable", `apps_path: @apps`, noString},
		{"empty", `apps_path: ""`, noString},
		{"an interpolation", `apps_path: "#{x}apps"`, noString},
		{"an escape", `apps_path: "app\x73"`, noString},
		{"a joined string", `apps_path: "apps" <> "2"`, noString},
		{"a pipe on the next line", "apps_path: \"apps\"\n |> Kernel.<>(\"2\")", noString},
		{"a comment before the value", "apps_path: # \"apps\"\n \"apps2\"", noString},
		{"two apps_path:", `apps_path: "apps", apps_path: "apps2"`, noString},
		{"a second one as a tuple", `{:apps_path, "apps2"}, apps_path: "apps"`, noString},
		{"a tuple before a comment", "{:apps_path, \"apps2\"} # apps_path: \"apps\"\n", noString},
		{"no space before the value", `apps_path:"apps"`, noString},
		{"a string over two lines", "apps_path: \"ap\nps\"", noString},
		{"in a call", `x: f(apps_path: "apps")`, noString},
		{"in a map", `x: %{apps_path: "apps"}`, noString},
		{"only as a tuple", `{ :apps_path , "apps2"}`, noString},
		{"a list of apps without the one with the pin", `apps_path: "apps", apps: [:b]`, listed},
		{"a list of apps before it", `apps: [:b], apps_path: "apps"`, listed},
		{"a list of apps as a tuple", `{ :apps , [:b]}, apps_path: "apps"`, listed},
		{"a list of apps with a quoted name", `apps_path: "apps", "apps": [:b]`, listed},
		{"a list of apps with a name in single quotes", `apps_path: "apps", 'apps': [:b]`, listed},
		{"a list of apps as a tuple with a quoted name", `{ :"apps" , [:b]}, apps_path: "apps"`, listed},
		{"a second one with a quoted name", `"apps_path": "apps2", apps_path: "apps"`, noString},
		{"a second one as a tuple with a quoted name", `{:'apps_path', "apps2"}, apps_path: "apps"`, noString},
		{"only with a quoted name", `"apps_path": "apps2"`, noString},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pinned := deps("{:buenzli_elixir, tag: \"v0.7.0\"}")
			root := project(t, map[string]string{
				"p/mix.exs":         strings.Replace(umbrella, `apps_path: "apps"`, tc.options, 1),
				"p/file":            "x\n",
				"p/apps/a/mix.exs":  pinned,
				"p/apps/b/mix.exs":  deps(""),
				"p/apps2/a/mix.exs": pinned,
				"apps/a/mix.exs":    pinned,
			})
			p, found, err := readPin(t.Context(), refreshplan.Dir(filepath.Join(root, "p")), newTag)
			if found {
				t.Errorf("readPin = %q in %q, want none", p.Version, p.File)
			}
			checkRefused(t, "readPin", err, tc.reason, mixExs)
		})
	}
	// Without a bracket around it, where the value ends is not known.
	root := project(t, map[string]string{mixExs: "apps_path: \"apps\"", "apps/a/mix.exs": deps("")})
	_, _, err := readPin(t.Context(), refreshplan.Dir(root), newTag)
	checkRefused(t, "readPin", err, noString, mixExs)
}

// A link could lead out of the temporary worktree, into the user's files.
func TestLinksAreRefused(t *testing.T) {
	outside := project(t, map[string]string{
		mixExs: deps("{:buenzli_elixir, tag: \"v0.7.0\"}"), "apps/web/mix.exs": deps(""), mixLock: "%{\n}\n",
	})
	for _, tc := range []struct{ name, link, target, steps string }{
		{"mix.exs", mixExs, mixExs, mixExs},
		{"a mix.exs whose target is gone", mixExs, "gone", mixExs},
		{"the apps folder", "apps", "apps", mixExs},
		{"an app", "apps/web", "apps/web", "apps/web/mix.exs"},
		{"the mix.exs of an app", "apps/web/mix.exs", mixExs, "apps/web/mix.exs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{mixExs: umbrella}
			if tc.link == mixExs {
				files = nil
			}
			root := project(t, files)
			link(t, filepath.Join(outside, filepath.FromSlash(tc.target)), filepath.Join(root, filepath.FromSlash(tc.link)))
			_, _, err := readPin(t.Context(), refreshplan.Dir(root), newTag)
			checkRefused(t, "readPin", err, tc.link+" is a link in HEAD", tc.steps)
		})
	}
	t.Run(mixLock, func(t *testing.T) {
		root := t.TempDir()
		link(t, filepath.Join(outside, mixLock), filepath.Join(root, mixLock))
		_, err := readLock(t.Context(), refreshplan.Dir(root), newTag)
		checkRefused(t, "readLock", err, "mix.lock is a link in HEAD", mixExs)
	})
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("no links here: %v", err)
	}
}

// A file that cannot be read is an error, not a refusal.
func TestUnreadableFileIsAnError(t *testing.T) {
	big := strings.Repeat("#", setup.MaxFileBytes+1)
	for name, files := range map[string]map[string]string{
		"mix.exs over the cap":              {mixExs: big},
		"an app's mix.exs over the cap":     {mixExs: umbrella, "apps/a/mix.exs": big},
		"an apps folder no system can name": {mixExs: strings.Replace(umbrella, "apps\"", "a\x00\"", 1)},
		"mix.exs is a folder":               {"mix.exs/x": ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, found, err := readPin(t.Context(), refreshplan.Dir(project(t, files)), newTag)
			var r *refresh.Refused
			if found || err == nil || errors.As(err, &r) {
				t.Errorf("readPin = found %v, error %v, want a read error", found, err)
			}
		})
	}
}
