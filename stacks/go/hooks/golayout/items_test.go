package golayout

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/ruleids"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

// gitRepo writes files below a fresh resolved folder, makes it a Git repository with every file
// added (git config isolated) and returns it.
func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, err := filepath.EvalSymlinks(build(t, files))
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return root
}

func TestModuleRoots(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"go.mod":                  "module x\n",
		"svc/go.mod":              "module y\n",
		"svc/testdata/m/go.mod":   "module z\n",
		"testdata/go.mod":         "module z\n",
		"vendor/example/m/go.mod": "module v\n",
		"tool/notgo.mod":          "x\n",
		"gone/go.mod":             "module g\n",
	})
	if err := os.RemoveAll(filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	got, err := ModuleRoots(t.Context(), root)
	want := []string{root, filepath.Join(root, "svc")}
	if err != nil || !cmp.Equal(got, want) {
		t.Errorf("ModuleRoots(%q) = %q, %v; want %q", root, got, err, want)
	}
}

func TestModuleRootsBound(t *testing.T) {
	files := map[string]string{}
	for i := range maxModuleRoots + 5 {
		files["m"+strconv.Itoa(1000+i)+"/go.mod"] = "module m\n"
	}
	root := gitRepo(t, files)
	got, err := ModuleRoots(t.Context(), root)
	if err != nil || len(got) != maxModuleRoots {
		t.Errorf("ModuleRoots(%d modules) = %d roots, %v; want %d", maxModuleRoots+5, len(got), err, maxModuleRoots)
	}
}

func TestModuleRootsCancelled(t *testing.T) {
	root := gitRepo(t, map[string]string{"go.mod": "module x\n"})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// the setup check names the kind of a detector error (errkind.Of): a timeout, not "other"
	if got, err := ModuleRoots(ctx, root); !errors.Is(err, context.Canceled) || errkind.Of(err) != errkind.Timeout {
		t.Errorf("ModuleRoots(cancelled) = %q, %v (kind %q); want context.Canceled, kind %q", got, err, errkind.Of(err), errkind.Timeout)
	}
}

// enabling is a staticcheck.conf that enables the six checks the Go rules cite.
const enabling = `checks = ["inherit", "ST1000", "ST1003", "ST1016", "ST1020", "ST1021", "ST1022"]` + "\n"

const (
	allNames = "ST1000, ST1003, ST1016, ST1020, ST1021, ST1022"
	allList  = `"ST1000", "ST1003", "ST1016", "ST1020", "ST1021", "ST1022"`
)

// confMissing is the item's result for the module mod with the checks it asks for.
func confMissing(mod, names, list string) setup.Result {
	return setup.Result{Missing: true, Root: mod, Vars: map[string]string{"module": mod, "checks": names, "list": list}}
}

