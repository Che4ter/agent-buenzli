package setup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
	"github.com/Che4ter/agent-buenzli/core/go/refreshplan"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/docs"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func probe(root string, opts map[string]any) Probe {
	return Probe{Harness: "claude", Start: root, Top: root, Options: model.NewOptions(opts)}
}

func run(t *testing.T, d Detector, p Probe) Result {
	t.Helper()
	res, err := d(context.Background(), p)
	if err != nil {
		t.Fatalf("detector failed: %v", err)
	}
	return res
}

func jsonString(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }

func TestSuperpowersUnknownStateSilent(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	p := probe(t.TempDir(), nil)
	p.PluginRoot = t.TempDir()
	if run(t, detectSuperpowers, p).Missing {
		t.Fatal("no entry for the running plugin: state is not this session's, must be silent")
	}
}

func TestSuperpowersMissing(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	root := t.TempDir()
	state := `{"version":2,"plugins":{"agent-buenzli@m":[{"scope":"user","installPath":` + jsonString(root) + `}]}}`
	put(t, filepath.Join(cfg, "plugins", "installed_plugins.json"), state)
	p := probe(t.TempDir(), nil)
	p.PluginRoot = root
	if !run(t, detectSuperpowers, p).Missing {
		t.Fatal("known state without superpowers must be missing")
	}
	state = `{"version":2,"plugins":{"agent-buenzli@m":[{"scope":"user","installPath":` + jsonString(root) + `}],"superpowers@claude-plugins-official":[{"scope":"user","installPath":"/x"}]}}`
	put(t, filepath.Join(cfg, "plugins", "installed_plugins.json"), state)
	if run(t, detectSuperpowers, p).Missing {
		t.Fatal("superpowers installed")
	}
}

func TestRtkOnPath(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	if !run(t, detectRtk, Probe{}).Missing {
		t.Fatal("no rtk on PATH must be missing")
	}
	name := "rtk"
	if runtime.GOOS == "windows" {
		name = "rtk.exe"
	}
	put(t, filepath.Join(bin, name), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
		t.Fatal(err)
	}
	if run(t, detectRtk, Probe{}).Missing {
		t.Fatal("rtk on PATH")
	}
}

const enabled = `{"other":1,"enabledPlugins":{"agent-buenzli@agent-buenzli":true},"extraKnownMarketplaces":{"agent-buenzli":{}}}`

func TestTeamSettings(t *testing.T) {
	root := t.TempDir()
	p := probe(root, nil)
	if run(t, detectTeamSettings, p).Missing {
		t.Fatal("no stack and no buenzli.toml: not a plugin project")
	}
	put(t, filepath.Join(root, configName), "stacks = []\n")
	if !run(t, detectTeamSettings, p).Missing {
		t.Fatal("buenzli.toml present, no settings.json: missing")
	}
	put(t, filepath.Join(root, ".claude", "settings.json"), enabled)
	if run(t, detectTeamSettings, p).Missing {
		t.Fatal("enabled")
	}
	put(t, filepath.Join(root, ".claude", "settings.json"), `{"enabledPlugins":{"agent-buenzli@agent-buenzli":false}}`)
	if !run(t, detectTeamSettings, p).Missing {
		t.Fatal("false is not enabled")
	}
	p.Top = ""
	if run(t, detectTeamSettings, p).Missing {
		t.Fatal("no Git root: silent")
	}
}

func TestTeamSettingsByConfigFile(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), "stacks = [\"go\"]\n")
	if !run(t, detectTeamSettings, probe(root, nil)).Missing {
		t.Fatal("buenzli.toml without settings.json: missing")
	}
}

func TestTeamSettingsUnreadableJSONSkipped(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, ".claude", "settings.json"), `{"enabledPlugins": `)
	put(t, filepath.Join(root, configName), "stacks = []\n")
	p := probe(root, nil)
	if _, err := detectTeamSettings(context.Background(), p); err == nil {
		t.Fatal("unreadable JSON must fail open as an error, not as missing")
	}
}

func TestRuleHeaderV2Missing(t *testing.T) {
	root := t.TempDir()
	rules := filepath.Join(root, ".claude", "rules")
	put(t, filepath.Join(rules, "a.md"), "<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n")
	put(t, filepath.Join(rules, "own.md"), "# mine\n")
	if run(t, detectRuleHeader, probe(root, nil)).Missing {
		t.Fatal("v1 is read")
	}
	put(t, filepath.Join(rules, "b.md"), "---\npaths:\n  - \"x\"\n---\n<!-- GENERATED v2 by mix buenzli.rules_sync; x\n-->\n")
	if !run(t, detectRuleHeader, probe(root, nil)).Missing {
		t.Fatal("v2 after frontmatter is unknown: missing")
	}
}

func TestRuleHeaderInTextIsNotAHeader(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, ".claude", "rules", "a.md"), "text\n<!-- GENERATED v9 by x\n")
	if run(t, detectRuleHeader, probe(root, nil)).Missing {
		t.Fatal("a comment after text is not a header")
	}
}

func TestRulesRef(t *testing.T) {
	cases := []struct {
		ref     string
		missing bool
		problem string
	}{
		{"v0.3.1", true, "pins v0.3.1; this plugin supports 0.16 to 0.17"},
		{"v0.17.0-rc.2", false, ""},
		{"v0.16.0", false, ""},
		{"v0.15.0", true, "pins v0.15.0; this plugin supports 0.16 to 0.17"},
		{"v0.18.0", true, "newer than this plugin supports"},
		{"0123456789abcdef0123456789abcdef01234567", false, ""},
		{"main", false, ""},
	}
	for _, c := range cases {
		t.Run(c.ref, func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, "buenzli.toml"), "ref = \""+c.ref+"\"\nstacks = [\"go\"]\n")
			res := run(t, detectRulesRef, probe(root, map[string]any{"update_claude": "UPDATE CLAUDE"}))
			if res.Missing != c.missing || (c.missing && !strings.Contains(res.Vars["problem"], c.problem)) {
				t.Errorf("%s: %+v", c.ref, res)
			}
		})
	}
}

func TestRulesRefNewerNeedsUpdateOption(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), "ref = \"v0.18.0\"\n")
	if _, err := detectRulesRef(context.Background(), probe(root, nil)); err == nil {
		t.Fatal("no update text in options: error, not a guess")
	}
	res := run(t, detectRulesRef, probe(root, map[string]any{"update_claude": "UPDATE CLAUDE"}))
	if res.Vars["fix"] != "UPDATE CLAUDE" {
		t.Fatalf("fix comes from the option: %+v", res.Vars)
	}
}

func TestTeamSettingsBrokenConfigStillCounts(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), "stacks = [\n")
	if !run(t, detectTeamSettings, probe(root, nil)).Missing {
		t.Fatal("buenzli.toml exists (even unparsable): the gate holds, settings.json missing")
	}
}

func TestSkipLineCarriesItemID(t *testing.T) {
	path := logTo(t)
	root := t.TempDir()
	put(t, filepath.Join(root, ".github", "workflows", "big.yml"), strings.Repeat("x", MaxFileBytes+1))
	p := probe(root, ciOpts)
	p.ItemID = "core.ci"
	run(t, detectCICommand, p)
	if !strings.Contains(readLog(t, path), `"item":"core.ci"`) {
		t.Fatalf("log: %s", readLog(t, path))
	}
}

func TestRulesRefShaSilent(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), "ref = \"0123456789abcdef0123456789abcdef01234567\"\n")
	if run(t, detectRulesRef, probe(root, nil)).Missing {
		t.Fatal("a sha is unknown: silent")
	}
}

func TestRulesRefVarsCarryBuiltins(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), "ref = \"v0.3.0\"\nstacks = [\"go\"]\n")
	o := Options{} // the core detector is built in: no stack detector is needed
	opts := items(it("core.rules_ref", "core.rules_ref", map[string]any{
		"message": "{problem}", "fix": "{fix}", "options": map[string]any{"vars": []any{"problem", "fix"}}}))
	out := text(t, handled(t)(o.handle(context.Background(), event(root), env(opts, ""))))
	if !strings.Contains(out, "run '/p/bin/buenzli' fetch-rules --root "+quotedRoot(root)) {
		t.Fatalf("fix var must expand {buenzli} and {root}:\n%s", out)
	}
}

// TestNonElixirConfigGate is the gate of core.rules and core.ci: only a `stacks` that fetch-rules
// accepts (a list of strings, empty included) and that does not list elixir is a rules project.
func TestNonElixirConfigGate(t *testing.T) {
	for _, tt := range []struct {
		name, config string
		want         bool
	}{
		{"only [docs]", "[docs]\nchoice = \"own\"\nformat = 1\n", false},
		{"empty file", "", false},
		{"empty stacks", "stacks = []\n", true},
		{"go", "stacks = [\"go\"]\n", true},
		{"elixir", "stacks = [\"go\", \"elixir\"]\n", false},
		{"not a list", "stacks = \"go\"\n", false},
		{"not only strings", "stacks = [\"go\", 1]\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, "buenzli.toml"), tt.config)
			got, err := nonElixirConfig(probe(root, nil), root)
			if err != nil || got != tt.want {
				t.Errorf("nonElixirConfig(%q) = %v, %v, want %v and no error", tt.config, got, err, tt.want)
			}
		})
	}
}

// A `ref` outside the range is reported with or without `stacks`; without them the fix also adds
// the key, so that the run it names accepts the file.
func TestRulesRefFixWithoutStacks(t *testing.T) {
	for _, tt := range []struct {
		name, config string
		wantStart    string
	}{
		{"no stacks", "ref = \"v0.3.0\"\n", "Ask the user; "},
		{"empty stacks", "ref = \"v0.3.0\"\nstacks = []\n", "Bump ref in buenzli.toml"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, "buenzli.toml"), tt.config)
			res := run(t, detectRulesRef, probe(root, nil))
			if !res.Missing {
				t.Fatalf("detectRulesRef(%q) reports nothing, want the old ref", tt.config)
			}
			fix := res.Vars["fix"]
			if !strings.HasPrefix(fix, tt.wantStart) || !strings.Contains(fix, "fetch-rules") {
				t.Errorf("detectRulesRef(%q) fix = %q, want it to start %q and name the run", tt.config, fix, tt.wantStart)
			}
		})
	}
}

func TestCoreRulesSkipsElixirConfig(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), "stacks = [\"elixir\"]\n")
	if run(t, detectRules, probe(root, nil)).Missing {
		t.Fatal("Elixir config: the Mix package delivers")
	}
}

func TestCoreRules(t *testing.T) {
	root := t.TempDir()
	if run(t, detectRules, probe(root, nil)).Missing {
		t.Fatal("no buenzli.toml: silent")
	}
	put(t, filepath.Join(root, "buenzli.toml"), "stacks = [\"go\"]\n")
	if !run(t, detectRules, probe(root, nil)).Missing {
		t.Fatal("config without rules: missing")
	}
	rules := filepath.Join(root, ".claude", "rules")
	put(t, filepath.Join(rules, "go-a.md"), "<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n")
	if !run(t, detectRules, probe(root, nil)).Missing {
		t.Fatal("no glob-table.json: missing")
	}
	put(t, filepath.Join(rules, "glob-table.json"), "{}")
	if run(t, detectRules, probe(root, nil)).Missing {
		t.Fatal("present")
	}
}

func TestCoreRulesBrokenConfigSkipped(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), "stacks = [\n")
	if _, err := detectRules(context.Background(), probe(root, nil)); err == nil {
		t.Fatal("a config that does not parse is an error (skipped), not missing")
	}
}

var ciOpts = map[string]any{"pattern": "fetch-rules --check"}

func TestCIPatternInCommentIgnored(t *testing.T) {
	root := t.TempDir()
	wf := filepath.Join(root, ".github", "workflows", "ci.yml")
	put(t, wf, "jobs:\n  # run: buenzli fetch-rules --check\n    #fetch-rules --check\n")
	if !run(t, detectCICommand, probe(root, ciOpts)).Missing {
		t.Fatal("pattern only in comments: missing")
	}
	put(t, wf, "steps:\n      - run: buenzli fetch-rules --check\n")
	if run(t, detectCICommand, probe(root, ciOpts)).Missing {
		t.Fatal("pattern on a command line")
	}
}

func TestCIWorkflowsAtGitRootItemBelow(t *testing.T) {
	top := t.TempDir()
	below := filepath.Join(top, "backend")
	put(t, filepath.Join(top, ".github", "workflows", "ci.yaml"), "run: mix buenzli.rules_sync --check\n")
	p := Probe{Harness: "claude", Start: below, Top: top, StackRoots: map[string]string{"elixir": below},
		Options: model.NewOptions(map[string]any{"pattern": "buenzli.rules_sync --check", "stack": "elixir"})}
	if run(t, detectCICommand, p).Missing {
		t.Fatal("workflow at the Git root holds the pattern")
	}
	p.Options = model.NewOptions(map[string]any{"pattern": "nothing like it", "stack": "elixir"})
	res := run(t, detectCICommand, p)
	if !res.Missing || res.Root != below {
		t.Fatalf("missing at the stack root: %+v", res)
	}
	put(t, filepath.Join(below, "Makefile"), "ci:\n\tmix nothing like it\n")
	p.Options = model.NewOptions(map[string]any{"pattern": "nothing like it", "stack": "elixir", "extra_files": []any{"Makefile"}})
	if run(t, detectCICommand, p).Missing {
		t.Fatal("extra file relative to the item root holds the pattern")
	}
}

func TestCIOversizeFileSkipped(t *testing.T) {
	root := t.TempDir()
	logTo(t)
	big := filepath.Join(root, ".github", "workflows", "big.yml")
	put(t, big, strings.Repeat("x", MaxFileBytes+1)+"\nrun: fetch-rules --check\n")
	if run(t, detectCICommand, probe(root, ciOpts)).Missing {
		t.Fatal("only an unread file: no guess, not missing")
	}
	put(t, filepath.Join(root, ".github", "workflows", "ok.yml"), "run: fetch-rules --check\n")
	if run(t, detectCICommand, probe(root, ciOpts)).Missing {
		t.Fatal("pattern in the readable file")
	}
	put(t, filepath.Join(root, ".github", "workflows", "ok.yml"), "run: other\n")
	if run(t, detectCICommand, probe(root, ciOpts)).Missing {
		t.Fatal("unread file next to a readable one without a match: still no guess")
	}
}

func TestCINoWorkflowsSilent(t *testing.T) {
	if run(t, detectCICommand, probe(t.TempDir(), ciOpts)).Missing {
		t.Fatal("no workflows: silent")
	}
}

func TestCIConfigGate(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, ".github", "workflows", "ci.yml"), "run: other\n")
	opts := map[string]any{"pattern": "fetch-rules --check", "config_gate": true}
	if run(t, detectCICommand, probe(root, opts)).Missing {
		t.Fatal("no buenzli.toml: gated off")
	}
	put(t, filepath.Join(root, "buenzli.toml"), "stacks = [\"elixir\"]\n")
	if run(t, detectCICommand, probe(root, opts)).Missing {
		t.Fatal("Elixir config: gated off")
	}
	put(t, filepath.Join(root, "buenzli.toml"), "stacks = [\"go\"]\n")
	if !run(t, detectCICommand, probe(root, opts)).Missing {
		t.Fatal("go config without the CI line: missing")
	}
}

func TestCIManyFilesNoGuess(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < MaxFiles+1; i++ {
		put(t, filepath.Join(root, ".github", "workflows", strings.Repeat("a", 1)+string(rune('a'+i%26))+strings.Repeat("b", i/26)+".yml"), "run: other\n")
	}
	if run(t, detectCICommand, probe(root, ciOpts)).Missing {
		t.Fatal("more files than the cap: not read in full, no guess")
	}
}

