package setupcheck

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/ruleids"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

const (
	plain = "defmodule MyApp.MixProject do\nend\n"
	dep   = "defmodule MyApp.MixProject do\n  defp deps, do: [{:buenzli_elixir, git: \"x\"}]\nend\n"
)

// elixirDir is stacks/elixir of this checkout.
func elixirDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "..")
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// home makes a temp HOME (resolved) with a project folder p and a clean setup-check environment.
func home(t *testing.T) (string, string) {
	t.Helper()
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", h)
	t.Setenv("BUENZLI_SETUP_CHECK", "")
	p := filepath.Join(h, "p")
	if err := os.Mkdir(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return h, p
}

// playbookNames are the rule and module file names of stacks/elixir, README.md left out.
func playbookNames(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, folder := range []string{"rules", "modules"} {
		entries, err := os.ReadDir(filepath.Join(elixirDir(t), folder))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".md") && e.Name() != "README.md" {
				out[e.Name()] = filepath.Join(elixirDir(t), folder, e.Name())
			}
		}
	}
	return out
}

// Every real playbook file, copied unchanged, counts as a hand copy exactly when the core.hand_copy
// selection (setup.HandCopies) takes it.
func TestEveryPlaybookFileCountsAsHandCopy(t *testing.T) {
	for name, src := range playbookNames(t) {
		t.Run(name, func(t *testing.T) {
			_, p := home(t)
			write(t, filepath.Join(p, "mix.exs"), plain)
			data, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(p, ".claude", "rules", name), string(data))
			// the core.hand_copy selection: a file with a registered rule line (the digest has none)
			want := slices.ContainsFunc(ruleids.Parse(string(data)), func(l ruleids.Line) bool { return ruleids.Registered(l.Prefix) })
			if got := handCopy(context.Background(), setup.Probe{}, p); got != want {
				t.Fatalf("%s: hand copy %v, want %v", name, got, want)
			}
		})
	}
}

func TestGeneratedHeaderPattern(t *testing.T) {
	if !generatedAnyRe.MatchString("<!-- GENERATED v12 by mix") || generatedAnyRe.MatchString(" <!-- GENERATED v1 by") || generatedAnyRe.MatchString("<!-- GENERATED vx by ") {
		t.Error("generatedAnyRe")
	}
}

// probeAt is a probe for a session started in dir without Git.
func probeAt(dir string, options map[string]any) setup.Probe {
	return setup.Probe{Harness: "claude", Start: dir, Options: model.NewOptions(options)}
}

func detect(t *testing.T, d setup.Detector, p setup.Probe) setup.Result {
	t.Helper()
	res, err := d(context.Background(), p)
	if err != nil {
		t.Fatalf("detector failed: %v", err)
	}
	return res
}

func TestPackageDetector(t *testing.T) {
	_, p := home(t)
	if res := detect(t, detectPackage, probeAt(p, nil)); res.Missing || res.Root != "" {
		t.Fatalf("no mix.exs: nothing to say, got %+v", res)
	}
	write(t, filepath.Join(p, "mix.exs"), plain)
	res := detect(t, detectPackage, probeAt(p, nil))
	if !res.Missing || res.Root != p {
		t.Fatalf("plain project: got %+v, want missing at %s", res, p)
	}
	write(t, filepath.Join(p, "mix.exs"), dep)
	if detect(t, detectPackage, probeAt(p, nil)).Missing {
		t.Fatal("dependency listed: not missing")
	}
	write(t, filepath.Join(p, "mix.exs"), "# {:buenzli_elixir, git: \"x\"}\n"+plain)
	if !detect(t, detectPackage, probeAt(p, nil)).Missing {
		t.Fatal("a commented-out dependency does not count")
	}
}

func TestPackageDetectorUmbrellaAppAndBelow(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), "defmodule U do\n  def project, do: [apps_path: \"apps\"]\nend\n")
	write(t, filepath.Join(p, "apps", "web", "mix.exs"), dep)
	// session in the app: the root is the umbrella, the app's dependency counts
	res := detect(t, detectPackage, probeAt(filepath.Join(p, "apps", "web"), nil))
	if res.Missing {
		t.Fatalf("an app lists the dependency: %+v", res)
	}
}