// A check is not asked for when the project replaces every rule that cites it, at the Git root or at
// the module.
func TestStaticcheckConfLeavesOutReplacedRules(t *testing.T) {
	own := func(ids string) string { return "- **OWN-01** a *(replaces " + ids + ")*\n" }
	const file = ".claude/rules/own.md"
	for _, tc := range []struct {
		name        string
		files       map[string]string
		names, list string // "" = present
	}{
		{"one of two rules", map[string]string{file: own("GO-02")}, allNames, allList},
		{"both rules", map[string]string{file: own("GO-02, GO-03")}, "ST1000, ST1016, ST1020, ST1021, ST1022", `"ST1000", "ST1016", "ST1020", "ST1021", "ST1022"`},
		{"at the module and the root", map[string]string{file: own("GO-02"), "svc/" + file: own("GO-03, GO-31")}, "ST1000, ST1016", `"ST1000", "ST1016"`},
		{"between the root and the module", map[string]string{"back/" + file: own("GO-19"), "back/api/go.mod": "module z\n", "svc/staticcheck.conf": enabling}, "ST1000, ST1003, ST1020, ST1021, ST1022", `"ST1000", "ST1003", "ST1020", "ST1021", "ST1022"`},
		{"in an overlay", map[string]string{"rules/house/x.md": own("GO-19"), "buenzli.toml": "stacks = [\"elixir\", \"go\"]\n"}, "ST1000, ST1003, ST1020, ST1021, ST1022", `"ST1000", "ST1003", "ST1020", "ST1021", "ST1022"`},
		{"the rest is on", map[string]string{file: own("GO-19"), "staticcheck.conf": `checks = ["all", "-ST1016"]`}, "", ""},
		{"every rule", map[string]string{file: own("GO-02, GO-03, GO-19, GO-31, GO-32")}, "", ""},
		{"a config that is refused", map[string]string{file: own("GO-19"), "buenzli.toml": "stacks = 1\n"}, "ST1000, ST1003, ST1020, ST1021, ST1022", `"ST1000", "ST1003", "ST1020", "ST1021", "ST1022"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.files["svc/go.mod"] = "module y\n"
			root := gitRepo(t, tc.files)
			res, err := detectStaticcheckConf(t.Context(), setup.Probe{Start: root, Top: root})
			want := setup.Result{}
			if tc.names != "" {
				mod := "svc"
				if tc.files["back/api/go.mod"] != "" {
					mod = "back/api"
				}
				want = confMissing(filepath.Join(root, mod), tc.names, tc.list)
			}
			if err != nil || !cmp.Equal(res, want) {
				t.Errorf("detectStaticcheckConf = %+v, %v; want %+v", res, err, want)
			}
		})
	}
}

// citedChecks names for each check the rules whose text says it checks them.
func TestCitedChecksAreThoseOfTheRules(t *testing.T) {
	files, err := filepath.Glob("../../rules/*.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("rule files = %v, %v", files, err)
	}
	cited := regexp.MustCompile(`\(planned check: staticcheck ([^)]*) via staticcheck\.conf`)
	want := map[string][]string{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range ruleids.Parse(string(data)) {
			if m := cited.FindStringSubmatch(l.Item()); m != nil {
				for id := range strings.SplitSeq(m[1], ", ") {
					want[id] = append(want[id], l.ID)
				}
			}
		}
	}
	got := map[string][]string{}
	for _, c := range citedChecks {
		got[c.id] = c.rules
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("citedChecks (-the rules +citedChecks):\n%s", diff)
	}
}

func TestStaticcheckConf(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  string // the module the item names, relative; "" = present
	}{
		{"no conf", map[string]string{"go.mod": "module x\n"}, "."},
		{"conf at the module", map[string]string{"go.mod": "module x\n", "staticcheck.conf": enabling}, ""},
		{"all", map[string]string{"go.mod": "module x\n", "staticcheck.conf": `checks = ["all"]`}, ""},
		{"category glob", map[string]string{"go.mod": "module x\n", "staticcheck.conf": `checks = ["inherit", "ST*"]`}, ""},
		{"number glob, lower case", map[string]string{"go.mod": "module x\n", "staticcheck.conf": `checks = ["inherit", "st1*"]`}, ""},
		{"some checks only", map[string]string{"go.mod": "module x\n", "staticcheck.conf": `checks = ["inherit", "ST1000", "ST1003"]`}, "."},
		{"enabled then disabled", map[string]string{"go.mod": "module x\n", "staticcheck.conf": `checks = ["all", "-ST1016"]`}, "."},
		{"no checks key", map[string]string{"go.mod": "module x\n", "staticcheck.conf": `initialisms = ["inherit"]`}, "."},
		{"nested module inherits the root conf", map[string]string{"svc/go.mod": "module y\n", "staticcheck.conf": enabling}, ""},
		{"nested conf drops the parent's", map[string]string{"svc/go.mod": "module y\n", "staticcheck.conf": enabling, "svc/staticcheck.conf": `checks = ["SA*"]`}, "svc"},
		{"nested conf inherits the parent's", map[string]string{"svc/go.mod": "module y\n", "staticcheck.conf": enabling, "svc/staticcheck.conf": `checks = ["inherit", "-SA1019"]`}, ""},
		{"root module with an empty conf", map[string]string{"go.mod": "module x\n", "svc/go.mod": "module y\n", "staticcheck.conf": "", "svc/x.go": pkg("x")}, "."},
		{"nested module without any conf", map[string]string{"svc/go.mod": "module y\n", "svc/x.go": pkg("x")}, "svc"},
		{"conf in a sibling module", map[string]string{"svc/go.mod": "module y\n", "tool/go.mod": "module z\n", "tool/staticcheck.conf": enabling}, "svc"},
		{"conf is a folder", map[string]string{"go.mod": "module x\n", "staticcheck.conf/x": ""}, "."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := gitRepo(t, tc.files)
			res, err := detectStaticcheckConf(t.Context(), setup.Probe{Start: root, Top: root})
			want := setup.Result{}
			if tc.want != "" {
				mod := filepath.Join(root, tc.want)
				want = confMissing(mod, allNames, allList)
			}
			if err != nil || !cmp.Equal(res, want) {
				t.Errorf("detectStaticcheckConf(%v) = %+v, %v; want %+v", tc.files, res, err, want)
			}
		})
	}
}

func TestStaticcheckConfDeclinedRootSkipped(t *testing.T) {
	root := gitRepo(t, map[string]string{"go.mod": "module x\n", "svc/go.mod": "module y\n"})
	svc := filepath.Join(root, "svc")
	declineRoot := func(id, r string) bool { return id == "go.staticcheck_conf" && r == root }
	p := setup.Probe{Start: root, Top: root, ItemID: "go.staticcheck_conf", Declined: declineRoot}
	res, err := detectStaticcheckConf(t.Context(), p)
	if err != nil || !res.Missing || res.Root != svc {
		t.Errorf("detectStaticcheckConf(root declined) = %+v, %v; want missing at %s", res, err, svc)
	}
	p.Declined = func(string, string) bool { return true }
	res, err = detectStaticcheckConf(t.Context(), p)
	if err != nil || !res.Missing || res.Root != root {
		t.Errorf("detectStaticcheckConf(all declined) = %+v, %v; want the first finding at %s", res, err, root)
	}
}

func TestStaticcheckConfBrokenFailsOpen(t *testing.T) {
	root := gitRepo(t, map[string]string{"go.mod": "module x\n", "staticcheck.conf": "checks = ["})
	if res, err := detectStaticcheckConf(t.Context(), setup.Probe{Start: root, Top: root}); err == nil {
		t.Errorf("detectStaticcheckConf(broken conf) = %+v, nil; want an error", res)
	}
}

func TestStaticcheckConfWithoutGit(t *testing.T) {
	root := build(t, map[string]string{"go.mod": "module x\n"})
	p := setup.Probe{Start: root, StackRoots: map[string]string{"go": root}}
	res, err := detectStaticcheckConf(t.Context(), p)
	want := confMissing(root, allNames, allList)
	if err != nil || !cmp.Equal(res, want) {
		t.Errorf("detectStaticcheckConf(no git) = %+v, %v; want %+v", res, err, want)
	}
}

func TestStaticcheckConfUntrackedModule(t *testing.T) {
	root := gitRepo(t, map[string]string{"README": "x\n"})
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := setup.Probe{Start: root, Top: root, StackRoots: map[string]string{"go": root}}
	res, err := detectStaticcheckConf(t.Context(), p)
	if err != nil || !res.Missing || res.Root != root {
		t.Errorf("detectStaticcheckConf(untracked go.mod) = %+v, %v; want missing at %s", res, err, root)
	}
}

func TestCodeGlobsPerModuleRoot(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"svc/go.mod": "module y\n", "svc/auth/a.go": pkg("auth"),
		"svc/buenzli.toml": goConfig, "svc/.claude/rules/glob-table.json": codeRow,
	})
	svc := filepath.Join(root, "svc")
	res, err := detectCodeGlobs(t.Context(), setup.Probe{Start: root, Top: root})
	if err != nil || !res.Missing || res.Root != svc || res.Vars["globs"] != `"auth/**/*.go"` {
		t.Errorf("detectCodeGlobs(config at svc/) = %+v, %v; want missing at %s with auth/**/*.go", res, err, svc)
	}
}

// pluginState writes the Claude install state with the running plugin at pluginRoot plus extra
// entries ("<id>": install path) and returns pluginRoot.
func pluginState(t *testing.T, extra string) string {
	t.Helper()
	cfg, pluginRoot := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	state := `{"version":2,"plugins":{"agent-buenzli@m":[{"scope":"user","installPath":"` + filepath.ToSlash(pluginRoot) + `"}]` + extra + `}}`
	if err := os.MkdirAll(filepath.Join(cfg, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "plugins", "installed_plugins.json"), []byte(state), 0o644); err != nil {
		t.Fatal(err)
	}
	return pluginRoot
}

func TestGoplsLsp(t *testing.T) {
	gopls := `,"gopls-lsp@claude-plugins-official":[{"scope":"user","installPath":"/x"}]`
	for _, tc := range []struct {
		name    string
		extra   string
		known   bool
		missing bool
	}{
		{"not installed", "", true, true},
		{"installed", gopls, true, false},
		{"state not this session's", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pluginRoot := pluginState(t, tc.extra)
			if !tc.known {
				pluginRoot = t.TempDir()
			}
			root := t.TempDir()
			p := setup.Probe{Harness: model.Claude, Start: root, Top: root, PluginRoot: pluginRoot}
			res, err := detectGoplsLsp(t.Context(), p)
			if err != nil || res.Missing != tc.missing {
				t.Errorf("detectGoplsLsp(%s) = %+v, %v; want missing %v", tc.name, res, err, tc.missing)
			}
		})
	}
}

func TestItemDetectorsRegistered(t *testing.T) {
	d := Detectors()
	for _, name := range []string{"go.code_globs", "go.staticcheck_conf", "go.gopls_lsp"} {
		if d[name] == nil {
			t.Errorf("Detectors()[%q] = nil", name)
		}
	}
}

// TestConfChecksModuleOutsideTop: a module outside top reads its own staticcheck.conf only, never
// one in a folder above it.
func TestConfChecksModuleOutsideTop(t *testing.T) {
	parent := t.TempDir()
	mod := filepath.Join(parent, "mod")
	top := t.TempDir()
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "staticcheck.conf"), []byte(enabling), 0o644); err != nil {
		t.Fatal(err)
	}
	if lists, err := confChecks(mod, top); err != nil || len(lists) != 0 {
		t.Errorf("confChecks(mod outside top) = %v, %v; want no list (the conf above mod unread)", lists, err)
	}
	if err := os.WriteFile(filepath.Join(mod, "staticcheck.conf"), []byte(`checks = ["SA*"]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if lists, err := confChecks(mod, top); err != nil || !cmp.Equal(lists, [][]string{{"SA*"}}) {
		t.Errorf("confChecks(mod outside top, own conf) = %v, %v; want [[SA*]]", lists, err)
	}
}

func TestChecksEnabled(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lists [][]string
		want  bool
	}{
		{"defaults", nil, false},
		{"literal, no inherit", [][]string{{"ST1000", "ST1003", "ST1016", "ST1020", "ST1021", "ST1022"}}, true},
		{"star", [][]string{{"*"}}, true},
		{"category glob S matches no ST", [][]string{{"inherit", "S*"}}, false},
		{"parent enables, child inherits and disables one", [][]string{{"all"}, {"inherit", "-st1022"}}, false},
		{"parent disables, child re-enables", [][]string{{"all", "-ST*"}, {"inherit", "ST1*"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := len(checksOff(tc.lists)) == 0; got != tc.want {
				t.Errorf("checksOff(%q) is empty = %v, want %v", tc.lists, got, tc.want)
			}
		})
	}
}

func TestModuleRootsSameFolderOnce(t *testing.T) {
	root := gitRepo(t, map[string]string{"go.mod": "module x\n"})
	other := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, other); err != nil {
		t.Skip("no symlinks here:", err)
	}
	got, err := moduleRoots(t.Context(), setup.Probe{Top: root, StackRoots: map[string]string{"go": other}})
	if want := []string{root}; err != nil || !cmp.Equal(got, want) {
		t.Errorf("moduleRoots = %q, %v; want %q", got, err, want)
	}
}

func TestStaticcheckConfTooDeep(t *testing.T) {
	root := gitRepo(t, map[string]string{"go.mod": "module x\n", "staticcheck.conf": strings.Repeat("a.", 32) + "a = 1\n"})
	_, err := detectStaticcheckConf(t.Context(), setup.Probe{Start: root, Top: root})
	if err == nil || errkind.Of(err) != errkind.Refused || !strings.HasSuffix(err.Error(), "staticcheck.conf: line 1: keys nested deeper than 32 levels; shorten the dotted key") {
		t.Errorf("detectStaticcheckConf(a key of 33 parts) = %v, want the refusal", err)
	}
}