func TestNoGitNoStackRootIsNoProject(t *testing.T) {
	home := t.TempDir()
	put(t, filepath.Join(home, ".claude", "rules", "x.md"), "<!-- GENERATED v2 by x; y\n-->\n")
	put(t, filepath.Join(home, "buenzli.toml"), "ref = \"v0.1.0\"\nstacks = [\"go\"]\n")
	put(t, filepath.Join(home, ".github", "workflows", "ci.yml"), "run: echo\n")
	p := Probe{Harness: "claude", Start: home}
	for name, d := range map[string]Detector{"header": detectRuleHeader, "ref": detectRulesRef, "rules": detectRules} {
		t.Run(name, func(t *testing.T) {
			if res := run(t, d, p); res.Missing || res.Root != "" {
				t.Errorf("%s: %+v", name, res)
			}
		})
	}
	p.Options = model.NewOptions(ciOpts)
	if res := run(t, detectCICommand, p); res.Missing || res.Root != "" {
		t.Errorf("ci: %+v", res)
	}
}

func TestMixRootBelowGitRoot(t *testing.T) {
	top := t.TempDir()
	backend := filepath.Join(top, "backend")
	put(t, filepath.Join(backend, ".claude", "rules", "x.md"), "<!-- GENERATED v2 by mix buenzli.rules_sync; y\n-->\n")
	p := Probe{Harness: "claude", Start: backend, Top: top, StackRoots: map[string]string{"elixir": backend}}
	if res := run(t, detectRuleHeader, p); !res.Missing || res.Root != backend {
		t.Fatalf("header at the Mix root: %+v", res)
	}
	put(t, filepath.Join(backend, "buenzli.toml"), "ref = \"v0.1.0\"\n")
	p.Options = model.NewOptions(map[string]any{"update_claude": "claude plugin update x"})
	if res := run(t, detectRulesRef, p); !res.Missing || res.Root != backend {
		t.Fatalf("ref at the Mix root: %+v", res)
	}
	// a Mix root that is the Git root is looked at once
	p.Top = backend
	if got := projectRoots(p); len(got) != 1 {
		t.Fatalf("roots: %v", got)
	}
}

func TestHasCommandTokensInOrder(t *testing.T) {
	cases := []struct {
		text, pattern string
		want          bool
	}{
		{"run: buenzli fetch-rules --root . --check\n", "fetch-rules --check", true},
		{"run: mix buenzli.rules_sync --check\n", "buenzli.rules_sync --check", true},
		{"run: mix buenzli.rules_sync --force --check\n", "buenzli.rules_sync --check", true},
		{"run: buenzli fetch-rules --root .\n", "fetch-rules --check", false},
		{"run: buenzli --check fetch-rules\n", "fetch-rules --check", false},
		{"  # buenzli fetch-rules --root . --check\n", "fetch-rules --check", false},
		{"run: buenzli fetch-rules\n  --check\n", "fetch-rules --check", false},
		{"run: buenzli fetch-rules --root . && mix format --check-formatted\n", "fetch-rules --check", false},
		{"run: buenzli fetch-rules --checksum x\n", "fetch-rules --check", false},
		{"run: buenzli fetch-rules --root . && buenzli fetch-rules --check\n", "fetch-rules --check", true},
		{"run: echo buenzli fetch-rules --check\n", "fetch-rules --check", false},
		{"      - run: FOO=1 mix buenzli.rules_sync --check\n", "buenzli.rules_sync --check", true},
		{"  aliases: [precommit: [\"buenzli.rules_sync --check\"]]\n", "buenzli.rules_sync --check", true},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%q %q", c.text, c.pattern), func(t *testing.T) {
			if got := hasCommand(c.text, c.pattern); got != c.want {
				t.Errorf("%q vs %q: %v", c.text, c.pattern, got)
			}
		})
	}
}

// gitRepo makes a Git repository with the given files added to the index.
func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, text := range files {
		put(t, filepath.Join(root, filepath.FromSlash(rel)), text)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return root
}

const specPath = "docs/superpowers/specs/a.md"

func TestCommandPresentFetchRulesContinuation(t *testing.T) {
	for text, want := range map[string]bool{
		"buenzli fetch-rules --root . \\\n  --check\n": true,
		"echo \"a | buenzli fetch-rules --check\"\n":   false,
		"buenzli fetch-rules --check; echo ok\n":       true,
		"echo \"x\" | buenzli fetch-rules --check\n":   true,
	} {
		t.Run(fmt.Sprintf("%q", text), func(t *testing.T) {
			if got := hasCommand(text, "fetch-rules --check"); got != want {
				t.Errorf("%q: got %v", text, got)
			}
		})
	}
}

func TestCommandPresent(t *testing.T) {
	two := [][]string{{"spec-check", "--staged"}, {"buenzli.spec_check", "--staged"}}
	cases := []struct {
		text string
		want bool
	}{
		{"#!/bin/sh\nbuenzli spec-check --staged || exit 1\n", true},
		{"mix buenzli.spec_check --staged || exit 1\n", true},
		{"(cd 'backend' && mix buenzli.spec_check --staged) || exit 1\n", true},
		{"exec buenzli spec-check --root . --staged\n", true},
		{"# buenzli spec-check --staged\n", false},
		{"buenzli spec-checker --staged\n", false},
		{"echo spec-check --staged\n", false},
		{"echo buenzli spec-check --staged\n", false},
		{"buenzli spec-check\n", false},
		{"printf 'x'; buenzli spec-check --staged\n", true},
		{"buenzli spec-check \\\n  --staged\n", true},
		{"buenzli spec-check \\\r\n  --staged\n", true},
		{"echo \"a | buenzli spec-check --staged\"\n", false},
		{"echo 'a; buenzli spec-check --staged'\n", false},
		{"echo ok && buenzli spec-check --staged\n", true},
		// The guarded forms, the reporter's multi-line form and an echo after else
		{specGateTop + "\n", true},
		{specGateSub("'backend'", "'backend/mix.lock'") + "\n", true},
		{"if grep -q ':buenzli_elixir' mix.exs 2>/dev/null; then\n  mix buenzli.spec_check --staged || exit 1\nfi\n", true},
		{"if true; then :; else echo 'skipped buenzli.spec_check --staged'; fi\n", false},
		{"else echo 'gate: buenzli.spec_check --staged'\n", false},
		// a trailing comment runs nothing
		{"buenzli spec-check --staged # the gate\n", true},
		{"echo \" # \"; buenzli spec-check --staged\n", true},
		{"echo ' # ' && buenzli spec-check --staged\n", true},
		{"git log --grep=a#b && buenzli spec-check --staged\n", true},
		// an escaped quote opens nothing, a backslash in single quotes escapes nothing, a tab is a blank
		{"make X=\\\" # buenzli spec-check --staged\n", false},
		{"make 'a\\' # buenzli spec-check --staged\n", false},
		{"make\t# buenzli spec-check --staged\n", false},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%q", c.text), func(t *testing.T) {
			got := false
			for _, toks := range two {
				got = got || commandPresent(c.text, toks)
			}
			if got != c.want {
				t.Errorf("%q: got %v", c.text, got)
			}
		})
	}
}

// placeOf is where the offered line goes when the hook file is the project's own.
func placeOf(hook string) string {
	return "create or edit " + Literal(shellQuoteForTest(hook)) + " (when creating it, start it with #!/bin/sh and make it executable; " +
		"when it exists, keep its content and add the line before its last command)"
}

func TestSpecGateOffered(t *testing.T) {
	root := gitRepo(t, map[string]string{specPath: "# s\n"})
	res := run(t, detectSpecGate, probe(root, nil))
	if !res.Missing || res.Root != root || res.Vars["command"] != specGateBinary("<version>") {
		t.Fatalf("specs and no hook: %+v", res)
	}
	if want := placeOf(filepath.Join(root, ".git", "hooks", "pre-commit")); res.Vars["place"] != want {
		t.Fatalf("place %q, want %q", res.Vars["place"], want)
	}
	if note := res.Vars["note"]; !strings.Contains(note, ".tools/buenzli/buenzli") || strings.Contains(note, "mix") {
		t.Errorf("note outside Elixir: %q", note)
	}
	put(t, filepath.Join(root, ".git", "hooks", "pre-commit"), "#!/bin/sh\necho other\n")
	if !run(t, detectSpecGate, probe(root, nil)).Missing {
		t.Fatal("a hook without the gate: missing")
	}
}

// specGateBinary is the offered line outside Elixir, written out here so the test pins the exact
// text (braces are doubled in the var value, as expandText prints them single).
func specGateBinary(version string) string {
	return `b=$(command -v buenzli || echo .tools/buenzli/buenzli); [ -x "$b" ] || {{ echo "buenzli not found: run ` +
		`setup/install.sh --version ` + version + ` --dir .tools/buenzli (see https://github.com/Che4ter/agent-buenzli#ci-and-machines-without-the-plugin)" >&2; exit 1; }}; ` +
		`"$b" spec-check --staged || exit 1`
}

func TestSpecGateLineRef(t *testing.T) {
	for _, c := range []struct{ toml, version string }{
		{"", "<version>"},
		{"ref = \"v0.6.0\"\n", "0.6.0"},
		{"ref = \"0.6.1-rc.1\"\n", "0.6.1-rc.1"},
		{"ref = \"0123456789abcdef0123456789abcdef01234567\"\n", "<version>"},
		{"ref = \"main\"\n", "<version>"},
	} {
		t.Run(c.version+c.toml, func(t *testing.T) {
			files := map[string]string{specPath: "# s\n"}
			if c.toml != "" {
				files["buenzli.toml"] = c.toml
			}
			res := run(t, detectSpecGate, probe(gitRepo(t, files), nil))
			if got, want := res.Vars["command"], specGateBinary(c.version); got != want {
				t.Errorf("command = %q, want %q", got, want)
			}
		})
	}
}

// TestSpecGateLineRunsUnderSh runs the offered line (braces undoubled) with a PATH that holds
// only the tools the line needs: no binary stops it with the install line, a project-local
// binary is run, and the binary on PATH wins.
func TestSpecGateLineRunsUnderSh(t *testing.T) {
	line := binarySpecGate("0.6.0")
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	fake := func(dir, name, body string) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	runLine := func(proj, path string) (string, string, int) {
		cmd := exec.Command(sh, "-c", line)
		cmd.Dir = proj
		cmd.Env = []string{"PATH=" + path}
		var so, se strings.Builder
		cmd.Stdout, cmd.Stderr = &so, &se
		code := 0
		if err := cmd.Run(); err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				t.Fatal(err)
			}
			code = ee.ExitCode()
		}
		return so.String(), se.String(), code
	}
	empty := t.TempDir() // no buenzli, and `command` and `echo` are shell builtins
	t.Run("no binary", func(t *testing.T) {
		out, errOut, code := runLine(t.TempDir(), empty)
		want := "buenzli not found: run setup/install.sh --version 0.6.0 --dir .tools/buenzli (see https://github.com/Che4ter/agent-buenzli#ci-and-machines-without-the-plugin)\n"
		if code != 1 || out != "" || errOut != want {
			t.Errorf("code %d, stdout %q, stderr %q; want 1, empty, %q", code, out, errOut, want)
		}
	})
	t.Run("project-local binary", func(t *testing.T) {
		proj := t.TempDir()
		fake(filepath.Join(proj, ".tools", "buenzli"), "buenzli", "echo local \"$@\"\n")
		out, _, code := runLine(proj, empty)
		if code != 0 || out != "local spec-check --staged\n" {
			t.Errorf("code %d, stdout %q", code, out)
		}
	})
	t.Run("project-local binary fails the commit", func(t *testing.T) {
		proj := t.TempDir()
		fake(filepath.Join(proj, ".tools", "buenzli"), "buenzli", "exit 1\n")
		if _, _, code := runLine(proj, empty); code != 1 {
			t.Errorf("code %d, want 1", code)
		}
	})
	t.Run("binary on PATH wins", func(t *testing.T) {
		proj, bin := t.TempDir(), t.TempDir()
		fake(filepath.Join(proj, ".tools", "buenzli"), "buenzli", "echo local\n")
		fake(bin, "buenzli", "echo path\n")
		if out, _, code := runLine(proj, bin); code != 0 || out != "path\n" {
			t.Errorf("code %d, stdout %q", code, out)
		}
	})
}

// TestSpecGatePresentAcceptsOldAndNewLine: a hook that holds the first form of the line stays
// adopted, and so does one with the current form.
func TestSpecGatePresentAcceptsOldAndNewLine(t *testing.T) {
	for name, line := range map[string]string{
		"old": "buenzli spec-check --staged || exit 1",
		"new": strings.NewReplacer("{{", "{", "}}", "}").Replace(specGateBinary("0.6.0")),
	} {
		t.Run(name, func(t *testing.T) {
			root := gitRepo(t, map[string]string{specPath: "# s\n"})
			put(t, filepath.Join(root, ".git", "hooks", "pre-commit"), "#!/bin/sh\n"+line+"\n")
			if run(t, detectSpecGate, probe(root, nil)).Missing {
				t.Fatal("the gate is present: not missing")
			}
		})
	}
}

// TestSpecGateTextNoBypass: the item's text never suggests skipping the gate.
func TestSpecGateTextNoBypass(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "stack.toml"))
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(data), `id = "spec_gate"`)
	if i < 0 {
		t.Fatal("no spec_gate item")
	}
	item := string(data[i:])
	if j := strings.Index(item, "\n[[setup]]"); j >= 0 {
		item = item[:j]
	}
	item += mixGateNote + binaryGateNote
	for _, bad := range []string{"no-verify", "skips it for one commit"} {
		if strings.Contains(item, bad) {
			t.Errorf("spec_gate item holds %q", bad)
		}
	}
	if !strings.Contains(item, "one line naming the install command") {
		t.Error("spec_gate fix does not say the hook names the install command")
	}
}

func TestSpecGatePresent(t *testing.T) {
	root := gitRepo(t, map[string]string{specPath: "# s\n"})
	hook := filepath.Join(root, ".git", "hooks", "pre-commit")
	for _, line := range []string{"buenzli spec-check --staged", "mix buenzli.spec_check --staged"} {
		put(t, hook, "#!/bin/sh\n"+line+"\n")
		if run(t, detectSpecGate, probe(root, nil)).Missing {
			t.Fatalf("hook with %q: present", line)
		}
	}
}

func TestSpecGateElixirCommand(t *testing.T) {
	root := gitRepo(t, map[string]string{specPath: "# s\n"})
	p := probe(root, nil)
	p.Stacks = []string{"elixir"}
	res := run(t, detectSpecGate, p)
	if !res.Missing || res.Vars["command"] != specGateTop {
		t.Fatalf("elixir: %+v", res)
	}
	if note := res.Vars["note"]; !strings.Contains(note, "mix deps.get") {
		t.Errorf("note in Elixir: %q", note)
	}
}

// specGateTop is the offered Mix line at the Git root, written out here so the test pins
// the exact text.
const specGateTop = "if grep -qs '\"buenzli_elixir\"' mix.lock; then mix buenzli.spec_check --staged || exit 1; " +
	"else echo 'spec gate skipped: buenzli_elixir is not in mix.lock in this checkout' >&2; fi"

// specGateSub is the offered Mix line for an Elixir root below the Git root, given its quoted
// folder and quoted mix.lock path.
func specGateSub(dir, lock string) string {
	return "if grep -qs '\"buenzli_elixir\"' " + lock + "; then (cd " + dir +
		" && mix buenzli.spec_check --staged) || exit 1; " +
		"else echo 'spec gate skipped: buenzli_elixir is not in the Elixir root mix.lock in this checkout' >&2; fi"
}