func TestPackageDetectorReportsMixRoot(t *testing.T) {
	_, p := home(t)
	app := filepath.Join(p, "backend")
	write(t, filepath.Join(app, "mix.exs"), plain)
	pr := setup.Probe{Harness: "claude", Start: filepath.Join(app, "lib"), Top: p}
	if err := os.MkdirAll(pr.Start, 0o755); err != nil {
		t.Fatal(err)
	}
	res := detect(t, detectPackage, pr)
	if !res.Missing || res.Root != app {
		t.Fatalf("got %+v, want missing at the Mix root %s", res, app)
	}
}

func TestConfigDetector(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), dep)
	res := detect(t, detectConfig, probeAt(p, nil))
	if !res.Missing || res.Root != p {
		t.Fatalf("no buenzli.toml: got %+v, want missing", res)
	}
	write(t, filepath.Join(p, "buenzli.toml"), "ref = \"v0.5.0\"\n")
	if detect(t, detectConfig, probeAt(p, nil)).Missing {
		t.Fatal("buenzli.toml exists")
	}
}

func TestRulesDetector(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), dep)
	if !detect(t, detectRules, probeAt(p, nil)).Missing {
		t.Fatal("no generated rules: missing")
	}
	rules := filepath.Join(p, ".claude", "rules")
	write(t, filepath.Join(rules, "digest.md"), "<!-- GENERATED v1 by mix buenzli.rules_sync; fixture\n-->\n1. x (SEC-01)\n")
	if !detect(t, detectRules, probeAt(p, nil)).Missing {
		t.Fatal("generated rules without glob-table.json: missing")
	}
	write(t, filepath.Join(rules, "glob-table.json"), "{}\n")
	if detect(t, detectRules, probeAt(p, nil)).Missing {
		t.Fatal("rules and table present: not missing")
	}
	// a header of another generator does not count as the Elixir generation
	write(t, filepath.Join(rules, "digest.md"), "<!-- GENERATED v1 by core/scripts/fetch-rules; fixture\n-->\n")
	if !detect(t, detectRules, probeAt(p, nil)).Missing {
		t.Fatal("a core-only generation is not the Elixir generation")
	}
}

func TestDetectReviewFile(t *testing.T) {
	entry := func(name string) string {
		return "[[elixir.files]]\nname = \"" + name + "\"\nsources = [\"stacks/elixir/rules/" + name + "\"]\n\n"
	}
	old := ptr("stacks = [\"elixir\"]\n\n[elixir]\n\n" + entry("digest.md") + entry("liveview.md"))
	tests := []struct {
		name     string
		config   *string
		lock     string // mix.lock text; "" writes none
		want     bool
		handCopy bool
	}{
		{name: "no config", config: nil, lock: lockWithTag("v0.11.0"), want: false},
		{name: "0.6 entries without review.md", config: old, lock: lockWithTag("v0.11.0"), want: true},
		{name: "0.6 entries, pin 0.12.0", config: old, lock: lockWithTag("v0.12.0"), want: true},
		{name: "0.6 entries, pin 0.11.0-rc.1", config: old, lock: lockWithTag("v0.11.0-rc.1"), want: true},
		{name: "0.6 entries, pin 0.6.1", config: old, lock: lockWithTag("v0.6.1"), want: false},
		{name: "0.6 entries, pin not a version", config: old, lock: lockWithTag("nightly"), want: false},
		{name: "0.6 entries, no pin readable", config: old, lock: "", want: false},
		{name: "with review.md", config: ptr("stacks = [\"elixir\"]\n\n[elixir]\n\n" + entry("digest.md") + entry("review.md")), lock: lockWithTag("v0.11.0"), want: false},
		{name: "no entries", config: ptr("stacks = [\"elixir\"]\n"), lock: lockWithTag("v0.11.0"), want: false},
		{name: "hand copy", config: ptr("[[elixir.files]]\nname = \"digest.md\"\n"), lock: lockWithTag("v0.11.0"), want: false, handCopy: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, p := home(t)
			write(t, filepath.Join(p, "mix.exs"), dep)
			if tt.config != nil {
				write(t, filepath.Join(p, "buenzli.toml"), *tt.config)
			}
			if tt.lock != "" {
				write(t, filepath.Join(p, "mix.lock"), tt.lock)
			}
			if tt.handCopy {
				write(t, filepath.Join(p, ".claude", "rules", "playbook", "security.md"), "- **SEC-01** Web code.\n")
			}
			if got := detect(t, detectReviewFile, probeAt(p, nil)).Missing; got != tt.want {
				t.Errorf("detectReviewFile = missing %v, want %v", got, tt.want)
			}
		})
	}
}

