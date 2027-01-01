package golayout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

const goConfig = "repo = \"https://example.invalid/r.git\"\nref = \"v0.5.0-rc.8\"\nstacks = [\"go\"]\n"

// codeRow is the glob-table.json of a project whose go-errors.md row is the default Code row.
const codeRow = `{"go-errors.md": ["/*.go", "**/internal/**/*.go", "**/cmd/**/*.go", "**/pkg/**/*.go"]}`

// detectTree builds a Go project from files plus buenzli.toml and the table (each skipped when "")
// and runs the detector with Top set to the tree.
func detectTree(t *testing.T, files map[string]string, config, table string) (string, setup.Result, error) {
	t.Helper()
	return detectTreeWithin(t, files, config, table, MaxEntries)
}

// detectTreeWithin is detectTree with the detector's walk bounded by maxEntries entries.
func detectTreeWithin(t *testing.T, files map[string]string, config, table string, maxEntries int) (string, setup.Result, error) {
	t.Helper()
	all := map[string]string{"go.mod": "module x\n"}
	for k, v := range files {
		all[k] = v
	}
	if config != "" {
		all["buenzli.toml"] = config
	}
	if table != "" {
		all[".claude/rules/glob-table.json"] = table
	}
	root := build(t, all)
	res, err := detectCodeGlobsWithin(t.Context(), setup.Probe{Start: filepath.Join(root, "auth"), Top: root}, maxEntries)
	return root, res, err
}

var hitTree = map[string]string{"auth/a.go": pkg("auth"), "hash/h.go": pkg("hash"), "internal/x/x.go": pkg("x")}

func silent(t *testing.T, res setup.Result, err error) {
	t.Helper()
	if err != nil || res.Missing {
		t.Fatalf("want silent, got %+v err=%v", res, err)
	}
}