func TestSpecGatePresentForms(t *testing.T) {
	root := gitRepo(t, map[string]string{specPath: "# s\n"})
	p := probe(root, nil)
	p.Stacks = []string{"elixir"}
	hook := filepath.Join(root, ".git", "hooks", "pre-commit")
	for _, text := range []string{
		specGateTop,
		specGateSub("'backend'", "'backend/mix.lock'"),
		"mix buenzli.spec_check --staged || exit 1",
		"(cd 'backend' && mix buenzli.spec_check --staged) || exit 1",
		"if grep -q ':buenzli_elixir' mix.exs 2>/dev/null; then\n  mix buenzli.spec_check --staged || exit 1\nfi",
	} {
		put(t, hook, "#!/bin/sh\n"+text+"\n")
		if run(t, detectSpecGate, p).Missing {
			t.Errorf("hook with %q: installed", text)
		}
	}
	put(t, hook, "#!/bin/sh\nif false; then :; else echo 'add mix buenzli.spec_check --staged'; fi\n")
	if !run(t, detectSpecGate, p).Missing {
		t.Error("only an echo after else names the gate: missing")
	}
}

func TestSpecGateOfferedSubfolderQuoting(t *testing.T) {
	for _, dir := range []string{"my backend", "back{end}"} {
		t.Run(dir, func(t *testing.T) {
			root := gitRepo(t, map[string]string{
				dir + "/specs/a.md":   "# s\n",
				dir + "/buenzli.toml": "[spec]\nspecs = [\"specs/*.md\"]\n",
				dir + "/mix.exs":      "x\n",
			})
			p := probe(root, nil)
			p.Stacks = []string{"elixir"}
			p.StackRoots = map[string]string{"elixir": filepath.Join(root, dir)}
			res := run(t, detectSpecGate, p)
			want := Literal(specGateSub("'"+dir+"'", "'"+dir+"/mix.lock'"))
			if !res.Missing || res.Vars["command"] != want {
				t.Fatalf("command %q, want %q", res.Vars["command"], want)
			}
		})
	}
}

// TestSpecGateLineUnderSh runs the offered lines with sh -c: a checkout whose mix.lock lacks the
// dependency skips with one stderr line and exit 0, a refusal still stops the commit (an umbrella
// whose dependency is declared only in an app's mix.exs too), and a quoted subfolder with a space
// is found.
func TestSpecGateLineUnderSh(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs sh")
	}
	bin := t.TempDir()
	put(t, filepath.Join(bin, "mix"), "#!/bin/sh\npwd > \"$MIX_PWD\"\nexit \"$MIX_EXIT\"\n")
	if err := os.Chmod(filepath.Join(bin, "mix"), 0o755); err != nil {
		t.Fatal(err)
	}
	sh := newShell(runtime.GOOS, "claude")
	runLine := func(dir, line, mixExit string) (int, string, string) {
		t.Helper()
		marker := filepath.Join(t.TempDir(), "pwd")
		cmd := exec.Command("sh", "-c", line)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
			"MIX_EXIT="+mixExit, "MIX_PWD="+marker)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		err := cmd.Run()
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		ran, _ := os.ReadFile(marker)
		return code, stderr.String(), strings.TrimSpace(string(ran))
	}

	const lock = "%{\n  \"buenzli_elixir\": {:git, \"https://example.org/x.git\", \"abc\", [ref: \"v1\"]},\n}\n"
	top := t.TempDir()
	code, stderr, ran := runLine(top, specGateTop, "1")
	if code != 0 || ran != "" || strings.Count(stderr, "\n") != 1 || !strings.HasPrefix(stderr, "spec gate skipped") {
		t.Fatalf("no mix.lock: exit %d, stderr %q, mix ran in %q", code, stderr, ran)
	}
	// the dependency named only in mix.exs (or a comment) is not adopted in this checkout
	put(t, filepath.Join(top, "mix.exs"), "# {:buenzli_elixir, git: \"x\"}\ndefp deps, do: [{:buenzli_elixir, git: \"x\"}]\n")
	put(t, filepath.Join(top, "mix.lock"), "%{\n  \"credo\": {:hex, :credo, \"1.7.0\"},\n}\n")
	if code, _, ran = runLine(top, specGateTop, "1"); code != 0 || ran != "" {
		t.Fatalf("lock without the dependency: exit %d, mix ran in %q", code, ran)
	}
	put(t, filepath.Join(top, "mix.lock"), lock)
	if code, _, ran = runLine(top, specGateTop, "1"); code != 1 || ran == "" {
		t.Fatalf("dep present and mix refuses: exit %d, mix ran in %q", code, ran)
	}

	// an umbrella: the dependency is declared only in apps/x/mix.exs, the lock is at the root
	umbrella := t.TempDir()
	put(t, filepath.Join(umbrella, "mix.exs"), "defp deps, do: []\n")
	put(t, filepath.Join(umbrella, "apps", "x", "mix.exs"), "defp deps, do: [{:buenzli_elixir, git: \"x\"}]\n")
	put(t, filepath.Join(umbrella, "mix.lock"), lock)
	if code, _, ran = runLine(umbrella, specGateTop, "1"); code != 1 || ran == "" {
		t.Fatalf("umbrella, mix refuses: exit %d, mix ran in %q", code, ran)
	}

	dir := "my backend"
	sub := specGateSub(sh.quote(dir), sh.quote(dir+"/mix.lock"))
	put(t, filepath.Join(top, dir, "mix.lock"), lock)
	code, _, ran = runLine(top, sub, "0")
	if code != 0 || filepath.Base(ran) != dir {
		t.Fatalf("subfolder with a space: exit %d, mix ran in %q", code, ran)
	}
	if code, _, _ = runLine(top, sub, "1"); code != 1 {
		t.Fatalf("subfolder, mix refuses: exit %d", code)
	}
	if err := os.Remove(filepath.Join(top, dir, "mix.lock")); err != nil {
		t.Fatal(err)
	}
	if code, stderr, ran = runLine(top, sub, "1"); code != 0 || ran != "" || strings.Count(stderr, "\n") != 1 {
		t.Fatalf("subfolder without mix.lock: exit %d, stderr %q, mix ran in %q", code, stderr, ran)
	}
}

func shellQuoteForTest(p string) string {
	return newShell(runtime.GOOS, "claude").quote(p)
}

func TestSpecGateHookInLinkedWorktreeAndHooksPath(t *testing.T) {
	root := gitRepo(t, map[string]string{specPath: "# s\n"})
	hooks := filepath.Join(root, "myhooks")
	cmd := exec.Command("git", "config", "core.hooksPath", hooks)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	res := run(t, detectSpecGate, probe(root, nil))
	if want := placeOf(filepath.Join(hooks, "pre-commit")); res.Vars["place"] != want {
		t.Fatalf("hooksPath: place %q, want %q", res.Vars["place"], want)
	}
	put(t, filepath.Join(hooks, "pre-commit"), "buenzli spec-check --staged || exit 1\n")
	if run(t, detectSpecGate, probe(root, nil)).Missing {
		t.Fatal("gate under core.hooksPath")
	}
}

func TestSpecGateHusky(t *testing.T) {
	root := gitRepo(t, map[string]string{specPath: "# s\n"})
	cmd := exec.Command("git", "config", "core.hooksPath", ".husky/_")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	put(t, filepath.Join(root, ".husky/_/h"), "#!/usr/bin/env sh\n")
	put(t, filepath.Join(root, ".husky/_/pre-commit"), "#!/usr/bin/env sh\n. \"$(dirname \"$0\")/h\"")
	res := run(t, detectSpecGate, probe(root, nil))
	if want := placeOf(filepath.Join(root, ".husky", "pre-commit")); !res.Missing || res.Vars["place"] != want {
		t.Errorf("no gate yet: missing %v, place %q; want the project's own hook, %q", res.Missing, res.Vars["place"], want)
	}
	put(t, filepath.Join(root, ".husky/pre-commit"), "buenzli spec-check --staged || exit 1\n")
	if run(t, detectSpecGate, probe(root, nil)).Missing {
		t.Error("the gate in .husky/pre-commit is not seen")
	}
}

func TestSpecGateMonorepoElixirSubfolder(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"backend/specs/a.md":   "# s\n",
		"backend/buenzli.toml": "[spec]\nspecs = [\"specs/*.md\"]\n",
		"backend/mix.exs":      "x\n",
	})
	p := probe(root, nil)
	p.Stacks = []string{"elixir"}
	p.StackRoots = map[string]string{"elixir": filepath.Join(root, "backend")}
	res := run(t, detectSpecGate, p)
	want := specGateSub("'backend'", "'backend/mix.lock'")
	if !res.Missing || res.Vars["command"] != want || res.Root != root {
		t.Fatalf("monorepo: %+v, want command %q", res, want)
	}
	// the globs come from the Mix root's buenzli.toml: without that [spec] the file is no spec
	put(t, filepath.Join(root, "backend", "buenzli.toml"), "stacks = [\"elixir\"]\n")
	if run(t, detectSpecGate, p).Missing {
		t.Fatal("default globs do not match backend/specs/a.md")
	}
}

func TestSpecGateNoSpecsSilent(t *testing.T) {
	root := gitRepo(t, map[string]string{"README.md": "x\n", "specs/a.md": "x\n"})
	if run(t, detectSpecGate, probe(root, nil)).Missing {
		t.Fatal("no file matches the spec globs: silent")
	}
	if run(t, detectSpecGate, Probe{Harness: "claude", Start: t.TempDir()}).Missing {
		t.Fatal("no Git: silent")
	}
}

func TestSpecGateCustomGlobs(t *testing.T) {
	root := gitRepo(t, map[string]string{"specs/a.md": "x\n", "buenzli.toml": "[spec]\nspecs = [\"specs/*.md\"]\n"})
	if !run(t, detectSpecGate, probe(root, nil)).Missing {
		t.Fatal("[spec] globs widen the match")
	}
}

func TestSpecGateUnreadableHookSkipped(t *testing.T) {
	root := gitRepo(t, map[string]string{specPath: "# s\n"})
	put(t, filepath.Join(root, ".git", "hooks", "pre-commit", "x"), "") // a folder, not a file
	if _, err := detectSpecGate(context.Background(), probe(root, nil)); err == nil {
		t.Fatal("an unreadable hook is an error (skipped), not missing")
	}
}

// twoRoots is a Git root and a Mix root below it, each with a generated rule file of version v.
func twoRoots(t *testing.T, header string) (Probe, string, string) {
	t.Helper()
	top := t.TempDir()
	backend := filepath.Join(top, "backend")
	put(t, filepath.Join(top, ".claude", "rules", "a.md"), header)
	put(t, filepath.Join(backend, ".claude", "rules", "a.md"), header)
	p := Probe{Harness: "claude", Start: backend, Top: top, ItemID: "core.rule_header",
		StackRoots: map[string]string{"elixir": backend}}
	return p, top, backend
}

func declineOnly(roots ...string) func(id, root string) bool {
	return func(_, root string) bool { return slices.Contains(roots, root) }
}

func TestRuleHeaderSecondRootAfterDecline(t *testing.T) {
	p, top, backend := twoRoots(t, "<!-- GENERATED v7 by x; y\n-->\n")
	if res := run(t, detectRuleHeader, p); !res.Missing || res.Root != top {
		t.Fatalf("nothing declined: %+v", res)
	}
	p.Declined = declineOnly(top)
	if res := run(t, detectRuleHeader, p); !res.Missing || res.Root != backend {
		t.Fatalf("Git root declined: %+v", res)
	}
	p.Declined = declineOnly(top, backend)
	if res := run(t, detectRuleHeader, p); !res.Missing || res.Root != top {
		t.Fatalf("all declined: the first root, declined by the handler: %+v", res)
	}
}

func TestRulesRefSecondRootAfterDecline(t *testing.T) {
	p, top, backend := twoRoots(t, "")
	put(t, filepath.Join(top, "buenzli.toml"), "ref = \"v0.1.0\"\n")
	put(t, filepath.Join(backend, "buenzli.toml"), "ref = \"v0.1.0\"\n")
	p.ItemID = "core.rules_ref"
	p.Options = model.NewOptions(map[string]any{"update_claude": "claude plugin update x"})
	p.Declined = declineOnly(top)
	if res := run(t, detectRulesRef, p); !res.Missing || res.Root != backend {
		t.Fatalf("Git root declined: %+v", res)
	}
	p.Declined = declineOnly(top, backend)
	if res := run(t, detectRulesRef, p); !res.Missing || res.Root != top {
		t.Fatalf("all declined: %+v", res)
	}
}

func TestRuleHeaderOverflowIsUnknown(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, ".claude", "rules", "a.md"), "<!-- GENERATED v99999999999999999999 by x; y\n-->\n")
	if !run(t, detectRuleHeader, probe(root, nil)).Missing {
		t.Fatal("a version too large for an int is an unknown header version, not a skipped file")
	}
}

func TestAnySpecTrackedLinkedWorktree(t *testing.T) {
	root := gitRepo(t, map[string]string{"README.md": "x\n"})
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git(root, "commit", "-q", "-m", "init")
	wt := filepath.Join(t.TempDir(), "wt")
	git(root, "worktree", "add", "-q", wt)
	put(t, filepath.Join(wt, "sub", specPath), "# s\n")
	git(wt, "add", "-A")
	// The subfolder as top is what makes the GIT_DIR handling observable: with GIT_DIR kept, git
	// would take that subfolder as the worktree top. Production passes the toplevel.
	// a hook of a linked worktree runs with an absolute GIT_DIR and no GIT_WORK_TREE
	adminDir := strings.TrimSpace(func() string {
		cmd := exec.Command("git", "rev-parse", "--absolute-git-dir")
		cmd.Dir = wt
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}())
	t.Setenv("GIT_DIR", adminDir)
	g, err := speccheck.LoadGlobs(wt)
	if err != nil {
		t.Fatal(err)
	}
	found, err := anySpecTracked(context.Background(), filepath.Join(wt, "sub"), g, ".", specGateTimeout)
	if err != nil || !found {
		t.Fatalf("found %v, err %v", found, err)
	}
}

func TestAnySpecTrackedTimeoutKeepsArrivedMatch(t *testing.T) {
	root := gitRepo(t, map[string]string{"README.md": "x\n"})
	g, err := speccheck.LoadGlobs(root)
	if err != nil {
		t.Fatal(err)
	}
	// timedOut is anySpecTracked with a git that prints listing and hangs. A timeout that struck before
	// the git had printed says nothing about what arrived, so the next one is longer.
	timedOut := func(listing string) (bool, error) {
		t.Helper()
		printed := filepath.Join(t.TempDir(), "printed")
		fakegit.Install(t, fakegit.Rule{Sub: "ls-files", Print: listing, Printed: printed, Sleep: time.Minute})
		for timeout := 500 * time.Millisecond; timeout < 30*time.Second; timeout *= 2 {
			found, err := anySpecTracked(t.Context(), root, g, ".", timeout)
			if fileio.IsFile(printed) {
				return found, err
			}
		}
		t.Fatal("the fake git printed nothing")
		return false, nil
	}
	if found, err := timedOut(specPath + "\x00docs/other"); err != nil || !found {
		t.Fatalf("a spec path arrived before the timeout: found %v, err %v", found, err)
	}
	if found, err := timedOut("README.md\x00docs/superpowers/sp"); found || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("no match, the cut path is not read: found %v, err %v", found, err)
	}
}