func ptr(s string) *string { return &s }

// A sha pin reads the checkout's @version, as elixir.version does.
func TestReviewFileShaPinFromCheckout(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), dep)
	write(t, filepath.Join(p, "buenzli.toml"), "[[elixir.files]]\nname = \"digest.md\"\nsources = [\"stacks/elixir/rules/digest.md\"]\n")
	write(t, filepath.Join(p, "mix.lock"), "%{\n  \"buenzli_elixir\": {:git, \"https://example.invalid/x.git\", \"0123456789abcdef0123456789abcdef01234567\", [depth: 1]},\n}\n")
	checkout := filepath.Join(p, "deps", "buenzli_elixir", "stacks", "elixir", "checks", "mix.exs")
	for _, c := range []struct {
		version string
		want    bool
	}{{"0.6.1", false}, {"0.11.0", true}} {
		write(t, checkout, "defmodule B.MixProject do\n  @version \""+c.version+"\"\nend\n")
		if got := detect(t, detectReviewFile, probeAt(p, nil)).Missing; got != c.want {
			t.Errorf("checkout %s: missing %v, want %v", c.version, got, c.want)
		}
	}
}

// An unreadable pin (a lock over the cap) is an error: the hook logs it and skips the item.
func TestReviewFileLockOverCapIsAnError(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), dep)
	write(t, filepath.Join(p, "buenzli.toml"), "[[elixir.files]]\nname = \"digest.md\"\nsources = [\"stacks/elixir/rules/digest.md\"]\n")
	write(t, filepath.Join(p, "mix.lock"), strings.Repeat("x", 1<<20+1))
	if _, err := detectReviewFile(t.Context(), probeAt(p, nil)); err == nil {
		t.Error("a lock over the cap: want an error")
	}
}

func TestReviewFileBadConfigIsAnError(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), dep)
	write(t, filepath.Join(p, "buenzli.toml"), "[[elixir.files\n")
	if _, err := detectReviewFile(t.Context(), probeAt(p, nil)); err == nil {
		t.Error("detectReviewFile on invalid TOML: want an error")
	}
}

// A hand-copied project silences every Elixir item (core items are not its business).
func TestHandCopySilencesAll(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), plain)
	write(t, filepath.Join(p, ".claude", "rules", "playbook", "security.md"), "- **SEC-01** Web code.\n")
	for name, d := range map[string]setup.Detector{"package": detectPackage, "config": detectConfig, "rules": detectRules, "review_file": detectReviewFile, "version": detectVersion} {
		t.Run(name, func(t *testing.T) {
			if detect(t, d, probeAt(p, versionOptions())).Missing {
				t.Errorf("%s: a hand-copy project is silent", name)
			}
		})
	}
	// generated Elixir files take the hand-copy exception away
	write(t, filepath.Join(p, ".claude", "rules", "elixir.md"), "<!-- GENERATED v1 by mix buenzli.rules_sync; fixture\n-->\n")
	if !detect(t, detectPackage, probeAt(p, nil)).Missing {
		t.Error("generated files present: the package item applies again")
	}
}

// Own rule files that only cite playbook ids (a digest in the project's own words, prose with
// "(SEC-01)") are no hand copy: the core offer cannot take them, so the Elixir items speak.
func TestOwnRulesCitingIdsAreNotAHandCopy(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), plain)
	write(t, filepath.Join(p, ".claude", "rules", "digest.md"), "1. Web code. (SEC-01)\n")
	write(t, filepath.Join(p, ".claude", "rules", "liveview.md"), "- Forms keep their id (LV-44).\n")
	if handCopy(context.Background(), setup.Probe{}, p) {
		t.Fatal("own rules citing ids are not a hand copy")
	}
	if !detect(t, detectPackage, probeAt(p, nil)).Missing {
		t.Error("the package item applies")
	}
}

