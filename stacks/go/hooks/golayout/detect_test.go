package golayout

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

const goConfig = "repo = \"https://example.invalid/r.git\"\nref = \"v0.5.0-rc.8\"\nstacks = [\"go\"]\n"

// codeRow is the glob-table.json of a project whose go-errors.md row is the default Code row.
const codeRow = `{"go-errors.md": ["/*.go", "**/internal/**/*.go", "**/cmd/**/*.go", "**/pkg/**/*.go"]}`

// detectTree builds a Go project from files plus buenzli.toml and the table (each skipped when "")
// and runs the detector with Top set to the tree.
func detectTree(t *testing.T, files map[string]string, config, table string) (string, setup.Result, error) {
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
	res, err := detectCodeGlobs(context.Background(), setup.Probe{Start: filepath.Join(root, "auth"), Top: root})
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
	res, err := detectCodeGlobs(context.Background(), setup.Probe{Start: root})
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
	old := detectMaxEntries
	detectMaxEntries = 3
	t.Cleanup(func() { detectMaxEntries = old })
	_, res, err := detectTree(t, hitTree, goConfig, codeRow)
	silent(t, res, err)
}

func TestBraceValuesDoubled(t *testing.T) {
	if got := braces("a{b}c"); got != "a{{b}}c" {
		t.Fatalf("got %q", got)
	}
}

func TestDetectorsRegistered(t *testing.T) {
	if _, ok := Detectors()["go.code_globs"]; !ok || len(Detectors()) != 1 {
		t.Fatalf("got %v", Detectors())
	}
}

func TestModuleRoot(t *testing.T) {
	ctx := context.Background()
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