// TestAnySpecTrackedCancelTakesTheTimeoutBranch: a caller that cancels its context mid-listing
// gets what the timeout gives: the paths that arrived are scanned.
func TestAnySpecTrackedCancelTakesTheTimeoutBranch(t *testing.T) {
	root := gitRepo(t, map[string]string{"README.md": "x\n"})
	g, err := speccheck.LoadGlobs(root)
	if err != nil {
		t.Fatal(err)
	}
	printed := filepath.Join(t.TempDir(), "printed")
	fakegit.Install(t, fakegit.Rule{Sub: "ls-files", Print: specPath + "\x00docs/other", Printed: printed, Sleep: time.Minute})
	ctx, cancel := context.WithCancel(t.Context())
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		for !fileio.IsFile(printed) && ctx.Err() == nil {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	defer func() {
		cancel()
		<-watched
	}()
	found, err := anySpecTracked(ctx, root, g, ".", time.Minute)
	if err != nil || !found {
		t.Fatalf("a spec path arrived before the cancel: found %v, err %v", found, err)
	}
}

func TestSpecGateHookPathWithBracesPrintsLiterally(t *testing.T) {
	root := gitRepo(t, map[string]string{specPath: "# s\n"})
	hooks := filepath.Join(root, "my{{x}}hooks{y}}")
	cmd := exec.Command("git", "config", "core.hooksPath", hooks)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	res := run(t, detectSpecGate, probe(root, nil))
	if !res.Missing {
		t.Fatalf("specs and no hook: %+v", res)
	}
	e := evaluated{it: item{Options: model.NewOptions(map[string]any{"vars": []any{"command", "place"}})}, res: res}
	want := shellQuoteForTest(filepath.Join(hooks, "pre-commit"))
	if got := expand(hooklog.Logger{}, "{place}", e, "/bin/b", root); !strings.Contains(got, want) {
		t.Errorf("printed hook %q, want the literal path %q", got, want)
	}
}

// Setup items core.config, core.docs, core.spec_format.

const cfg05 = "repo = \"https://example.invalid/r.git\"\nref = \"v0.5.0\"\nstacks = []\n"

// docsTree writes a docs tree of the given style ("own" or "close") under root.
func docsTree(t *testing.T, root, style string) {
	t.Helper()
	status := "> **Status (2026-01-01):** current — written for the test\n\n# Doc\n"
	record := "---\nstatus: accepted\ndate: 2026-01-01\n---\n\n# Record\n"
	if style == "own" {
		record = "# Record\n\nStatus: accepted\n"
	}
	put(t, filepath.Join(root, "docs", "README.md"), status)
	put(t, filepath.Join(root, "docs", "guide.md"), status)
	put(t, filepath.Join(root, "docs", "decisions", "0001-one-store.md"), record)
}

func TestConfigMissing(t *testing.T) {
	root := t.TempDir()
	res := run(t, detectConfig, probe(root, nil))
	if !res.Missing || res.Root != root {
		t.Fatalf("Git root without buenzli.toml: %+v", res)
	}
	put(t, filepath.Join(root, "buenzli.toml"), "stacks = []\n")
	if run(t, detectConfig, probe(root, nil)).Missing {
		t.Fatal("buenzli.toml present: not missing")
	}
	if res := run(t, detectConfig, Probe{Start: t.TempDir()}); res.Missing || res.Root != "" {
		t.Fatalf("no Git: no project, silent: %+v", res)
	}
	bare := t.TempDir()
	p := probe(bare, nil)
	p.StackRoots = map[string]string{"elixir": bare}
	if run(t, detectConfig, p).Missing {
		t.Fatal("the Git root is the Elixir root: elixir.config offers it, core.config is silent")
	}
	p.StackRoots = map[string]string{"elixir": filepath.Join(bare, "backend")}
	if res := run(t, detectConfig, p); !res.Missing || res.Root != bare {
		t.Fatalf("Elixir root below the Git root: the Git root is offered: %+v", res)
	}
}

// fakePinner is a stack that pins in pin.txt; pinned is its Pinned.
type fakePinner struct {
	pinned func(root string) (string, error)
}

func (f fakePinner) Pinned(root string) (string, error) { return f.pinned(root) }

func (f fakePinner) Pin(ctx context.Context, files refreshplan.Files, _ string) (refreshplan.Pin, bool, error) {
	data, found, err := files.Read(ctx, "pin.txt", 100)
	return refreshplan.Pin{File: "pin.txt", Version: string(data), Slow: true}, found, err
}

func TestDocsVersionGate(t *testing.T) {
	pinners := map[string]Pinner{"gatetest": fakePinner{pinned: func(root string) (string, error) {
		data, err := os.ReadFile(filepath.Join(root, "PIN"))
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return strings.TrimSpace(string(data)), err
	}}}
	cases := []struct {
		config, pin string
		want        bool
	}{
		{cfg05, "", true},
		{strings.Replace(cfg05, "v0.5.0", "v0.5.0-rc.1", 1), "", true},
		{strings.Replace(cfg05, "v0.5.0", "v1.0.0", 1), "", true},
		{strings.Replace(cfg05, "v0.5.0", "v0.4.0", 1), "", false},
		{strings.Replace(cfg05, "v0.5.0", "main", 1), "", false},
		{"stacks = [\"gatetest\"]\n", "0.5.1", true},
		{"stacks = [\"gatetest\"]\n", "0.4.2", false},
		{"stacks = [\"gatetest\"]\n", "", false},
		{"stacks = [\"other\"]\n", "", false},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%q %q", c.config, c.pin), func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, "buenzli.toml"), c.config)
			if c.pin != "" {
				put(t, filepath.Join(root, "PIN"), c.pin)
			}
			p := probe(root, nil)
			p.pinners = pinners
			if got := run(t, detectDocs, p).Missing; got != c.want {
				t.Errorf("docs: config %q pin %q: missing %v, want %v", c.config, c.pin, got, c.want)
			}
			put(t, filepath.Join(root, specPath), "# open spec\n")
			gp := gitProbe(t, root)
			gp.pinners = pinners
			if got := run(t, detectSpecFormat, gp).Missing; got != c.want {
				t.Errorf("spec_format: config %q pin %q: missing %v, want %v", c.config, c.pin, got, c.want)
			}
		})
	}
	if res := run(t, detectDocs, probe(t.TempDir(), nil)); res.Missing {
		t.Fatal("no buenzli.toml: nowhere to record the answer, silent")
	}
	if res := run(t, detectDocs, Probe{Start: t.TempDir()}); res.Missing {
		t.Fatal("no Git root: silent")
	}
}

// gitProbe makes root a Git repository (nothing committed) and returns its probe.
func gitProbe(t *testing.T, root string) Probe {
	t.Helper()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	return probe(root, nil)
}

func TestDocsDetectorVariants(t *testing.T) {
	offer := func(root string) Result {
		t.Helper()
		res := run(t, detectDocs, probe(root, nil))
		if res.Missing && (res.Root != root || res.Vars["format"] != "1") {
			t.Fatalf("root %q vars %+v", res.Root, res.Vars)
		}
		return res
	}
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), cfg05)
	if res := offer(root); !res.Missing || !strings.Contains(res.Vars["offer"], "no docs in the agent-buenzli docs format yet") {
		t.Errorf("no docs: start offer, got %+v", res)
	}
	docsTree(t, root, "own")
	if res := offer(root); !res.Missing || !strings.Contains(res.Vars["offer"], "its own structure") {
		t.Errorf("own structure: migration offer, got %+v", res)
	}
	docsTree(t, root, "close")
	if res := offer(root); !res.Missing || !strings.Contains(res.Vars["offer"], "already follow the agent-buenzli docs format") ||
		!strings.Contains(res.Vars["offer"], "only the answer is missing") {
		t.Errorf("close: narrow offer, got %+v", res)
	}
	put(t, filepath.Join(root, "buenzli.toml"), cfg05+"\n[docs]\nchoice = \"own\"\n")
	if res := offer(root); !res.Missing || !strings.Contains(res.Vars["offer"], "without a format version") ||
		!strings.Contains(res.Vars["offer"], "version 1: decision record numbers") {
		t.Errorf("choice without format (older): bump offer, got %+v", res)
	}
	for _, rec := range []string{"choice = \"own\"\nformat = 1\n", "choice = \"playbook\"\nformat = 1\n", "choice = \"own\"\nformat = 7\n"} {
		t.Run(fmt.Sprintf("%q", rec), func(t *testing.T) {
			put(t, filepath.Join(root, "buenzli.toml"), cfg05+"\n[docs]\n"+rec)
			if res := offer(root); res.Missing {
				t.Errorf("recorded %q: silent, got %+v", rec, res)
			}
		})
	}
	if got := bumpText("docs", 1, 3, map[int]string{2: "two", 3: "three"}); !strings.Contains(got, "version 1;") ||
		!strings.Contains(got, "version 2: two; version 3: three") {
		t.Errorf("bump text %q", got)
	}
}

func TestAgentFile(t *testing.T) {
	cases := []struct {
		name, file string
		want       bool
	}{
		{"no file", "", true},
		{"CLAUDE.md", "CLAUDE.md", false},
		{"CLAUDE.md in .claude", ".claude/CLAUDE.md", false},
		{"AGENTS.md", "AGENTS.md", false},
		{"AGENTS.md in .claude", ".claude/AGENTS.md", false},
		{"the Codex override", "AGENTS.override.md", false},
		{"a personal file only", "CLAUDE.local.md", true},
		{"a file of a subfolder only", "docs/CLAUDE.md", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			if c.file != "" {
				put(t, filepath.Join(root, filepath.FromSlash(c.file)), "# Demo\n")
			}
			if got := run(t, detectAgentFile, probe(root, nil)); got.Missing != c.want || got.Root != root {
				t.Errorf("detectAgentFile with %q = missing %v, root %q, want %v, %q", c.file, got.Missing, got.Root, c.want, root)
			}
		})
	}
	t.Run("a dangling symlink counts as present", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Symlink(filepath.Join(root, "gone.md"), filepath.Join(root, "CLAUDE.md")); err != nil {
			t.Skip("no symlinks here")
		}
		if run(t, detectAgentFile, probe(root, nil)).Missing {
			t.Error("detectAgentFile with a dangling CLAUDE.md = missing, want present")
		}
	})
	t.Run("a linked worktree is not asked", func(t *testing.T) {
		root := t.TempDir()
		dir := t.TempDir()
		put(t, filepath.Join(dir, "commondir"), "../..\n")
		put(t, filepath.Join(root, ".git"), "gitdir: "+dir+"\n")
		if run(t, detectAgentFile, probe(root, nil)).Missing {
			t.Error("detectAgentFile in a linked worktree = missing, want silent")
		}
	})
	t.Run("no Git root", func(t *testing.T) {
		if run(t, detectAgentFile, Probe{Start: t.TempDir()}).Missing {
			t.Error("detectAgentFile without a Git root = missing, want silent")
		}
	})
}

func TestSpecFormatHistoryOnly(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), cfg05)
	put(t, filepath.Join(root, "docs", "specs", "old.md"), "> **Status (2026-01-01):** history — shipped in abc1234\n\n# Old\n")
	put(t, filepath.Join(root, "docs", "specs", "gone.md"), "\xef\xbb\xbf> **Status (2026-01-01):** history — superseded by docs/specs/old.md\r\n")
	put(t, filepath.Join(root, "docs", "notes.md"), "# not a spec\n")
	p := gitProbe(t, root)
	if res := run(t, detectSpecFormat, p); res.Missing {
		t.Fatalf("only history specs: silent, got %+v", res)
	}
	put(t, filepath.Join(root, "docs", "specs", "new.md"), "# New, no status line\n")
	res := run(t, detectSpecFormat, p)
	if !res.Missing || res.Root != root || res.Vars["format"] != "1" || !strings.Contains(res.Vars["offer"], "spec-upgrade skill") {
		t.Fatalf("an untracked spec without status: offered, got %+v", res)
	}
	put(t, filepath.Join(root, "docs", "specs", "new.md"), "> **Status (2026-01-01):** current — parked\n")
	if !run(t, detectSpecFormat, p).Missing {
		t.Fatal("a current spec with an unknown state: offered")
	}
	put(t, filepath.Join(root, "buenzli.toml"), cfg05+"\n[spec]\nchoice = \"own\"\nformat = 1\n")
	if run(t, detectSpecFormat, p).Missing {
		t.Fatal("answer recorded for the current format: silent")
	}
	put(t, filepath.Join(root, "buenzli.toml"), cfg05+"\n[spec]\nchoice = \"own\"\n")
	if res := run(t, detectSpecFormat, p); !res.Missing || !strings.Contains(res.Vars["offer"], "without a format version") {
		t.Fatalf("choice without format: bump offer, got %+v", res)
	}
	put(t, filepath.Join(root, "buenzli.toml"), cfg05+"\n[spec]\nspecs = [\"design/*.md\"]\n")
	if run(t, detectSpecFormat, p).Missing {
		t.Fatal("custom globs match no open spec: silent")
	}
	if err := os.Remove(filepath.Join(root, "docs", "specs", "new.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "outside.md"), filepath.Join(root, "docs", "specs", "link.md")); err == nil {
		put(t, filepath.Join(root, "buenzli.toml"), cfg05)
		if run(t, detectSpecFormat, p).Missing {
			t.Fatal("a symlinked spec is not read")
		}
	}
}

func TestDocsInvalidChoiceErrors(t *testing.T) {
	for _, table := range []string{"docs", "spec"} {
		t.Run(table, func(t *testing.T) {
			for _, bad := range []string{"choice = \"mine\"\n", "format = 0\n", "format = \"1\"\n", "choice = \"own\"\nformat = -1\n"} {
				t.Run(fmt.Sprintf("%q", bad), func(t *testing.T) {
					root := t.TempDir()
					put(t, filepath.Join(root, "buenzli.toml"), cfg05+"\n["+table+"]\n"+bad)
					put(t, filepath.Join(root, specPath), "# open\n")
					p := gitProbe(t, root)
					for name, d := range map[string]Detector{"docs": detectDocs, "spec_format": detectSpecFormat} {
						t.Run(name, func(t *testing.T) {
							res, err := d(context.Background(), p)
							if err == nil || res.Missing {
								t.Errorf("%s with [%s] %q: got %+v, %v, want an error (item skipped)", name, table, bad, res, err)
							}
						})
					}
				})
			}
		})
	}
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), "ref = \"v0.4.0\"\nstacks = []\n[docs]\nchoice = \"mine\"\n")
	if res, err := detectDocs(context.Background(), probe(root, nil)); err != nil || res.Missing {
		t.Fatalf("a 0.4 pin is silent before the answer is read: %+v, %v", res, err)
	}
}

// TestDocsSetupItemFailsOpen: through the hook, an invalid [docs] choice skips the item with one
// log line and the other items still answer.
func TestDocsSetupItemFailsOpen(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), cfg05+"\n[docs]\nchoice = \"mine\"\n")
	items := []item{
		{ID: "core.config", Stack: "core", Detect: "core.config", Scope: "project", Message: "m"},
		{ID: "core.docs", Stack: "core", Detect: "core.docs", Scope: "project", Message: "{offer}", Requires: []string{"core.config"}},
	}
	got := Options{}.evaluate(context.Background(), hooklog.Logger{}, event(root), env(nil, ""), items)
	if got[0].status != stPresent || got[1].status != stSkipped {
		t.Fatalf("statuses %q %q, want present and skipped", got[0].status, got[1].status)
	}
}