// A project whose rule files an older, unversioned generator wrote (its own Mix task) is no
// hand-copy project: the files hold generated text, so the Elixir items speak.
func TestOlderGeneratorOutputIsNotAHandCopy(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), plain)
	write(t, filepath.Join(p, ".claude", "rules", "ecto.md"), "---\npaths:\n  - \"lib/**\"\n---\n<!-- GENERATED by `mix demo.rules`; fixture\n-->\n- **ECTO-01** x\n")
	if handCopy(context.Background(), setup.Probe{}, p) {
		t.Fatal("an older generator's output is not a hand copy")
	}
	if !detect(t, detectPackage, probeAt(p, nil)).Missing {
		t.Error("the package item applies")
	}
}

// A rule file HandCopies could not read (an own file over the read cap, an unreadable subfolder)
// is no hand copy: the core item skips it, so it must not silence the Elixir items either.
func TestUnreadableRuleFilesAreNotAHandCopy(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), plain)
	write(t, filepath.Join(p, ".claude", "rules", "notes.md"), strings.Repeat("own notes\n", setup.MaxFileBytes/10+10))
	// chmod 0 makes a folder unreadable only off Windows (there it sets the read-only flag of files)
	if runtime.GOOS != "windows" {
		locked := filepath.Join(p, ".claude", "rules", "private")
		write(t, filepath.Join(locked, "x.md"), "- **SEC-01** Web code.\n")
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	}
	if handCopy(context.Background(), setup.Probe{}, p) {
		t.Fatal("an unreadable or oversized own file is not a hand copy")
	}
	if !detect(t, detectPackage, probeAt(p, nil)).Missing {
		t.Error("the package item applies")
	}
}

func versionOptions() map[string]any {
	return map[string]any{
		"update_claude": "Update the plugin (claude).",
		"update_codex":  "Update the plugin (codex).",
	}
}

func lockWithTag(tag string) string {
	return "%{\n  \"buenzli_elixir\": {:git, \"https://example.invalid/x.git\", \"0123456789abcdef0123456789abcdef01234567\", [tag: \"" + tag + "\", depth: 1]},\n  \"other\": {:hex, :other, \"1.0.0\", \"aa\", [:mix], [], \"hexpm\", \"bb\"},\n}\n"
}

func TestVersionFromLockTag(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), dep)
	cases := []struct {
		tag     string
		missing bool
		contain string
	}{
		{"v0.3.1", true, "buenzli_elixir is pinned to v0.3.1; this plugin supports 0.12 to 0.13"},
		{"v0.11.0", true, "buenzli_elixir is pinned to v0.11.0; this plugin supports 0.12 to 0.13"},
		{"v0.12.0", false, ""},
		{"v0.13.0-rc.2", false, ""},
		{"v0.14.0", true, "newer than this plugin supports"},
		{"nightly", false, ""},
	}
	for _, c := range cases {
		t.Run(c.tag, func(t *testing.T) {
			write(t, filepath.Join(p, "mix.lock"), lockWithTag(c.tag))
			res := detect(t, detectVersion, probeAt(p, versionOptions()))
			if res.Missing != c.missing || res.Root != p && c.missing {
				t.Fatalf("%s: got %+v", c.tag, res)
			}
			if c.contain != "" && !strings.Contains(res.Vars["problem"], c.contain) {
				t.Errorf("%s: problem %q lacks %q", c.tag, res.Vars["problem"], c.contain)
			}
		})
	}
	write(t, filepath.Join(p, "mix.lock"), lockWithTag("v0.3.1"))
	older := detect(t, detectVersion, probeAt(p, versionOptions()))
	if !strings.Contains(older.Vars["fix"], "adopt skill, step 1") || !strings.Contains(older.Vars["fix"], "mix deps.get") || !strings.Contains(older.Vars["fix"], "mix buenzli.rules_sync") {
		t.Errorf("older fix: %q", older.Vars["fix"])
	}
	write(t, filepath.Join(p, "mix.lock"), lockWithTag("v0.14.0"))
	if got := detect(t, detectVersion, probeAt(p, versionOptions())).Vars["fix"]; got != "Update the plugin (claude)." {
		t.Errorf("newer fix: %q", got)
	}
	if _, err := detectVersion(context.Background(), probeAt(p, nil)); err == nil {
		t.Error("newer without update_claude option must fail (cannot tell the update command)")
	}
}