func TestDetectorSilent(t *testing.T) {
	cases := []struct {
		name          string
		config, table string
	}{
		{"no config", "", codeRow},
		{"config without go", "stacks = [\"android\"]\n", codeRow},
		{"no table", goConfig, ""},
		{"table without go-errors.md", goConfig, `{"core-writes.md": ["**/*.go"]}`},
		{"row covers every folder", goConfig, `{"go-errors.md": ["/*.go", "auth/**/*.go", "hash/**/*.go", "**/internal/**/*.go"]}`},
		{"code applied", goConfig, `{"go-errors.md": ["/*.go", "**/internal/**/*.go", "**/cmd/**/*.go", "**/pkg/**/*.go", "auth/**/*.go", "hash/**/*.go"]}`},
		{"broken config", "stacks = [", codeRow},
		{"broken table", goConfig, `{"go-errors.md": `},
		{"row not a list", goConfig, `{"go-errors.md": "auth/**/*.go"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, res, err := detectTree(t, hitTree, c.config, c.table)
			silent(t, res, err)
		})
	}
}

func TestDetectorHit(t *testing.T) {
	root, res, err := detectTree(t, hitTree, goConfig, codeRow)
	if err != nil || !res.Missing {
		t.Fatalf("want missing, got %+v err=%v", res, err)
	}
	if res.Root != root {
		t.Errorf("root %q, want %q", res.Root, root)
	}
	want := map[string]string{"count": "2", "folders": "auth/, hash/", "globs": `"auth/**/*.go", "hash/**/*.go"`}
	if !reflect.DeepEqual(res.Vars, want) {
		t.Errorf("vars %q, want %q", res.Vars, want)
	}
}

func TestDetectorRootIsStartWithoutTop(t *testing.T) {
	root := build(t, map[string]string{"go.mod": "module x\n", "auth/a.go": pkg("auth"), "buenzli.toml": goConfig, ".claude/rules/glob-table.json": codeRow})
	res, err := detectCodeGlobs(t.Context(), setup.Probe{Start: root})
	if err != nil || !res.Missing || res.Root != root {
		t.Fatalf("got %+v err=%v", res, err)
	}
}

func TestDetectorCountsFoldersBehindTheGlobs(t *testing.T) {
	_, res, err := detectTree(t, map[string]string{"lib/a/a.go": pkg("a"), "lib/b/b.go": pkg("b"), "lib/c.go": pkg("lib")}, goConfig, codeRow)
	if err != nil || !res.Missing {
		t.Fatalf("got %+v err=%v", res, err)
	}
	if res.Vars["count"] != "3" || res.Vars["folders"] != "lib/" || res.Vars["globs"] != `"lib/**/*.go"` {
		t.Errorf("vars %q", res.Vars)
	}
}

func TestDetectorNamesAtMostFive(t *testing.T) {
	files := map[string]string{}
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		files[n+"/x.go"] = pkg(n)
	}
	_, res, err := detectTree(t, files, goConfig, codeRow)
	if err != nil || !res.Missing {
		t.Fatalf("got %+v err=%v", res, err)
	}
	if got := res.Vars["folders"]; got != "a/, b/, c/, d/, e/, …" {
		t.Errorf("folders %q", got)
	}
	if res.Vars["count"] != "7" {
		t.Errorf("count %q", res.Vars["count"])
	}
}

// The globs go into the config, so the list is whole however long it is.
func TestDetectorNamesEveryGlob(t *testing.T) {
	files := map[string]string{}
	var want []string
	for i := range 200 {
		name := fmt.Sprintf("service-number-%03d", i)
		files[name+"/x.go"] = pkg("x")
		want = append(want, `"`+name+`/**/*.go"`)
	}
	_, res, err := detectTree(t, files, goConfig, codeRow)
	if err != nil || res.Vars["globs"] != strings.Join(want, ", ") {
		t.Errorf("globs = %q, %v, want all 200", res.Vars["globs"], err)
	}
}

func TestDetectorUnclearOnlyIsSilent(t *testing.T) {
	_, res, err := detectTree(t, map[string]string{"prog1/main.go": pkg("main"), "prog2/main.go": pkg("main"), "examples/e.go": pkg("x")}, goConfig, codeRow)
	silent(t, res, err)
}

func TestDetectorUnclearIsNotNamed(t *testing.T) {
	_, res, err := detectTree(t, map[string]string{"auth/a.go": pkg("auth"), "examples/e.go": pkg("x")}, goConfig, codeRow)
	if err != nil || !res.Missing || res.Vars["folders"] != "auth/" || res.Vars["count"] != "1" {
		t.Fatalf("got %+v err=%v", res, err)
	}
}

func TestDetectorUnsafeNamesLeftOut(t *testing.T) {
	_, res, err := detectTree(t, map[string]string{"we#ird/a.go": pkg("x")}, goConfig, codeRow)
	silent(t, res, err)
	_, res, err = detectTree(t, map[string]string{"we#ird/a.go": pkg("x"), "auth/a.go": pkg("auth")}, goConfig, codeRow)
	if err != nil || !res.Missing || res.Vars["globs"] != `"auth/**/*.go"` || res.Vars["count"] != "1" {
		t.Fatalf("got %+v err=%v", res, err)
	}
}

func TestDetectorBoundFailsOpen(t *testing.T) {
	_, res, err := detectTreeWithin(t, hitTree, goConfig, codeRow, 3)
	silent(t, res, err)
}

func TestModuleRoot(t *testing.T) {
	ctx := t.Context()
	t.Run("nested go.mod is nearest", func(t *testing.T) {
		root := build(t, map[string]string{"go.mod": "module x\n", "svc/go.mod": "module y\n", "svc/a/x.go": pkg("a")})
		got, err := ModuleRoot(ctx, filepath.Join(root, "svc", "a"), root)
		if err != nil || got != filepath.Join(root, "svc") {
			t.Fatalf("got %q err=%v", got, err)
		}
	})
	t.Run("go.work counts", func(t *testing.T) {
		root := build(t, map[string]string{"go.work": "go 1.22\n", "svc/a/x.go": pkg("a")})
		got, err := ModuleRoot(ctx, filepath.Join(root, "svc", "a"), root)
		if err != nil || got != root {
			t.Fatalf("got %q err=%v", got, err)
		}
	})
	t.Run("none", func(t *testing.T) {
		root := build(t, map[string]string{"a/x.go": pkg("a")})
		got, err := ModuleRoot(ctx, filepath.Join(root, "a"), root)
		if err != nil || got != "" {
			t.Fatalf("got %q err=%v", got, err)
		}
	})
	t.Run("stops at top", func(t *testing.T) {
		root := build(t, map[string]string{"go.mod": "module x\n", "repo/a/x.go": pkg("a")})
		top := filepath.Join(root, "repo")
		got, err := ModuleRoot(ctx, filepath.Join(top, "a"), top)
		if err != nil || got != "" {
			t.Fatalf("got %q err=%v", got, err)
		}
	})
	t.Run("a folder named go.mod is not a module", func(t *testing.T) {
		root := build(t, map[string]string{"go.mod/x": "x"})
		got, err := ModuleRoot(ctx, root, root)
		if err != nil || got != "" {
			t.Fatalf("got %q err=%v", got, err)
		}
	})
	t.Run("without git stops below home", func(t *testing.T) {
		// resolved like the home bound (Windows TEMP may be an 8.3 short path, macOS /var a link)
		home, err := filepath.EvalSymlinks(build(t, map[string]string{"go.mod": "module x\n", "p/a/x.go": pkg("a")}))
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		got, err := ModuleRoot(ctx, filepath.Join(home, "p", "a"), "")
		if err != nil || got != "" {
			t.Fatalf("got %q err=%v", got, err)
		}
		if err := os.WriteFile(filepath.Join(home, "p", "go.mod"), []byte("module y\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err = ModuleRoot(ctx, filepath.Join(home, "p", "a"), "")
		if err != nil || got != filepath.Join(home, "p") {
			t.Fatalf("got %q err=%v", got, err)
		}
	})
}

// symlink links name to target, or skips the test where the OS refuses (Windows without the
// privilege).
func symlink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("no symlink: %v", err)
	}
}

func setHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

// TestModuleRootHomeOtherSpelling: without Git the walk stops below $HOME however the start or
// $HOME is spelled (here through a link).
func TestModuleRootHomeOtherSpelling(t *testing.T) {
	ctx := t.Context()
	base := build(t, map[string]string{"home/go.mod": "module x\n", "home/p/a/x.go": pkg("a")})
	home, link := filepath.Join(base, "home"), filepath.Join(base, "link")
	symlink(t, home, link)
	setHome(t, home)
	if got, err := ModuleRoot(ctx, filepath.Join(link, "p", "a"), ""); err != nil || got != "" {
		t.Errorf("HOME=home, start through the link: got %q err=%v", got, err)
	}
	setHome(t, link)
	if got, err := ModuleRoot(ctx, filepath.Join(home, "p", "a"), ""); err != nil || got != "" {
		t.Errorf("HOME=link, start under home: got %q err=%v", got, err)
	}
}

// TestModuleRootTopOtherSpelling: the walk stops at the Git top however the start spells it; the
// link sits beside repo inside outer, so a string compare climbs on to outer/go.mod.
func TestModuleRootTopOtherSpelling(t *testing.T) {
	base := build(t, map[string]string{"outer/go.mod": "module x\n", "outer/repo/a/x.go": pkg("a")})
	outer := filepath.Join(base, "outer")
	repo, link := filepath.Join(outer, "repo"), filepath.Join(outer, "link")
	symlink(t, repo, link)
	if got, err := ModuleRoot(t.Context(), filepath.Join(link, "a"), repo); err != nil || got != "" {
		t.Errorf("got %q err=%v; want the walk to stop at the top", got, err)
	}
}

// TestModuleRootHomeMissing: a $HOME that does not exist bounds nothing; the walk finds the root.
func TestModuleRootHomeMissing(t *testing.T) {
	base := build(t, map[string]string{"go.mod": "module x\n", "p/a/x.go": pkg("a")})
	setHome(t, filepath.Join(base, "missing"))
	if got, err := ModuleRoot(t.Context(), filepath.Join(base, "p", "a"), ""); err != nil || got != base {
		t.Errorf("got %q err=%v; want %q", got, err, base)
	}
}

func TestNearestModule(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		start string // relative to the tree
		top   string // relative to the tree
		want  string // relative to the tree; "-" = none
	}{
		{"nested go.mod is nearest", map[string]string{"go.mod": "module x\n", "svc/go.mod": "module y\n", "svc/a/x.go": pkg("a")}, "svc/a", ".", "svc"},
		{"go.work does not count", map[string]string{"go.work": "go 1.22\n", "go.mod": "module x\n", "svc/go.work": "go 1.22\n", "svc/a/x.go": pkg("a")}, "svc/a", ".", "."},
		{"only go.work is no module", map[string]string{"go.work": "go 1.22\n", "svc/a/x.go": pkg("a")}, "svc/a", ".", "-"},
		{"stops at top", map[string]string{"go.mod": "module x\n", "repo/a/x.go": pkg("a")}, "repo/a", "repo", "-"},
		{"a folder named go.mod is not a module", map[string]string{"go.mod/x": "x", "a/x.go": pkg("a")}, "a", ".", "-"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := build(t, tc.files)
			got, err := NearestModule(filepath.Join(root, tc.start), filepath.Join(root, tc.top))
			want := ""
			if tc.want != "-" {
				want = filepath.Join(root, tc.want)
			}
			if err != nil || got != want {
				t.Errorf("NearestModule(%s, %s) = %q, %v, want %q", tc.start, tc.top, got, err, want)
			}
		})
	}
}

func TestModuleRootFromToml(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cancelled bool
		files     map[string]string
		start     string // relative to the root
		want      bool
		wantErr   error
	}{
		{"toml lists go", false, map[string]string{"buenzli.toml": goConfig, "svc/go.mod": "module y\n", "svc/a/x.go": pkg("a")}, ".", true, nil},
		{"no toml", false, map[string]string{"svc/go.mod": "module y\n", "svc/a/x.go": pkg("a")}, ".", false, nil},
		{"toml without go", false, map[string]string{"buenzli.toml": "stacks = [\"elixir\"]\n", "svc/go.mod": "module y\n"}, ".", false, nil},
		{"deeper start without go.mod", false, map[string]string{"buenzli.toml": goConfig, "svc/go.mod": "module y\n", "docs/guide/a.md": "x\n"}, "docs/guide", true, nil},
		{"cancelled", true, map[string]string{"buenzli.toml": goConfig, "svc/go.mod": "module y\n"}, ".", false, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := build(t, tc.files)
			start := filepath.Join(root, filepath.FromSlash(tc.start))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancelled {
				cancel()
			}
			got, err := ModuleRoot(ctx, start, root)
			want := ""
			if tc.want {
				want = root
			}
			if !errors.Is(err, tc.wantErr) || got != want {
				t.Errorf("ModuleRoot(%q, top) = %q, %v; want %q, %v", start, got, err, want, tc.wantErr)
			}
		})
	}
}

// TestDetectorSharesTheWalkInOneRun: within one setup run the module roots and each root's walk
// are computed once, so a second question gets the first answer although the tree has changed.
func TestDetectorSharesTheWalkInOneRun(t *testing.T) {
	files := map[string]string{"go.mod": "module x\n", "buenzli.toml": goConfig, ".claude/rules/glob-table.json": codeRow}
	for k, v := range hitTree {
		files[k] = v
	}
	root := build(t, files)
	var first, second setup.Result
	var roots1, roots2 []string
	twice := func(ctx context.Context, p setup.Probe) (setup.Result, error) {
		var err error
		if first, err = detectCodeGlobs(ctx, p); err != nil {
			return setup.Result{}, err
		}
		if roots1, err = moduleRoots(ctx, p); err != nil {
			return setup.Result{}, err
		}
		if err := os.Mkdir(filepath.Join(root, "late"), 0o755); err != nil {
			return setup.Result{}, err
		}
		if err := os.WriteFile(filepath.Join(root, "late", "l.go"), []byte(pkg("late")), 0o644); err != nil {
			return setup.Result{}, err
		}
		if err := os.Remove(filepath.Join(root, "go.mod")); err != nil {
			return setup.Result{}, err
		}
		if second, err = detectCodeGlobs(ctx, p); err != nil {
			return setup.Result{}, err
		}
		roots2, err = moduleRoots(ctx, p)
		return setup.Result{}, err
	}
	items := []any{map[string]any{"id": "go.code_globs", "stack": "go", "detect": "t.twice", "scope": "project",
		"optional": false, "requires": []any{}, "message": "m", "fix": "f", "options": map[string]any{}}}
	ev := model.Event{Kind: "session_start", Harness: "claude", Start: root, Cwd: root, Source: "startup"}
	env := model.HookEnv{PluginRoot: "/p/hooks", Options: model.NewOptions(map[string]any{"setup_items": items}),
		Stacks: []string{"go"}, StackRoots: map[string]string{"go": root}, Budget: model.Budget{Unit: "utf16", Max: 10000}}
	if _, err := setup.Handler(setup.Options{Detectors: map[string]setup.Detector{"t.twice": twice}})(t.Context(), ev, env); err != nil {
		t.Fatalf("setup handler: %v", err)
	}
	if !first.Missing {
		t.Fatalf("first detectCodeGlobs = %+v, want a finding", first)
	}
	if diff := cmp.Diff(first, second); diff != "" {
		t.Errorf("second detectCodeGlobs of the run (-first +second):\n%s", diff)
	}
	if diff := cmp.Diff(roots1, roots2); diff != "" || len(roots1) != 1 {
		t.Errorf("moduleRoots of the run = %v then %v, want one root twice", roots1, roots2)
	}
}

// A module root that is the config root under another spelling is looked at once: a declined
// finding is not offered again under the other spelling.
func TestDetectorSameRootOnce(t *testing.T) {
	files := map[string]string{"go.mod": "module x\n", "buenzli.toml": goConfig, ".claude/rules/glob-table.json": codeRow}
	for k, v := range hitTree {
		files[k] = v
	}
	root := build(t, files)
	other := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, other); err != nil {
		t.Skip("no symlinks here:", err)
	}
	p := setup.Probe{Start: root, StackRoots: map[string]string{"go": other}, Declined: func(_, r string) bool { return r == root }}
	res, err := detectCodeGlobs(t.Context(), p)
	if err != nil || !res.Missing || res.Root != root {
		t.Errorf("detectCodeGlobs = %+v, %v, want the finding at %s", res, err, root)
	}
}

// Folders that are not this project's code are not named: what Git ignores, a repository or worktree
// inside, and a module with a buenzli.toml of its own.
func TestDetectorLeavesOutForeignFolders(t *testing.T) {
	root := build(t, map[string]string{
		"go.mod": "module x\n", "buenzli.toml": goConfig, ".claude/rules/glob-table.json": codeRow, ".gitignore": "/out/\n",
		"out/gen/g.go": pkg("gen"), "wt/a/a.go": pkg("a"), "wt/.git": "gitdir: /nowhere\n",
		"sub/go.mod": "module y\n", "sub/buenzli.toml": goConfig, "sub/b/b.go": pkg("b"),
	})
	refreshtest.Git(t, root, "init", "-q")
	_, err := os.Stat(filepath.Join(root, "sub", "b", "b.go"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := codeGlobs(t.Context(), root, MaxEntries)
	silent(t, res, err)
}