func TestDocsDetectorWithinDeadlineOverCaps(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), cfg05)
	big := strings.Repeat("x", MaxFileBytes+10)
	for i := 0; i < MaxFiles+50; i++ {
		put(t, filepath.Join(root, "docs", "many", "doc"+strconv.Itoa(i)+".md"), "# doc\n")
		put(t, filepath.Join(root, "docs", "specs", "s"+strconv.Itoa(i)+".md"), "> **Status (2026-01-01):** history — shipped in abc\n")
	}
	put(t, filepath.Join(root, "docs", "huge.md"), big)
	put(t, filepath.Join(root, "docs", "specs", "zz-open.md"), "# open, beyond the cap\n")
	p := gitProbe(t, root)
	start := time.Now()
	res := run(t, detectDocs, p)
	if !res.Missing || !strings.Contains(res.Vars["offer"], "own structure") {
		t.Errorf("a large docs tree still answers: %+v", res)
	}
	if res := run(t, detectSpecFormat, p); res.Missing {
		t.Errorf("the open spec lies beyond MaxFiles specs: not read, never a guess: %+v", res)
	}
	if elapsed := time.Since(start); elapsed > DefaultDeadline {
		t.Errorf("detectors took %v, over the shared deadline %v", elapsed, DefaultDeadline)
	}
}

// coreItems is one item per core detector, as core/stack.toml declares them (no requires).
func coreItems() []item {
	var out []item
	for _, d := range []string{"core.superpowers", "core.rtk", "core.team_settings", "core.rule_header", "core.rules_ref",
		"core.rules_refresh", "core.rules", "core.ci_command", "core.spec_gate", "core.config", "core.docs", "core.spec_format"} {
		out = append(out, item{ID: d, Stack: "core", Detect: d, Scope: "project", Message: "m {offer}"})
	}
	return out
}

// TestSetupReadsConfigOnce: a full run with every core item reads each root's buenzli.toml once,
// through the one seam, and hands the parse to every detector of that root.
func TestSetupReadsConfigOnce(t *testing.T) {
	var mu sync.Mutex
	reads := map[string]int{}
	o := Options{readFile: func(path string) ([]byte, error) {
		if filepath.Base(path) == configName {
			mu.Lock()
			reads[filepath.Dir(path)]++
			mu.Unlock()
		}
		return readConfigFile(path)
	}}
	root := t.TempDir()
	sub := filepath.Join(root, "backend")
	put(t, filepath.Join(root, "buenzli.toml"), cfg05+"\n[spec]\nspecs = [\"docs/specs/*.md\"]\n")
	put(t, filepath.Join(sub, "buenzli.toml"), cfg05)
	put(t, filepath.Join(root, "docs", "specs", "a.md"), "# open\n")
	gitProbe(t, root)
	e := env(nil, "")
	e.Stacks = []string{"elixir"}
	e.StackRoots = map[string]string{"elixir": sub}
	o.evaluate(context.Background(), hooklog.Logger{}, event(root), e, coreItems())
	for _, r := range []string{root, sub} {
		if reads[r] != 1 {
			t.Errorf("%s: buenzli.toml read %d times, want 1 (all reads: %v)", r, reads[r], reads)
		}
	}
}

// TestSetupFormatWithoutChoiceFailsOpen: `format` without `choice` (a config error for fetch-rules)
// skips the offer item with one log line; the run goes on.
func TestSetupFormatWithoutChoiceFailsOpen(t *testing.T) {
	for _, table := range []string{"docs", "spec"} {
		path := logTo(t)
		root := t.TempDir()
		put(t, filepath.Join(root, "buenzli.toml"), cfg05+"\n["+table+"]\nformat = 1\n")
		put(t, filepath.Join(root, specPath), "# open\n")
		gitProbe(t, root)
		id := map[string]string{"docs": "core.docs", "spec": "core.spec_format"}[table]
		items := []item{
			{ID: "core.config", Stack: "core", Detect: "core.config", Scope: "project", Message: "m"},
			{ID: id, Stack: "core", Detect: id, Scope: "project", Message: "{offer}", Requires: []string{"core.config"}},
		}
		got := Options{}.evaluate(context.Background(), hooklog.Logger{}, event(root), env(nil, ""), items)
		if got[0].status != stPresent || got[1].status != stSkipped {
			t.Fatalf("[%s]: statuses %q %q, want present and skipped", table, got[0].status, got[1].status)
		}
		if n := strings.Count(readLog(t, path), `"item":"`+id+`"`); n != 1 {
			t.Errorf("[%s]: %d log lines for %s, want 1: %s", table, n, id, readLog(t, path))
		}
	}
}

// TestSpecGateFormatWithoutChoiceSkipped: `[spec] format` without `choice` skips core.spec_gate
// too, with one log line (it reads the [spec] globs from the same table; N1), while a tracked spec
// and no pre-commit hook would offer it otherwise.
func TestSpecGateFormatWithoutChoiceSkipped(t *testing.T) {
	path := logTo(t)
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), cfg05+"\n[spec]\nformat = 1\n")
	put(t, filepath.Join(root, specPath), "# open\n")
	gitProbe(t, root)
	it := item{ID: "core.spec_gate", Stack: "core", Detect: "core.spec_gate", Scope: "project", Message: "m"}
	got := Options{}.evaluate(context.Background(), hooklog.Logger{}, event(root), env(nil, ""), []item{it})
	if got[0].status != stSkipped {
		t.Fatalf("status %q, want skipped", got[0].status)
	}
	if n := strings.Count(readLog(t, path), `"item":"core.spec_gate"`); n != 1 {
		t.Errorf("%d log lines for core.spec_gate, want 1: %s", n, readLog(t, path))
	}
	put(t, filepath.Join(root, "buenzli.toml"), cfg05+"\n[spec]\nchoice = \"own\"\nformat = 1\n")
	if got := (Options{}).evaluate(context.Background(), hooklog.Logger{}, event(root), env(nil, ""), []item{it}); got[0].status == stSkipped {
		t.Fatalf("with a choice the gate is detected, not skipped")
	}
}

// TestDocsAndSpecChangesCoverEveryFormat: a format version without an entry is never offered as a
// bump, so every version 1..current needs its line.
func TestDocsAndSpecChangesCoverEveryFormat(t *testing.T) {
	for v := 1; v <= docs.DocsFormat; v++ {
		if strings.TrimSpace(docsChanges[v]) == "" {
			t.Errorf("docsChanges has no entry for format %d", v)
		}
	}
	for v := 1; v <= docs.SpecFormat; v++ {
		if strings.TrimSpace(specChanges[v]) == "" {
			t.Errorf("specChanges has no entry for format %d", v)
		}
	}
}

// TestSpecGateBracedRelPrintsLiterally: a Mix root below the Git root whose folder name holds braces
// gives a command with the braces doubled (Literal), and the rendered text shows the folder
// literally.
func TestSpecGateBracedRelPrintsLiterally(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"back{end}/specs/a.md":   "# s\n",
		"back{end}/buenzli.toml": "[spec]\nspecs = [\"specs/*.md\"]\n",
		"back{end}/mix.exs":      "x\n",
	})
	p := probe(root, nil)
	p.Stacks = []string{"elixir"}
	p.StackRoots = map[string]string{"elixir": filepath.Join(root, "back{end}")}
	res := run(t, detectSpecGate, p)
	want := specGateSub("'back{{end}}'", "'back{{end}}/mix.lock'")
	if !res.Missing || res.Vars["command"] != want {
		t.Fatalf("braced rel: %+v, want command %q", res, want)
	}
	e := evaluated{it: item{Options: model.NewOptions(map[string]any{"vars": []any{"command", "place"}})}, res: res}
	lit := specGateSub("'back{end}'", "'back{end}/mix.lock'")
	if got := expand(hooklog.Logger{}, "{command}", e, "/bin/b", root); got != lit {
		t.Errorf("printed command %q, want %q", got, lit)
	}
}

// globSyntaxRoot is a project root whose name a glob reads as syntax; `*` and `?` are not
// valid in a Windows file name.
func globSyntaxRoot(t *testing.T) string {
	t.Helper()
	name := "app[1]*?"
	if runtime.GOOS == "windows" {
		name = "app[1]"
	}
	root := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

// TestRootWithGlobSyntax: a root holding `[`, `*` or `?` lists its rule files and workflows like any
// other.
func TestRootWithGlobSyntax(t *testing.T) {
	root := globSyntaxRoot(t)
	rules := filepath.Join(root, ".claude", "rules")
	put(t, filepath.Join(rules, "b.md"), "---\npaths:\n  - \"x\"\n---\n<!-- GENERATED v2 by mix buenzli.rules_sync; x\n-->\n")
	if !run(t, detectRuleHeader, probe(root, nil)).Missing {
		t.Fatal("the v2 header under a glob-syntax root is read")
	}
	if got := generatedFiles(probe(root, nil), root); len(got) != 1 || got[0].version != 2 {
		t.Fatalf("generatedHeaders = %v", got)
	}
	put(t, filepath.Join(root, ".github", "workflows", "ci.yaml"), "steps:\n      - run: buenzli fetch-rules --check\n")
	if run(t, detectCICommand, probe(root, ciOpts)).Missing {
		t.Fatal("the workflow under a glob-syntax root holds the pattern")
	}
}

// TestHeaderLineAfterCRLFFrontMatter: the generated header after a CRLF front matter is read.
func TestHeaderLineAfterCRLFFrontMatter(t *testing.T) {
	text := "---\r\npaths:\r\n  - \"x\"\r\n---\r\n<!-- GENERATED v2 by mix buenzli.rules_sync; x\r\n-->\r\n"
	if got := headerLine(text); got != "<!-- GENERATED v2 by mix buenzli.rules_sync; x" {
		t.Fatalf("headerLine = %q", got)
	}
	if got := headerLine("---\npaths: x\n<!-- GENERATED v2 by y; z\n"); got != "" {
		t.Fatalf("an opener without a closer: %q", got)
	}
}

func TestHandCopyDetector(t *testing.T) {
	rulesOf := func(root string) string { return filepath.Join(root, ".claude", "rules") }
	hp := func(root string) Probe {
		p := probe(root, nil)
		p.ItemID = "core.hand_copy"
		return p
	}

	t.Run("header-less file with a registered rule line", func(t *testing.T) {
		root := t.TempDir()
		put(t, filepath.Join(rulesOf(root), "android-testing.md"), "# Testing\n\n- **KTTEST-01** x\n")
		res := run(t, detectHandCopy, hp(root))
		if !res.Missing || res.Root != root || res.Vars["files"] != "android-testing.md" {
			t.Fatalf("hand copy: %+v", res)
		}
	})

	t.Run("generated header is not a hand copy", func(t *testing.T) {
		root := t.TempDir()
		put(t, filepath.Join(rulesOf(root), "android-testing.md"), "<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n- **KTTEST-01** x\n")
		put(t, filepath.Join(rulesOf(root), "core-input.md"), "---\npaths:\n  - \"x\"\n---\n<!-- GENERATED v7 by mix buenzli.rules_sync; x\n-->\n- **INPUT-01** x\n")
		if res := run(t, detectHandCopy, hp(root)); res.Missing {
			t.Fatalf("generated files (any version): %+v", res)
		}
	})

	t.Run("an older generator's unversioned header is not a hand copy", func(t *testing.T) {
		root := t.TempDir()
		put(t, filepath.Join(rulesOf(root), "ecto.md"), "---\npaths:\n  - \"lib/**\"\n---\n<!-- GENERATED by `mix demo.rules`; fixture\n-->\n- **ECTO-01** x\n")
		if res := run(t, detectHandCopy, hp(root)); res.Missing {
			t.Fatalf("older generator's output: %+v", res)
		}
		if scan := HandCopies(root); len(scan.Files) != 0 {
			t.Fatalf("HandCopies: %+v", scan.Files)
		}
	})

	t.Run("prose citing an id is not a hand copy", func(t *testing.T) {
		root := t.TempDir()
		put(t, filepath.Join(rulesOf(root), "own.md"), "# ours\nsee ECTO-11 and (SEC-01)\n")
		if res := run(t, detectHandCopy, hp(root)); res.Missing {
			t.Fatalf("prose: %+v", res)
		}
	})

	t.Run("unregistered prefix is an own rule", func(t *testing.T) {
		root := t.TempDir()
		put(t, filepath.Join(rulesOf(root), "own.md"), "- **APP-01** x\n")
		if res := run(t, detectHandCopy, hp(root)); res.Missing {
			t.Fatalf("own rule: %+v", res)
		}
	})

	t.Run("at most MaxFiles files are read", func(t *testing.T) {
		root := t.TempDir()
		for i := 0; i <= MaxFiles; i++ {
			text := "# own\n"
			if i == MaxFiles {
				text = "- **SEC-01** x\n" // the 201st file in name order: never read
			}
			put(t, filepath.Join(rulesOf(root), "r"+strconv.Itoa(1000+i)+".md"), text)
		}
		var reads int
		scan := scanHandCopies(root, func(path string, limit int64) ([]byte, error) {
			reads++
			return fileio.Read(path, limit)
		})
		if !scan.Truncated || len(scan.Files) != 0 {
			t.Fatalf("got Truncated %v and %d hand copies, want true and 0", scan.Truncated, len(scan.Files))
		}
		log := logTo(t)
		res, err := detectHandCopy(context.Background(), hp(root))
		if err != nil || res.Missing {
			t.Fatalf("over the cap: %+v %v", res, err)
		}
		if reads > MaxFiles {
			t.Fatalf("read %d files, cap %d", reads, MaxFiles)
		}
		if !strings.Contains(readLog(t, log), "more than 200 rule files") {
			t.Fatalf("the cap is logged: %q", readLog(t, log))
		}
	})

	t.Run("unreadable file is skipped with one log line", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs POSIX permissions and a non-root user")
		}
		root := t.TempDir()
		bad := filepath.Join(rulesOf(root), "a.md")
		put(t, bad, "- **SEC-01** x\n")
		if err := os.Chmod(bad, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(bad, 0o644) })
		put(t, filepath.Join(rulesOf(root), "b.md"), "- **TEST-01** x\n")
		log := logTo(t)
		res := run(t, detectHandCopy, hp(root))
		if !res.Missing || res.Vars["files"] != "b.md" {
			t.Fatalf("the readable file still counts: %+v", res)
		}
		text := readLog(t, log)
		if n := strings.Count(text, "\n"); n != 1 || !strings.Contains(text, `"skipped"`) || !strings.Contains(text, "a.md") {
			t.Fatalf("one skip line naming the file, got %d: %q", n, text)
		}
	})

	t.Run("file over MaxFileBytes is skipped with one log line", func(t *testing.T) {
		root := t.TempDir()
		big := "- **SEC-01** x\n" + strings.Repeat("y", MaxFileBytes)
		put(t, filepath.Join(rulesOf(root), "big.md"), big)
		log := logTo(t)
		if res := run(t, detectHandCopy, hp(root)); res.Missing {
			t.Fatalf("over the cap: %+v", res)
		}
		text := readLog(t, log)
		if n := strings.Count(text, "\n"); n != 1 || !strings.Contains(text, `"skipped"`) || !strings.Contains(text, "big.md") {
			t.Fatalf("one skip line naming the file, got %d: %q", n, text)
		}
	})

	t.Run("file over MaxFileBytes with a generated header is no hand copy and no log line", func(t *testing.T) {
		root := t.TempDir()
		big := "<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n- **SEC-01** x\n" + strings.Repeat("y", MaxFileBytes)
		put(t, filepath.Join(rulesOf(root), "big.md"), big)
		log := logTo(t)
		if res := run(t, detectHandCopy, hp(root)); res.Missing {
			t.Fatalf("generated: %+v", res)
		}
		if text := readLog(t, log); text != "" {
			t.Fatalf("a generated file is not skipped as unreadable: %q", text)
		}
		if scan := HandCopies(root); len(scan.Files) != 0 {
			t.Fatalf("HandCopies lists it: %+v", scan.Files)
		}
	})

	t.Run("HandCopies keeps the bytes and the errors", func(t *testing.T) {
		root := t.TempDir()
		put(t, filepath.Join(rulesOf(root), "a.md"), "- **SEC-01** x\n")
		put(t, filepath.Join(rulesOf(root), "big.md"), "- **SEC-01** x\n"+strings.Repeat("y", MaxFileBytes))
		scan := HandCopies(root)
		if len(scan.Files) != 2 || string(scan.Files[0].Data) != "- **SEC-01** x\n" || scan.Files[1].Err == nil || scan.Files[1].Data != nil || scan.DirErr != nil || scan.Truncated {
			t.Fatalf("scan %+v", scan)
		}
	})

	t.Run("a symlinked rules folder is followed", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks need privileges on Windows")
		}
		root := t.TempDir()
		dir := filepath.Join(t.TempDir(), "rules")
		put(t, filepath.Join(dir, "a.md"), "- **SEC-01** x\n")
		if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dir, rulesOf(root)); err != nil {
			t.Fatal(err)
		}
		if res := run(t, detectHandCopy, hp(root)); !res.Missing || res.Vars["files"] != "a.md" {
			t.Fatalf("the folder link is followed like the other rule-folder readers: %+v", res)
		}
	})

	t.Run("a hand copy in a subfolder is found by its path under the rules folder", func(t *testing.T) {
		// Claude Code reads .claude/rules recursively (code.claude.com/docs/en/memory, read 2026-12-10)
		root := t.TempDir()
		put(t, filepath.Join(rulesOf(root), "playbook", "ecto.md"), "- **ECTO-01** x\n")
		put(t, filepath.Join(rulesOf(root), "own", "notes.md"), "see ECTO-01\n")
		res := run(t, detectHandCopy, hp(root))
		if !res.Missing || res.Vars["files"] != "playbook/ecto.md" {
			t.Fatalf("subfolder hand copy: %+v", res)
		}
	})

	t.Run("a symlinked subfolder is not walked", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks need privileges on Windows")
		}
		root := t.TempDir()
		dir := filepath.Join(t.TempDir(), "shared")
		put(t, filepath.Join(dir, "a.md"), "- **SEC-01** x\n")
		if err := os.MkdirAll(rulesOf(root), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dir, filepath.Join(rulesOf(root), "shared")); err != nil {
			t.Fatal(err)
		}
		if res := run(t, detectHandCopy, hp(root)); res.Missing {
			t.Fatalf("a linked folder is not read, like a linked file: %+v", res)
		}
	})

	t.Run("the file cap counts subfolders too", func(t *testing.T) {
		root := t.TempDir()
		for i := 0; i <= MaxFiles; i++ {
			put(t, filepath.Join(rulesOf(root), "sub", fmt.Sprintf("f%04d.md", i)), "- **SEC-01** x\n")
		}
		if scan := HandCopies(root); !scan.Truncated || len(scan.Files) != MaxFiles {
			t.Fatalf("cap: truncated %v, %d files", scan.Truncated, len(scan.Files))
		}
	})

	t.Run("symlink is not read", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks need privileges on Windows")
		}
		root := t.TempDir()
		target := filepath.Join(t.TempDir(), "elsewhere.md")
		put(t, target, "- **SEC-01** x\n")
		if err := os.MkdirAll(rulesOf(root), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(rulesOf(root), "link.md")); err != nil {
			t.Fatal(err)
		}
		if res := run(t, detectHandCopy, hp(root)); res.Missing {
			t.Fatalf("symlink: %+v", res)
		}
	})

	t.Run("names sorted, at most five", func(t *testing.T) {
		root := t.TempDir()
		for _, n := range []string{"g", "b", "a", "f", "c", "e", "d"} {
			put(t, filepath.Join(rulesOf(root), n+".md"), "- **SEC-01** x\n")
		}
		put(t, filepath.Join(rulesOf(root), "own.md"), "# ours\n")
		res := run(t, detectHandCopy, hp(root))
		if want := "a.md, b.md, c.md, d.md, e.md and 2 more"; res.Vars["files"] != want {
			t.Fatalf("files %q, want %q", res.Vars["files"], want)
		}
	})

	t.Run("braces in a name stay literal", func(t *testing.T) {
		root := t.TempDir()
		put(t, filepath.Join(rulesOf(root), "{root}.md"), "- **SEC-01** x\n")
		if res := run(t, detectHandCopy, hp(root)); res.Vars["files"] != "{{root}}.md" {
			t.Fatalf("files %q", res.Vars["files"])
		}
	})

	t.Run("declined root is not listed", func(t *testing.T) {
		p, top, backend := twoRoots(t, "- **SEC-01** x\n")
		p.ItemID = "core.hand_copy"
		if res := run(t, detectHandCopy, p); !res.Missing || res.Root != top {
			t.Fatalf("nothing declined: %+v", res)
		}
		p.Declined = declineOnly(top)
		if res := run(t, detectHandCopy, p); !res.Missing || res.Root != backend {
			t.Fatalf("Git root declined: %+v", res)
		}
		put(t, filepath.Join(backend, ".claude", "rules", "a.md"), "# own\n")
		if res := run(t, detectHandCopy, p); !res.Missing || res.Root != top {
			t.Fatalf("only the declined root holds a copy: its finding, which the handler marks declined: %+v", res)
		}
	})

	t.Run("no rules folder", func(t *testing.T) {
		root := t.TempDir()
		log := logTo(t)
		if res := run(t, detectHandCopy, hp(root)); res.Missing {
			t.Fatalf("no folder: %+v", res)
		}
		if text := readLog(t, log); text != "" {
			t.Fatalf("a missing folder is no error: %q", text)
		}
	})

	// A managed root (buenzli.toml and a generated rule file) has answered: what is left there
	// header-less (an edited item kept as an own rule, a kept retired line) is deliberate.
	t.Run("a managed root is not offered", func(t *testing.T) {
		gen := "<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n- **KTTEST-01** x\n"
		kept := "# ours\n\n- **KTTEST-02** our own text\n"
		root := t.TempDir()
		put(t, filepath.Join(root, "buenzli.toml"), "stacks = [\"android\"]\n")
		put(t, filepath.Join(rulesOf(root), "android-testing.md"), gen)
		put(t, filepath.Join(rulesOf(root), "project-android-testing.md"), kept)
		if res := run(t, detectHandCopy, hp(root)); res.Missing {
			t.Fatalf("managed root: %+v", res)
		}
		noToml := t.TempDir()
		put(t, filepath.Join(rulesOf(noToml), "android-testing.md"), gen)
		put(t, filepath.Join(rulesOf(noToml), "project-android-testing.md"), kept)
		if res := run(t, detectHandCopy, hp(noToml)); !res.Missing {
			t.Fatalf("a generated file without buenzli.toml is no managed root: %+v", res)
		}
		noGen := t.TempDir()
		put(t, filepath.Join(noGen, "buenzli.toml"), "stacks = [\"android\"]\n")
		put(t, filepath.Join(rulesOf(noGen), "project-android-testing.md"), kept)
		if res := run(t, detectHandCopy, hp(noGen)); !res.Missing {
			t.Fatalf("buenzli.toml without a generated file is no managed root: %+v", res)
		}
	})
}