func TestVersionShaPinFromCheckout(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), dep)
	// how 0.4 consumers pin: a sha in the lock, no tag
	write(t, filepath.Join(p, "mix.lock"), "%{\n  \"buenzli_elixir\": {:git, \"https://example.invalid/x.git\", \"0123456789abcdef0123456789abcdef01234567\", [depth: 1]},\n}\n")
	checkout := filepath.Join(p, "deps", "buenzli_elixir", "stacks", "elixir", "checks", "mix.exs")
	write(t, checkout, "defmodule B.MixProject do\n  @version \"0.3.2\"\nend\n")
	res := detect(t, detectVersion, probeAt(p, versionOptions()))
	if !res.Missing || res.Root != p || !strings.Contains(res.Vars["problem"], "0.3.2") {
		t.Fatalf("sha pin with checkout 0.3.2: got %+v, want older", res)
	}
	write(t, checkout, "defmodule B.MixProject do\n  @version \"0.12.1\"\nend\n")
	if detect(t, detectVersion, probeAt(p, versionOptions())).Missing {
		t.Fatal("0.12.1 is in range")
	}
	// MIX_DEPS_PATH moves the deps folder
	moved := filepath.Join(p, "elsewhere")
	write(t, filepath.Join(moved, "buenzli_elixir", "stacks", "elixir", "checks", "mix.exs"), "@version \"0.2.0\"\n")
	t.Setenv("MIX_DEPS_PATH", moved)
	if !detect(t, detectVersion, probeAt(p, versionOptions())).Missing {
		t.Fatal("MIX_DEPS_PATH is honoured")
	}
}

func TestVersionNothingReadableSilent(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), dep)
	if res := detect(t, detectVersion, probeAt(p, versionOptions())); res.Missing {
		t.Fatalf("no lock, no checkout: silent, got %+v", res)
	}
	write(t, filepath.Join(p, "mix.lock"), "%{}\n")
	if detect(t, detectVersion, probeAt(p, versionOptions())).Missing {
		t.Fatal("no buenzli_elixir entry: silent")
	}
	write(t, filepath.Join(p, "mix.lock"), lockWithTag("v0.3.1")[:20])
	if detect(t, detectVersion, probeAt(p, versionOptions())).Missing {
		t.Fatal("a cut lock line: silent")
	}
	write(t, filepath.Join(p, "deps", "buenzli_elixir", "stacks", "elixir", "checks", "mix.exs"), "no version here\n")
	if detect(t, detectVersion, probeAt(p, versionOptions())).Missing {
		t.Fatal("a checkout without @version: silent")
	}
}

func TestVersionLockOverCapSkipped(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), dep)
	write(t, filepath.Join(p, "mix.lock"), strings.Repeat("x", 1<<20+1))
	if _, err := detectVersion(context.Background(), probeAt(p, versionOptions())); err == nil {
		t.Fatal("a file over the cap is an error (the hook logs and skips the item)")
	}
}

func TestCIDetectorSilentInHandCopyProject(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), plain)
	write(t, filepath.Join(p, ".github", "workflows", "ci.yml"), "run: mix test\n")
	opts := map[string]any{"pattern": "buenzli.rules_sync --check", "extra_files": []any{"mix.exs"}, "stack": "elixir"}
	pr := probeAt(p, opts)
	pr.StackRoots = map[string]string{"elixir": p}
	if !detect(t, detectCI, pr).Missing {
		t.Fatal("a workflow without the step: missing")
	}
	write(t, filepath.Join(p, ".claude", "rules", "security.md"), "- **SEC-01** Web code.\n")
	if detect(t, detectCI, pr).Missing {
		t.Fatal("hand-copy project: silent")
	}
}

// The dependency counts only as code (one mix.exs reader, mixscan): a tuple in a heredoc, a string,
// a sigil or a comment is no dependency; strings next to the code tuple do not hide it.
func TestDependencyOnlyAsCode(t *testing.T) {
	_, p := home(t)
	for text, want := range map[string]bool{
		"defmodule M do\n  @moduledoc \"\"\"\n  {:buenzli_elixir, git: \"x\"}\n  \"\"\"\nend\n": false,
		"defmodule M do\n  @x \"{:buenzli_elixir\"\nend\n":                                      false,
		"defmodule M do\n  @x ~s({:buenzli_elixir, 1})\nend\n":                                  false,
		"defmodule M do\n  defp deps, do: [] # {:buenzli_elixir, 1}\nend\n":                     false,
		"defmodule M do\n  defp deps, do: [{:buenzli_elixir, git: \"x\"}]\nend\n":               true,
		"defmodule M do\n  defp deps, do: [{:other, \"# x\"}, {:buenzli_elixir, 1}]\nend\n":     true,
	} {
		t.Run(fmt.Sprintf("%q", text), func(t *testing.T) {
			write(t, filepath.Join(p, "mix.exs"), text)
			if got := hasDependency(context.Background(), p); got != want {
				t.Errorf("%q: hasDependency = %v, want %v", text, got, want)
			}
		})
	}
}