// TestLoadConfigInvalidUTF8: a buenzli.toml that is not UTF-8 exists, is not ok and is an error.
// The (%T) detail is replaced by a kind name in a later change.
func TestLoadConfigInvalidUTF8(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, configName), "\xff")
	st, err := loadConfig(readConfigFile, root)
	if err == nil || err.Error() != "buenzli.toml: cannot be read (decode)" || !st.exists || st.ok {
		t.Errorf("%+v %v", st, err)
	}
}

// TestLoadConfigKeepsKind: the unreadable-config error carries its real kind, so the setup log
// says decode for invalid UTF-8, not other.
func TestLoadConfigKeepsKind(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, configName), "\xff")
	_, err := loadConfig(readConfigFile, root)
	if got := errkind.Of(err); got != errkind.Decode {
		t.Errorf("kind %q, want decode (%v)", got, err)
	}
}

// TestAFileWhereAFolderGoesIsLogged runs on every OS: a file where .claude/rules or
// .github/workflows goes is logged as unreadable, as Linux answers (ENOTDIR), never taken for a
// missing folder (Windows says ERROR_PATH_NOT_FOUND, which Go counts as not-exist).
func TestAFileWhereAFolderGoesIsLogged(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, ".claude", "rules"), "not a folder")
	put(t, filepath.Join(root, ".github", "workflows"), "not a folder")
	log := logTo(t)
	if got := generatedFiles(probe(root, nil), root); len(got) != 0 {
		t.Errorf("generatedFiles(%q) = %v, want none", root, got)
	}
	if !strings.Contains(readLog(t, log), "rules") {
		t.Errorf("generatedFiles(%q) with a file as .claude/rules logged %q, want a skipped line", root, readLog(t, log))
	}
	if scan := scanHandCopies(root, fileio.Read); scan.DirErr == nil {
		t.Errorf("scanHandCopies(%q) with a file as .claude/rules: DirErr nil, want the error", root)
	}
	log = logTo(t)
	if res := run(t, detectCICommand, probe(root, ciOpts)); res.Missing {
		t.Errorf("detectCICommand(%q) with a file as .github/workflows = %+v, want not missing", root, res)
	}
	if !strings.Contains(readLog(t, log), "workflows") {
		t.Errorf("detectCICommand(%q) with a file as .github/workflows logged %q, want a skipped line", root, readLog(t, log))
	}
}

// TestSpecGateCommandQuotesForShOnCodexWindows: the pre-commit hook runs under sh whatever the
// agent's shell is, so the words of {command} are POSIX-quoted even on Codex for Windows (where
// the agent's own shell, PowerShell, still quotes {hook} and the printed binary command).
func TestSpecGateCommandQuotesForShOnCodexWindows(t *testing.T) {
	for _, tc := range []struct{ dir, want string }{
		{"it's", `'it'\''s'`},
		{"it\u2019s", "'it\u2019s'"},
		{"plain dir", "'plain dir'"},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			root := gitRepo(t, map[string]string{
				tc.dir + "/specs/a.md":   "# s\n",
				tc.dir + "/buenzli.toml": "[spec]\nspecs = [\"specs/*.md\"]\n",
				tc.dir + "/mix.exs":      "x\n",
			})
			p := probe(root, nil)
			p.Harness = model.Codex
			p.goos = "windows"
			p.Stacks = []string{"elixir"}
			p.StackRoots = map[string]string{"elixir": filepath.Join(root, tc.dir)}
			res := run(t, detectSpecGate, p)
			lock := tc.want[:len(tc.want)-1] + `/mix.lock'`
			want := Literal(specGateSub(tc.want, lock))
			if !res.Missing || res.Vars["command"] != want {
				t.Fatalf("detectSpecGate(codex, windows, %q) command = %q, want %q", tc.dir, res.Vars["command"], want)
			}
		})
	}
}

func TestPosixQuote(t *testing.T) {
	for in, want := range map[string]string{
		"a b":       `'a b'`,
		"it's":      `'it'\''s'`,
		"it\u2019s": "'it\u2019s'",
		`C:\x\y`:    `'C:\x\y'`,
		"":          `''`,
	} {
		if got := posixQuote(in); got != want {
			t.Errorf("posixQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShellCommandKeepsPowerShellOnCodexWindows(t *testing.T) {
	sh := newShell("windows", model.Codex)
	got := sh.command("", `C:\it's\buenzli.exe`)
	if want := `& 'C:\it''s\buenzli.exe'`; got != want {
		t.Errorf("command(codex, windows) = %q, want %q", got, want)
	}
	if got, want := sh.quote("it\u2019s"), "'it\u2019\u2019s'"; got != want {
		t.Errorf("quote(codex, windows, %q) = %q, want %q", "it\u2019s", got, want)
	}
}

func TestRulesItemIgnored(t *testing.T) {
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_SYSTEM": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1"} {
		t.Setenv(k, v)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	put(t, filepath.Join(root, ".gitignore"), ".claude/*\n!.claude/settings.json\n")
	put(t, filepath.Join(root, "buenzli.toml"), "stacks = [\"go\"]\n")
	rules := filepath.Join(root, ".claude", "rules")
	put(t, filepath.Join(rules, "go-a.md"), "<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n")
	put(t, filepath.Join(rules, "glob-table.json"), "{}")
	res := run(t, detectRules, probe(root, nil))
	if !res.Missing {
		t.Fatal("ignored generated rules: missing")
	}
	want := "The generated rules are git-ignored (.claude/rules/glob-table.json), so colleagues do not get them."
	if got := res.Vars["problem"]; got != want {
		t.Errorf("problem = %q, want %q", got, want)
	}
	if got := res.Vars["fix"]; !strings.HasPrefix(got, "Ask the user; on a yes "+fetchrules.UnignoreAdvice) {
		t.Errorf("fix = %q", got)
	}
	put(t, filepath.Join(root, ".gitignore"), "")
	if run(t, detectRules, probe(root, nil)).Missing {
		t.Error("not ignored: silent")
	}
}

// TestSpecFormatOfferNamesTheTable: the offer names the table the project's specs carry.
func TestSpecFormatOfferNamesTheTable(t *testing.T) {
	cases := []struct{ name, config, want string }{
		{"ui", cfg05, "the status line and the flow table of core-spec.md"},
		{"no ui", cfg05 + "\n[spec]\nui = false\n", `the status line and the "Structure and boundaries" table of core-spec.md`},
		{"no ui, answer without a format", cfg05 + "\n[spec]\nchoice = \"own\"\nui = false\n", `(without a UI: the "Structure and boundaries" table or its line)`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, "buenzli.toml"), c.config)
			put(t, filepath.Join(root, "docs", "specs", "new.md"), "# New\n")
			if res := run(t, detectSpecFormat, gitProbe(t, root)); !strings.Contains(res.Vars["offer"], c.want) {
				t.Errorf("detectSpecFormat(%s) offer = %q, want %q", c.name, res.Vars["offer"], c.want)
			}
		})
	}
}

// An Elixir root that is the Git root under another spelling is the Git root: looked at once, one
// config offer, one gate.
func TestProjectRootsSameFolderOnce(t *testing.T) {
	top := gitRepo(t, map[string]string{specPath: "# s\n"})
	other := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(top, other); err != nil {
		t.Skip("no symlinks here:", err)
	}
	p := probe(top, nil)
	p.Stacks, p.StackRoots = []string{"elixir"}, map[string]string{"elixir": other}
	if got := projectRoots(p); len(got) != 1 {
		t.Errorf("projectRoots = %q, want the Git root alone", got)
	}
	if res := run(t, detectConfig, p); res.Missing {
		t.Errorf("detectConfig = %+v, want silent: the Elixir items own the config", res)
	}
	plain := probe(top, nil)
	plain.Stacks, plain.StackRoots = []string{"elixir"}, map[string]string{"elixir": top}
	want := run(t, detectSpecGate, plain).Vars["command"]
	if res := run(t, detectSpecGate, p); !res.Missing || res.Root != top || res.Vars["command"] != want {
		t.Errorf("detectSpecGate = %+v, want missing at %s with command %q", res, top, want)
	}
}

// An Elixir root below the Git root, spelled through a link to the repository, gets the command
// for its subfolder.
func TestSpecGateSubfolderOtherSpelling(t *testing.T) {
	top := gitRepo(t, map[string]string{"backend/" + specPath: "# s\n"})
	other := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(top, other); err != nil {
		t.Skip("no symlinks here:", err)
	}
	p := probe(top, nil)
	p.Stacks, p.StackRoots = []string{"elixir"}, map[string]string{"elixir": filepath.Join(other, "backend")}
	want := specGateSub("'backend'", "'backend/mix.lock'")
	got := run(t, detectSpecGate, p)
	if command := strings.NewReplacer("{{", "{", "}}", "}").Replace(got.Vars["command"]); !got.Missing || command != want {
		t.Errorf("detectSpecGate = %+v, want missing with command %q", got, want)
	}
}

func TestDetectStacks(t *testing.T) {
	const (
		base     = "repo = \"r\"\nref = \"v0.17.0\"\n"
		at07rust = "repo = \"r\"\nref = \"v0.7.0\"\n"
		at07     = "repo = \"r\"\nref = \"v0.16.0\"\n"
		ex       = "stacks = [\"elixir\"]\notp_app = \"demo\"\n"
		plain    = "{buenzli} fetch-rules --root {root}"
		mix      = "mix buenzli.rules_sync in {root}"

		edit    = "Ask the user; on a yes edit the buenzli.toml at {root}, "
		setRef  = "set `ref` to \"v0.17.0\""
		setTag  = "Set the tag of `buenzli_elixir` in mix.exs to \"v0.17.0\" and run `mix deps.update buenzli_elixir`; run `mix buenzli.rules_sync --convert` (it brings a buenzli.toml written before 0.15 to the new form)"
		ifNoRef = " If `fetch-rules` answers that `stacks/<name>/ does not exist`, set `ref` to "
		ifNoTag = " If the Mix task answers `stacks/<name>/ not found in the dependency checkout`, set the tag of `buenzli_elixir` in mix.exs to "
		again   = ", run `mix deps.update buenzli_elixir`, run `mix buenzli.rules_sync --convert` (it brings a buenzli.toml written before 0.15 to the new form) and the Mix task again."
		anyTag  = "the newest release tag (not a -rc one)"
		later   = "The entry in `stacks` comes after that: start a new session then, and the check says how."
	)
	moves := func(pin, names string) string {
		return "The pinned playbook " + pin + " does not have " + names + " yet, so the pin moves first. Run {buenzli} refresh --root {root}: "
	}
	type finding struct{ names, command string } // what problem and fix name
	missing := func(names, command string) finding { return finding{names, command} }
	goPlain := missing(`"go"`, plain)
	goMix := missing(`"go"`, mix)
	// What only a pin brings that may be older than the stack.
	steps := []string{"refresh --root", "set `ref`", "mix deps.update", "does not exist", "not found in", later}
	tests := []struct {
		name    string
		config  string // "" = no buenzli.toml
		stacks  []string
		nested  []string // stacks whose root is a folder below the Git root
		binary  string   // "" = 0.17.0
		lock    string   // the version the lock of elixir pins
		lockErr error
		want    finding  // zero: nothing to say
		first   string   // how the fix begins; "" = with the edit
		has     []string // in the fix; of steps, only these are in it
		logged  bool
		wantErr bool
	}{
		{name: "no config", stacks: []string{"go"}},
		{name: "invalid config", config: "stacks = [\n", stacks: []string{"go"}, wantErr: true},
		{name: "stacks not a list", config: base + "stacks = \"go\"\n", stacks: []string{"go"}, wantErr: true},
		{name: "stacks holds a number", config: base + "stacks = [1]\n", stacks: []string{"go"}, wantErr: true},
		{name: "no stack detected", config: base + "stacks = []\n"},
		{name: "listed", config: base + "stacks = [\"go\"]\n", stacks: []string{"go"}},
		{name: "not listed", config: base + "stacks = []\n", stacks: []string{"go"}, want: goPlain},
		{name: "no stacks key", config: base, stacks: []string{"go"}, want: goPlain},
		{name: "nested module", config: base + "stacks = []\n", stacks: []string{"go"}, nested: []string{"go"}},
		{name: "elixir root is left out", config: base + "stacks = [\"go\"]\n", stacks: []string{"elixir", "go"}},
		{name: "elixir root and an empty list", config: "stacks = []\n", stacks: []string{"elixir"}, want: missing(`"elixir"`, mix)},
		{name: "beside elixir", config: "stacks = [\"elixir\"]\n", stacks: []string{"elixir", "go"}, want: goMix},
		{name: "two missing", config: base + "stacks = []\n", stacks: []string{"go", "rust"}, want: missing(`"go", "rust"`, plain)},

		// go is there since 0.5.0, rust since 0.8.0
		{name: "an older pin that has the stack", config: at07 + "stacks = []\n", stacks: []string{"go"}, want: goPlain},
		{name: "a pin of the release that brought the stack", config: "repo = \"r\"\nref = \"v0.8.0\"\nstacks = []\n", stacks: []string{"rust"}, want: missing(`"rust"`, plain)},
		{name: "a pin before the stack", config: at07rust + "stacks = []\n", stacks: []string{"rust"}, want: missing(`"rust"`, ""),
			first: moves("v0.7.0", `"rust"`), has: []string{"refresh --root", later}},
		{name: "a pin before one of two stacks", config: at07rust + "stacks = []\n", stacks: []string{"go", "rust"}, want: missing(`"go", "rust"`, ""),
			first: moves("v0.7.0", `"rust"`), has: []string{"refresh --root", later}},
		{name: "a pin before the stack, a config that is not valid", config: at07rust, stacks: []string{"rust"}, want: missing(`"rust"`, plain), has: []string{setRef}},
		{name: "a pin before the stack, a pre-release binary", config: at07rust + "stacks = []\n", stacks: []string{"rust"}, binary: "0.17.0-rc.1", want: missing(`"rust"`, plain),
			has: []string{"set `ref` to " + anyTag}},
		{name: "a commit", config: "repo = \"r\"\nref = \"0123456789abcdef0123456789abcdef01234567\"\nstacks = []\n", stacks: []string{"go"}, want: goPlain,
			has: []string{"does not exist", ifNoRef + "\"v0.17.0\" and run it again."}},
		{name: "a commit, a pre-release binary", config: "repo = \"r\"\nref = \"main\"\nstacks = []\n", stacks: []string{"go"}, binary: "0.17.0-rc.1", want: goPlain,
			has: []string{"does not exist", ifNoRef + anyTag + " and run it again."}},
		{name: "no ref", config: "stacks = []\n", stacks: []string{"go"}, want: goPlain},
		{name: "elixir, an older lock that has the stack", config: ex, stacks: []string{"elixir", "go"}, lock: "v0.16.0", want: goMix},
		{name: "elixir, a lock before the stack", config: ex, stacks: []string{"elixir", "rust"}, lock: "v0.7.0", want: missing(`"rust"`, ""),
			first: moves("v0.7.0", `"rust"`), has: []string{"refresh --root", "20 minutes", later}},
		{name: "elixir, the lock's version counts, not ref", config: at07rust, stacks: []string{"elixir", "rust"}, lock: "v0.7.0", want: missing(`"elixir", "rust"`, mix),
			has: []string{"mix deps.update", setTag}},
		{name: "elixir itself, a lock that knows only the list", config: "stacks = []\n", stacks: []string{"elixir"}, lock: "v0.14.0", want: missing(`"elixir"`, mix),
			has: []string{"mix deps.update", setTag}},
		{name: "elixir, a lock version that is none", config: ex, stacks: []string{"elixir", "go"}, lock: "main", want: goMix,
			has: []string{"not found in", "mix deps.update", ifNoTag + "\"v0.17.0\"" + again}},
		{name: "elixir, a lock that cannot be read", config: ex, stacks: []string{"elixir", "go"}, lockErr: errors.New("unreadable"), want: goMix, logged: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logTo(t)
			root := refreshtest.Fixture(t)
			if tt.config != "" {
				commitFile(t, root, configName, tt.config)
			}
			if tt.lock != "" {
				commitFile(t, root, "pin.txt", tt.lock)
			}
			p := probe(root, nil)
			p.binary = cmp.Or(tt.binary, "0.17.0")
			p.pinners = map[string]Pinner{"elixir": fakePinner{func(string) (string, error) { return tt.lock, tt.lockErr }}}
			p.since = map[string]string{"go": "0.5.0", "rust": "0.8.0"}
			p.Stacks = tt.stacks
			p.StackRoots = map[string]string{}
			for _, name := range tt.stacks {
				p.StackRoots[name] = root
				if slices.Contains(tt.nested, name) {
					p.StackRoots[name] = filepath.Join(root, "svc")
					if err := os.Mkdir(p.StackRoots[name], 0o755); err != nil {
						t.Fatal(err)
					}
				}
			}
			got, err := detectStacks(t.Context(), p)
			if (err != nil) != tt.wantErr {
				t.Fatalf("detectStacks() error = %v, want error %v", err, tt.wantErr)
			}
			wantRoot := root
			if tt.wantErr {
				wantRoot = ""
			}
			if got.Root != wantRoot || got.Missing != (tt.want != finding{}) {
				t.Fatalf("detectStacks() = %+v, want root %q, missing %v", got, wantRoot, tt.want != finding{})
			}
			if data := readLog(t, log); (data != "") != tt.logged {
				t.Errorf("log = %q, want a line %v", data, tt.logged)
			}
			if !got.Missing {
				return
			}
			if p := got.Vars["problem"]; !strings.Contains(p, "("+tt.want.names+")") {
				t.Errorf("problem = %q, want the stacks %s", p, tt.want.names)
			}
			// An empty list switches the hooks off too: said, and an earlier no to the item does not cover it.
			off := strings.Contains(tt.config, "stacks = []")
			if p := got.Vars["problem"]; strings.Contains(p, "switches off any hooks") != off || (got.DeclineAs == "core.stacks_off") != off {
				t.Errorf("problem = %q, DeclineAs = %q, want the hooks named %v", p, got.DeclineAs, off)
			}
			fix := got.Vars["fix"]
			if tt.want.command != "" && !strings.Contains(fix, "Then run "+tt.want.command+" and propose the commit.") {
				t.Errorf("fix = %q, want the run of %s", fix, tt.want.command)
			}
			if first := cmp.Or(tt.first, edit); !strings.HasPrefix(fix, first) {
				t.Errorf("fix = %q, want it to begin %q", fix, first)
			}
			for _, s := range tt.has {
				if !strings.Contains(fix, s) {
					t.Errorf("fix = %q, want %q in it", fix, s)
				}
			}
			for _, s := range steps {
				if strings.Contains(fix, s) && !slices.ContainsFunc(tt.has, func(h string) bool { return strings.Contains(h, s) }) {
					t.Errorf("fix = %q, want no %q", fix, s)
				}
			}
		})
	}
}

// Without a Git root there is no config to look at: a buenzli.toml of the working folder stays unread.
func TestDetectStacksNoGitRoot(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, configName), "stacks = [\n")
	t.Chdir(dir)
	p := probe("", nil)
	p.Stacks = []string{"go"}
	p.StackRoots = map[string]string{"go": dir}
	got, err := detectStacks(t.Context(), p)
	if err != nil || !reflect.DeepEqual(got, Result{}) {
		t.Errorf("detectStacks() = %+v, %v, want an empty result and no error", got, err)
	}
}

// TestSetupDeepConfigFailsOpen: a buenzli.toml with a key of 33 parts is not decoded; its item is
// skipped with one log line and the others still answer.
func TestSetupDeepConfigFailsOpen(t *testing.T) {
	path := logTo(t)
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), strings.Repeat("a.", 32)+"a = 1\n")
	items := []item{
		{ID: "core.rules", Stack: "core", Detect: "core.rules", Scope: "project", Message: "m"},
		{ID: "core.rule_header", Stack: "core", Detect: "core.rule_header", Scope: "project", Message: "m"},
	}
	got := Options{}.evaluate(t.Context(), hooklog.Logger{}, event(root), env(nil, ""), items)
	if got[0].status != stSkipped || got[1].status != stPresent {
		t.Errorf("statuses %q %q, want skipped and present", got[0].status, got[1].status)
	}
	if text := readLog(t, path); strings.Count(text, "\n") != 1 || !strings.Contains(text, `"error":"refused"`) {
		t.Errorf("log = %q, want one line with the refusal", text)
	}
}

// core.stacks and the item on the pin speak of one refresh in the same words, but for what a no means.
func TestStacksRefreshFollowsThePinItem(t *testing.T) {
	tests := []struct {
		name, pin, extra string
		item             Detector
		onNo, stacksNo   string
	}{
		{"auto", "v0.16.0", autoOn, detectRulesRefresh, "", ""},
		{"asking", "v0.16.0", "", detectRulesRefresh, " On a no run this item's decline command: a no holds for v0.17.", " On a no change nothing for this item."},
		{"outside the range", "v0.15.1", "", detectRulesRef, "", ""},
		{"outside the range, auto", "v0.15.1", autoOn, detectRulesRef, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, tt.pin, tt.extra)
			said, ok := strings.CutSuffix(run(t, tt.item, p).Vars["fix"], tt.onNo)
			if !ok || !strings.Contains(said, "{buenzli} refresh --root {root}") {
				t.Fatalf("fix of the pin = %q, want the command and the end %q", said, tt.onNo)
			}
			want := pinFirstOf(tt.pin) + said + tt.stacksNo + " If an item on this pin is in this session too, it is the same move: do it once for both. " +
				"The entry in `stacks` comes after that: start a new session then, and the check says how."
			if got := youngerStackFix(t, p, root); got != want {
				t.Errorf("detectStacks fix = %q, want %q", got, want)
			}
		})
	}
}

// fetch-rules refuses a hand-written file at a name it writes, so the item says what to do then.
func TestRulesItemSaysWhatARefusalMeans(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "buenzli.toml"), "stacks = [\"go\"]\n")
	const want = "Run {buenzli} fetch-rules --root {root}. If it refuses hand-written files, it wrote nothing: show the user which files"
	if got := run(t, detectRules, probe(root, nil)).Vars["fix"]; !strings.HasPrefix(got, want) {
		t.Errorf("fix = %q, want it to start with %q", got, want)
	}
}

func TestNames(t *testing.T) {
	if got, want := Names("a{b}\x1b[2J\nc"), "a{{b}} [2J c"; got != want {
		t.Errorf("Names = %q, want %q", got, want)
	}
}

// A hooks folder outside the repository serves other repositories too (a global core.hooksPath), so
// a line in its pre-commit would stop commits there: nothing is offered.
func TestSpecGateOfASharedHooksFolder(t *testing.T) {
	root := gitRepo(t, map[string]string{specPath: "# s\n"})
	refreshtest.Git(t, root, "config", "core.hooksPath", t.TempDir())
	if res := run(t, detectSpecGate, probe(root, nil)); res.Missing {
		t.Errorf("detectSpecGate = %+v with a hooks folder outside the repository, want not missing", res)
	}
	refreshtest.Git(t, root, "config", "core.hooksPath", filepath.Join(root, "githooks"))
	if res := run(t, detectSpecGate, probe(root, nil)); !res.Missing {
		t.Errorf("detectSpecGate = %+v with a hooks folder of the repository, want missing", res)
	}
}

// pre-commit and lefthook write the hook themselves and run what their own file lists, so the gate is
// looked for, and offered, there.
func TestSpecGateOfAHookManager(t *testing.T) {
	for _, tt := range []struct{ name, hook, file, gate string }{
		{"pre-commit", "#!/usr/bin/env bash\n# File generated by pre-commit: https://pre-commit.com\nexec pre-commit hook-impl\n", ".pre-commit-config.yaml",
			"repos:\n- repo: local\n  hooks:\n  - id: spec\n    name: specs\n    entry: buenzli spec-check --staged\n    language: system\n"},
		{"lefthook", "#!/bin/sh\ncall_lefthook run \"pre-commit\" \"$@\"\n", "lefthook.yml",
			"pre-commit:\n  commands:\n    spec:\n      run: buenzli spec-check --staged\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := gitRepo(t, map[string]string{specPath: "# s\n"})
			hook := filepath.Join(root, ".git", "hooks", "pre-commit")
			put(t, hook, tt.hook)
			put(t, filepath.Join(root, tt.file), "# nothing yet\n")
			res := run(t, detectSpecGate, probe(root, nil))
			if place := res.Vars["place"]; !res.Missing || !strings.Contains(place, tt.file) || strings.Contains(place, hook) {
				t.Errorf("detectSpecGate = %+v, want missing with the place %s and not the written hook", res, tt.file)
			}
			put(t, filepath.Join(root, tt.file), tt.gate)
			if res := run(t, detectSpecGate, probe(root, nil)); res.Missing {
				t.Errorf("detectSpecGate = %+v with the gate in %s, want not missing", res, tt.file)
			}
		})
	}
}