// TestRuleHeaderReadsFrontMatterAsMdscan: the Elixir items read a rule file's front matter through
// core/go/mdscan, as core.rule_header does (M7: a closing "--- " with a trailing blank, or a CRLF
// file, made the file header-less here only); an opener without a closer still has no header.
func TestRuleHeaderReadsFrontMatterAsMdscan(t *testing.T) {
	cases := map[string]string{
		"---\nname: x\n--- \n" + generatedHeader + " x -->\n":        generatedHeader,
		"---\r\nname: x\r\n---\r\n" + generatedHeader + " x -->\r\n": generatedHeader,
		"--- \nname: x\n---\n" + generatedHeader + " x -->\n":        generatedHeader,
		"---\nname: x\n" + generatedHeader + " x -->\n":              "",
		"----\nname: x\n----\n" + generatedHeader + " x -->\n":       "",
	}
	for text, want := range cases {
		t.Run(fmt.Sprintf("%q", text), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "r.md")
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			got := ruleHeader(context.Background(), path)
			if (want == "" && got != "") || (want != "" && !strings.HasPrefix(got, want)) {
				t.Errorf("%q: header %q, want prefix %q", text, got, want)
			}
		})
	}
}

// An app of the apps folder lists the dependency; a dot folder there is no app.
func TestDependencyInTheAppsFolder(t *testing.T) {
	for _, tc := range []struct {
		app     string
		missing bool
	}{{"web", false}, {".cache", true}} {
		t.Run(tc.app, func(t *testing.T) {
			_, p := home(t)
			write(t, filepath.Join(p, "mix.exs"), "defmodule U.MixProject do\n  def project, do: [apps_path: \"apps\"]\nend\n")
			write(t, filepath.Join(p, "apps", tc.app, "mix.exs"), dep)
			if got := detect(t, detectPackage, probeAt(p, nil)).Missing; got != tc.missing {
				t.Errorf("detectPackage(dependency in apps/%s) missing = %v, want %v", tc.app, got, tc.missing)
			}
		})
	}
}

func TestReviewFileDeepConfigIsAnError(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), dep)
	write(t, filepath.Join(p, "buenzli.toml"), strings.Repeat("a.", 32)+"a = 1\n")
	const want = "read buenzli.toml: line 1: keys nested deeper than 32 levels; shorten the dotted key"
	if _, err := detectReviewFile(t.Context(), probeAt(p, nil)); err == nil || err.Error() != want || errkind.Of(err) != errkind.Refused {
		t.Errorf("detectReviewFile(a key of 33 parts) = %v, want %s", err, want)
	}
}

func TestReadPin(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	lock := func(opts string) string {
		return "%{\n  \"buenzli_elixir\": {:git, \"https://example.invalid/x.git\", \"" + sha + "\", [" + opts + "depth: 1]},\n}\n"
	}
	const checkout = "defmodule Buenzli.MixProject do\n  @version \"0.11.1\"\nend\n"
	tests := []struct {
		name, lock, checkout string
		want                 pinned
	}{
		{"a tag", lock("tag: \"v0.11.0\", "), checkout, pinned{Version: "v0.11.0", FromTag: true}},
		{"a sha with a checkout", lock(""), checkout, pinned{Version: "0.11.1"}},
		{"a branch with a checkout", lock("branch: \"main\", "), checkout, pinned{Version: "0.11.1"}},
		{"neither", lock(""), "", pinned{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MIX_DEPS_PATH", "")
			root := t.TempDir()
			write(t, filepath.Join(root, "mix.lock"), tt.lock)
			if tt.checkout != "" {
				write(t, filepath.Join(root, "deps", checkoutRel), tt.checkout)
			}
			got, err := readPin(root)
			if err != nil || got != tt.want {
				t.Errorf("readPin = %+v, %v, want %+v", got, err, tt.want)
			}
		})
	}
}