// Only files that fetch-rules wrote are generated rules: a private rule file may be ignored.
func TestRulesIgnoredOwnFileIsNoFinding(t *testing.T) {
	root := gitRepo(t, map[string]string{
		".gitignore":                    ".claude/rules/local.md\n",
		configName:                      "repo = \"r\"\nref = \"v0.17.0\"\nstacks = [\"go\"]\n",
		".claude/rules/glob-table.json": "{}\n",
		".claude/rules/go-errors.md":    "<!-- GENERATED v1 by core/scripts/fetch-rules; x -->\n",
	})
	put(t, filepath.Join(root, ".claude", "rules", "local.md"), "# mine\n")
	if res := run(t, detectRules, probe(root, nil)); res.Missing {
		t.Errorf("detectRules = %+v for an ignored file of the user's own, want not missing", res)
	}
}

// `stacks = []` with `core = false` asks for no rules, so none are missing.
func TestRulesOfAConfigWithoutRules(t *testing.T) {
	root := gitRepo(t, map[string]string{configName: "repo = \"r\"\nref = \"v0.17.0\"\nstacks = []\ncore = false\n"})
	if res := run(t, detectRules, probe(root, nil)); res.Missing {
		t.Errorf("detectRules = %+v, want not missing", res)
	}
}

func TestCommandPresentInAnAlias(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		want       bool
	}{
		{"mix alias after test", "  ci: [\"test\", \"buenzli fetch-rules --check\"]\n", true},
		{"shell test", "test buenzli fetch-rules --check\n", false},
		{"mix alias after test with a flag", "  ci: [\"test --cover\", \"buenzli fetch-rules --check\"]\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasCommand(tt.text, "fetch-rules --check"); got != tt.want {
				t.Errorf("hasCommand(%q) = %v, want %v", tt.text, got, tt.want)
			}
		})
	}
}

// A command counts where YAML says it is a text of the file, however it is written.
func TestYAMLHas(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		want       bool
	}{
		{"folded", "  - run: >-\n      buenzli fetch-rules\n      --root . --check\n", true},
		{"folded, other step", "  - run: >-\n      buenzli fetch-rules\n  - run: make --check\n", false},
		{"folded, blank line between", "  - run: >\n      buenzli fetch-rules\n\n      make --check\n", false},
		{"folded, deeper line", "  - run: >\n      buenzli fetch-rules\n        --check\n", false},
		{"folded, comment", "  - run: >\n      make # buenzli\n      fetch-rules --check\n", false},
		{"literal", "  - run: |\n      buenzli fetch-rules\n      make --check\n", false},
		{"folded key beside the command", "  - if: >-\n      a == b\n    run: |\n      # the rules\n      buenzli fetch-rules --check\n", true},
		{"folded title beside the command", "  - name: >\n      the rules\n    run: |\n      echo rules\n      buenzli fetch-rules --check\n", true},
		{"folded item", "  - >-\n    buenzli fetch-rules\n    --check\n  - make\n", true},
		{"folded item, other item", "  - >-\n    buenzli fetch-rules\n  - make --check\n", false},
		{"folded title", "  - name: >\n      buenzli fetch-rules\n      --check\n    run: make\n", false},
		{"arguments", "command: [buenzli, fetch-rules, --check]\n", true},
		{"arguments below each other", "command:\n  - buenzli\n  - fetch-rules\n  - --check\n", true},
		{"two commands of a list", "script:\n  - buenzli fetch-rules\n  - make --check\n", false},
		{"anchor", "a: &check buenzli fetch-rules --check\nb:\n  run: *check\n", true},
		{"title by an anchor", "a:\n  name: &t buenzli fetch-rules --check\n", false},
		{"text over two lines", "run: buenzli fetch-rules\n  --check\n", true},
		{"quoted over two lines", "run: \"buenzli fetch-rules\n  --check\"\n", true},
		{"quoted key", "\"run\": buenzli fetch-rules --check\n", true},
		{"key that is no text", "1:\n  run: buenzli fetch-rules --check\n", true},
		{"flow map", "steps: [{name: a, run: buenzli fetch-rules --check}]\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := yamlHas([]byte(tt.text), "fetch-rules --check"); got != tt.want || err != nil {
				t.Errorf("yamlHas(%q) = %v, %v, want %v", tt.text, got, err, tt.want)
			}
		})
	}
	for _, tt := range []struct {
		text string
		want bool
	}{
		{"run: buenzli spec-check --staged; echo ok\n", true},
		{"run: \"echo checking && buenzli spec-check --staged\"\n", true},
		{"  - 'echo checking && buenzli spec-check --staged'\n", true},
		{"  - run: 'echo checking && buenzli spec-check --staged'\n", true},
		{"run: \"echo 'a && buenzli spec-check --staged'\"\n", false},
		{"run: go test ./... # TODO buenzli spec-check --staged\n", false},
		{"run: \"make # buenzli spec-check --staged\"\n", false},
		{"run: 'make' # buenzli spec-check --staged\n", false},
		{"  - name: buenzli spec-check --staged\n    run: make\n", false},
		{"name: \"buenzli spec-check --staged\"\n", false},
		{"  - name: |\n      buenzli spec-check --staged\n\n      more\n    run: make\n", false},
		{"  - name: >-\n      buenzli spec-check --staged\n    run: buenzli spec-check --staged\n", true},
		{"  - name: check\n    run: |\n      echo hi # buenzli\n      buenzli spec-check --staged\n", true},
		{"run: \"echo a && buenzli spec-check --staged\" # x\n", true},
		{"  - name: |\n      title\n    run: |\n      buenzli spec-check --staged\n", true},
		{"  - name: |\n      title\n\n      buenzli spec-check --staged\n    run: make\n", false},
		{"name: | # title\n  buenzli spec-check --staged\n", false},
		{"name: |2-\n  buenzli spec-check --staged\n", false},
	} {
		t.Run(fmt.Sprintf("%q", tt.text), func(t *testing.T) {
			if got, err := yamlHas([]byte(tt.text), "spec-check --staged"); got != tt.want || err != nil {
				t.Errorf("yamlHas(%q) = %v, %v, want %v", tt.text, got, err, tt.want)
			}
		})
	}
}

// A workflow that is no YAML may run the command, so nothing is offered.
func TestCICommandInAWorkflowThatIsNoYAML(t *testing.T) {
	root := gitRepo(t, map[string]string{".github/workflows/ci.yml": "jobs: [\n"})
	p := probe(root, map[string]any{"pattern": "fetch-rules --check"})
	if run(t, detectCICommand, p).Missing {
		t.Error("Missing = true for a workflow that cannot be read")
	}
	put(t, filepath.Join(root, ".github/workflows/rules.yaml"), "jobs:\n  a:\n    steps:\n    - run: make\n")
	if run(t, detectCICommand, p).Missing {
		t.Error("Missing = true with a second workflow that can be read")
	}
}

// Teammates are asked to install the plugin only where the settings name its marketplace too, and a
// repository uses the plugin only once it holds a buenzli.toml.
func TestTeamSettingsNeedTheMarketplaceAndAConfig(t *testing.T) {
	const on = `"enabledPlugins":{"agent-buenzli@agent-buenzli":true}`
	for _, tt := range []struct {
		name, config, settings string
		want                   bool
	}{
		{"enabled alone", "stacks = []\n", "{" + on + "}", true},
		{"both", "stacks = []\n", "{" + on + `,"extraKnownMarketplaces":{"agent-buenzli":{}}}`, false},
		{"no config", "", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for name, text := range map[string]string{configName: tt.config, ".claude/settings.json": tt.settings} {
				if text != "" {
					put(t, filepath.Join(root, name), text)
				}
			}
			p := probe(root, nil)
			p.Stacks, p.StackRoots = []string{"go"}, map[string]string{"go": root}
			if got := run(t, detectTeamSettings, p).Missing; got != tt.want {
				t.Errorf("detectTeamSettings: Missing = %v, want %v", got, tt.want)
			}
		})
	}
}

// What an item prints is one line, and a folder's name keeps its blanks in it.
func TestOneLineKeepsTheBlanksOfAName(t *testing.T) {
	if got, want := oneLine("run\n   it --root '/a  b' \n"), "run it --root '/a  b'"; got != want {
		t.Errorf("oneLine = %q, want %q", got, want)
	}
}

// The places a hook manager reads, beside its config at the Git root.
func TestSpecGateWhereAHookManagerLooks(t *testing.T) {
	const (
		preCommit = "# File generated by pre-commit: https://pre-commit.com\nARGS=(hook-impl --config=ci/hooks.yaml --hook-type=pre-commit)\n"
		lefthook  = "call_lefthook run \"pre-commit\" \"$@\"\n"
		split     = "repos:\n- repo: local\n  hooks:\n  - id: spec\n    entry: buenzli spec-check\n    args: [--staged]\n"
	)
	for _, tt := range []struct {
		name, hook, file, text string
		want                   bool
	}{
		{"arguments on a line of their own", preCommit, "ci/hooks.yaml", split, false},
		{"arguments of another hook", preCommit, "ci/hooks.yaml", "repos:\n- repo: local\n  hooks:\n  - id: spec\n    entry: buenzli spec-check\n  - id: fmt\n    args: [--staged]\n", true},
		{"a config the hook does not read", preCommit, ".pre-commit-config.yaml", split, true},
		{"the hook from before pre-commit", preCommit, ".git/hooks/pre-commit.legacy", "buenzli spec-check --staged\n", false},
		{"the local config of lefthook", lefthook, "lefthook-local.yml", "pre-commit:\n  jobs:\n    - run: buenzli spec-check --staged\n", false},
		{"a hook of another stage", preCommit, "ci/hooks.yaml", "repos:\n- repo: local\n  hooks:\n  - id: spec\n    entry: buenzli spec-check --staged\n    stages: [pre-push]\n", true},
		{"a stage for all hooks", preCommit, "ci/hooks.yaml", "default_stages: [commit]\nrepos:\n- repo: local\n  hooks:\n  - id: spec\n    entry: buenzli spec-check --staged\n", false},
		{"arguments over several lines", preCommit, "ci/hooks.yaml", "repos:\n- repo: local\n  hooks:\n  - id: spec\n    entry: sh\n    args:\n      - -c\n      - >-\n        buenzli spec-check\n        --staged || exit 1\n", false},
		{"lefthook in TOML", lefthook, "lefthook.toml", "[pre-commit.commands.spec]\nrun = \"buenzli spec-check --staged\"\n", false},
		{"lefthook in TOML, another hook", lefthook, "lefthook.toml", "[pre-push.commands.spec]\nrun = \"buenzli spec-check --staged\"\n", true},
		{"lefthook in JSON", lefthook, "lefthook.json", "{\"pre-commit\": {\"jobs\": [{\"run\": \"buenzli spec-check --staged\"}]}}", false},
		{"a config with a blank in its name", strings.Replace(preCommit, "--config=ci/hooks.yaml", "'--config=ci/my hooks.yaml'", 1), "ci/my hooks.yaml", split, false},
		{"anchors in lefthook", lefthook, "lefthook.yml", "gate: &gate\n  jobs:\n    - run: buenzli spec-check --staged\npre-commit: *gate\n", false},
		{"a merge key in lefthook", lefthook, "lefthook.yml", ".shared: &s\n  spec:\n    run: buenzli spec-check --staged\npre-commit:\n  commands:\n    <<: *s\n", false},
		{"lefthook.yml in braces", lefthook, "lefthook.yml", "\xef\xbb\xbf{pre-commit: {jobs: [{run: buenzli spec-check --staged}]}}\n", false},
		{"another hook of lefthook", lefthook, "lefthook.yml", "pre-push:\n  jobs:\n    - run: buenzli spec-check --staged\npre-commit:\n  jobs:\n    - run: make\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := gitRepo(t, map[string]string{specPath: "# s\n"})
			put(t, filepath.Join(root, ".git", "hooks", "pre-commit"), tt.hook)
			put(t, filepath.Join(root, filepath.FromSlash(tt.file)), tt.text)
			res := run(t, detectSpecGate, probe(root, nil))
			if res.Missing != tt.want {
				t.Errorf("detectSpecGate: Missing = %v, want %v (%q)", res.Missing, tt.want, res.Vars["place"])
			}
			if tt.hook == preCommit && res.Missing && !strings.Contains(res.Vars["place"], "ci/hooks.yaml") {
				t.Errorf("place = %q, want the config the hook names", res.Vars["place"])
			}
		})
	}
}

// What belongs to the repository though it is not below the worktree, and what does not though it is.
func TestSpecGateHookOfTheRepository(t *testing.T) {
	root := gitRepo(t, map[string]string{specPath: "# s\n"})
	refreshtest.Git(t, root, "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "--allow-empty", "-m", "a")
	linked := filepath.Join(t.TempDir(), "linked")
	refreshtest.Git(t, root, "worktree", "add", "-q", linked)
	put(t, filepath.Join(linked, filepath.FromSlash(specPath)), "# s\n")
	refreshtest.Git(t, linked, "add", "-A")
	if !run(t, detectSpecGate, probe(linked, nil)).Missing {
		t.Error("not offered in a linked worktree")
	}
	refreshtest.Git(t, root, "config", "core.hooksPath", filepath.Join(root, "githooks"))
	if !run(t, detectSpecGate, probe(linked, nil)).Missing {
		t.Error("not offered in a linked worktree with a hooks folder of the main one")
	}
	refreshtest.Git(t, root, "config", "--unset", "core.hooksPath")
	shared := filepath.Join(t.TempDir(), "pre-commit")
	put(t, shared, "#!/bin/sh\n")
	if err := os.Symlink(shared, filepath.Join(root, ".git", "hooks", "pre-commit")); err != nil {
		t.Skip(err)
	}
	if run(t, detectSpecGate, probe(root, nil)).Missing {
		t.Error("offered for a hook that is a link to a file outside the repository")
	}
}

// pinnedAt is a Pinner that reads one version everywhere.
type pinnedAt string

func (v pinnedAt) Pinned(string) (string, error) { return string(v), nil }

func (pinnedAt) Pin(context.Context, refreshplan.Files, string) (refreshplan.Pin, bool, error) {
	return refreshplan.Pin{}, false, nil
}

// A project with the package uses the plugin, also before it has a buenzli.toml.
func TestTeamSettingsOfAProjectWithThePackage(t *testing.T) {
	root := t.TempDir()
	p := probe(root, nil)
	p.Stacks, p.StackRoots = []string{"elixir"}, map[string]string{"elixir": root}
	p.pinners = map[string]Pinner{"elixir": pinnedAt("0.17.0")}
	if !run(t, detectTeamSettings, p).Missing {
		t.Error("detectTeamSettings is silent for a project with the package")
	}
	p.pinners = map[string]Pinner{"elixir": pinnedAt("")}
	if run(t, detectTeamSettings, p).Missing {
		t.Error("detectTeamSettings speaks for a project without it")
	}
}
