package lintsetup

import (
	stdcmp "cmp"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

const (
	pkgManifest = "[package]\nname = \"p\"\n"
	wsManifest  = "[workspace]\nmembers = [\"*\"]\n"
)

// build writes files below a fresh resolved folder and returns it.
func build(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		write(t, filepath.Join(root, filepath.FromSlash(rel)), body)
	}
	return root
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// gitRepo is build, made a Git repository with every file added.
func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := build(t, files)
	rusttest.Git(t, root, "init", "-q")
	rusttest.Git(t, root, "add", "-A", "-f")
	return root
}

// member is a package of a fake cargo's metadata.
type member struct {
	name string
	dir  string     // below the workspace, "" for its root
	tgts [][]string // kind, source below dir
}

var (
	libTarget = []string{"lib", "src/lib.rs"}
	binTarget = []string{"bin", "src/main.rs"}
)

// fakeCargo answers `cargo --version` and `cargo metadata`.
type fakeCargo struct {
	version    string              // "" = cargo is not there
	members    map[string][]member // by workspace folder
	root       string              // the workspace_root of metadata, "" for the folder asked
	mu         sync.Mutex
	versionsIn []string
}

func (f *fakeCargo) run(_ context.Context, c toolrun.Call) (toolrun.Output, error) {
	if f.version == "" {
		return toolrun.Output{Code: -1}, fmt.Errorf("start: %w", exec.ErrNotFound)
	}
	switch {
	case slices.Equal(c.Args, []string{"--version"}):
		f.mu.Lock()
		f.versionsIn = append(f.versionsIn, c.Dir)
		f.mu.Unlock()
		return toolrun.Output{Stdout: []byte("cargo " + f.version + " (3acc79c0c 2026-11-05)\n")}, nil
	case len(c.Args) > 0 && c.Args[0] == "metadata":
		ms, ok := f.members[c.Dir]
		if !ok {
			return toolrun.Output{Code: 101, Stderr: []byte("error: broken workspace\n")}, nil
		}
		pkgs := []map[string]any{}
		for _, m := range ms {
			dir := filepath.Join(c.Dir, m.dir)
			targets := []map[string]any{}
			for _, tg := range m.tgts {
				targets = append(targets, map[string]any{"name": m.name, "kind": []string{tg[0]}, "src_path": filepath.Join(dir, tg[1])})
			}
			pkgs = append(pkgs, map[string]any{"name": m.name, "manifest_path": filepath.Join(dir, "Cargo.toml"), "targets": targets})
		}
		data, err := json.Marshal(map[string]any{"workspace_root": stdcmp.Or(f.root, c.Dir), "packages": pkgs})
		return toolrun.Output{Stdout: data}, err
	}
	return toolrun.Output{}, fmt.Errorf("unexpected call %q", c.Args)
}

func probe(top string) setup.Probe { return setup.Probe{Start: top, Top: top} }

func TestWorkspaces(t *testing.T) {
	join := func(root string, rels ...string) []string {
		var out []string
		for _, r := range rels {
			out = append(out, filepath.Join(root, r))
		}
		return out
	}
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{"nested below the Git root", map[string]string{"crates/b/Cargo.toml": pkgManifest, "crates/a/Cargo.toml": pkgManifest, "x/notCargo.toml": ""}, []string{"crates/a", "crates/b"}},
		{"members map to their workspace", map[string]string{"ws/Cargo.toml": wsManifest, "ws/a/Cargo.toml": pkgManifest, "ws/b/Cargo.toml": pkgManifest}, []string{"ws"}},
		{"excluded folders", map[string]string{
			"a/Cargo.toml": pkgManifest, "testdata/x/Cargo.toml": pkgManifest, "a/fixtures/x/Cargo.toml": pkgManifest,
			"vendor/x/Cargo.toml": pkgManifest, "a/target/x/Cargo.toml": pkgManifest,
		}, []string{"a"}},
		{"workspace outside the Git root", map[string]string{"a/Cargo.toml": pkgManifest + "workspace = \"../../elsewhere\"\n", "b/Cargo.toml": pkgManifest}, []string{"b"}},
		{"workspace folder without a manifest", map[string]string{"a/Cargo.toml": pkgManifest + "workspace = \"../none\"\n"}, nil},
		{"an existing workspace folder without a manifest", map[string]string{"a/Cargo.toml": pkgManifest + "workspace = \"../docs\"\n", "docs/x.md": ""}, nil},
		{"a vendored crate in a folder of any name", map[string]string{
			"a/Cargo.toml": pkgManifest, "third_party/x/Cargo.toml": pkgManifest, "third_party/x/.cargo-checksum.json": "{}",
		}, []string{"a"}},
		{"the manifest at the Git root with the checksum file", map[string]string{"Cargo.toml": pkgManifest, ".cargo-checksum.json": "{}"}, []string{""}},
		{"fixtures and target outside any workspace", map[string]string{
			"a/Cargo.toml": pkgManifest, "fixtures/x/Cargo.toml": pkgManifest, "target/x/Cargo.toml": pkgManifest,
		}, []string{"a"}},
		{"no Rust", map[string]string{"main.go": "package main\n"}, nil},
		{"a fuzz crate below the workspace", map[string]string{"Cargo.toml": wsManifest, "a/Cargo.toml": pkgManifest, "fuzz/Cargo.toml": wsManifest}, []string{""}},
		{"below a root package", map[string]string{"Cargo.toml": pkgManifest, "examples/x/Cargo.toml": wsManifest, "examples/x/y/Cargo.toml": wsManifest}, []string{""}},
		{"below a workspace in a folder", map[string]string{"b/Cargo.toml": pkgManifest, "a/Cargo.toml": pkgManifest, "a/t/Cargo.toml": wsManifest, "ab/Cargo.toml": pkgManifest}, []string{"a", "ab", "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := gitRepo(t, tc.files)
			got, err := findWorkspaces(t.Context(), root, "")
			if want := join(root, tc.want...); err != nil || !cmp.Equal(got, want) {
				t.Errorf("findWorkspaces(%v) = %q, %v; want %q", tc.files, got, err, want)
			}
		})
	}
	t.Run("an ignored manifest is not found through another file", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a/notCargo.toml": ""})
		write(t, filepath.Join(root, "a", "Cargo.toml"), pkgManifest)
		got, err := findWorkspaces(t.Context(), root, "")
		if err != nil || len(got) != 0 {
			t.Errorf("findWorkspaces(a/notCargo.toml tracked, a/Cargo.toml not) = %q, %v; want none", got, err)
		}
	})
	t.Run("untracked stack root", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"b/Cargo.toml": pkgManifest})
		write(t, filepath.Join(root, "a", "Cargo.toml"), pkgManifest)
		got, err := findWorkspaces(t.Context(), root, filepath.Join(root, "a"))
		if want := join(root, "a", "b"); err != nil || !cmp.Equal(got, want) {
			t.Errorf("findWorkspaces(untracked a) = %q, %v; want %q", got, err, want)
		}
	})
	t.Run("a vendored stack root", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a/Cargo.toml": pkgManifest})
		write(t, filepath.Join(root, "v", "Cargo.toml"), pkgManifest)
		write(t, filepath.Join(root, "v", ".cargo-checksum.json"), "{}")
		got, err := findWorkspaces(t.Context(), root, filepath.Join(root, "v"))
		if want := join(root, "a"); err != nil || !cmp.Equal(got, want) {
			t.Errorf("findWorkspaces(stack root v) = %q, %v; want %q", got, err, want)
		}
	})
	t.Run("vendored manifests do not count to the 200", func(t *testing.T) {
		files := map[string]string{"z/Cargo.toml": pkgManifest}
		for i := range maxManifests {
			dir := fmt.Sprintf("third_party/c%03d/", i)
			files[dir+"Cargo.toml"], files[dir+".cargo-checksum.json"] = pkgManifest, "{}"
		}
		root := gitRepo(t, files)
		got, err := findWorkspaces(t.Context(), root, "")
		if want := join(root, "z"); err != nil || !cmp.Equal(got, want) {
			t.Errorf("findWorkspaces = %q, %v; want %q", got, err, want)
		}
	})
	t.Run("a stack root without Cargo.toml", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a/Cargo.toml": pkgManifest, "docs/x.md": ""})
		got, err := findWorkspaces(t.Context(), root, filepath.Join(root, "docs"))
		if want := join(root, "a"); err != nil || !cmp.Equal(got, want) {
			t.Errorf("findWorkspaces(stack root docs) = %q, %v; want %q", got, err, want)
		}
	})
	t.Run("a tracked stack root past the 200th manifest", func(t *testing.T) {
		files := map[string]string{"ws/Cargo.toml": wsManifest, "z/Cargo.toml": pkgManifest}
		for i := range 201 {
			files[fmt.Sprintf("ws/c%03d/Cargo.toml", i)] = pkgManifest
		}
		root := gitRepo(t, files)
		got, err := findWorkspaces(t.Context(), root, filepath.Join(root, "z"))
		if want := join(root, "ws", "z"); err != nil || !cmp.Equal(got, want) {
			t.Errorf("findWorkspaces(stack root z) = %q, %v; want %q", got, err, want)
		}
	})
	t.Run("many manifests under a large root manifest", func(t *testing.T) {
		var big strings.Builder
		big.WriteString("[workspace]\nmembers = [\"*\"]\n[workspace.metadata]\n")
		for i := range 20000 {
			fmt.Fprintf(&big, "key%05d = \"some value of the key\"\n", i)
		}
		files := map[string]string{"Cargo.toml": big.String()}
		for i := range 120 {
			files[fmt.Sprintf("m%03d/Cargo.toml", i)] = pkgManifest
		}
		root := gitRepo(t, files)
		// One lookup reads the root manifest once; 120 manifests must not cost 120 of those.
		start := time.Now()
		cargoproj.WorkspaceRoot(filepath.Join(root, "m000", "Cargo.toml"), root)
		one := time.Since(start)
		start = time.Now()
		got, err := findWorkspaces(t.Context(), root, "")
		if took, limit := time.Since(start), 30*one+500*time.Millisecond; err != nil || len(got) != 1 || took > limit {
			t.Errorf("findWorkspaces = %d workspaces, %v after %v; want 1 within %v, the root manifest read once", len(got), err, took, limit)
		}
	})
	t.Run("another file ending in Cargo.toml is no manifest", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"a/notCargo.toml": ""})
		write(t, filepath.Join(root, "a", "Cargo.toml"), pkgManifest)
		got, err := findWorkspaces(t.Context(), root, filepath.Join(root, "a"))
		if want := join(root, "a"); err != nil || !cmp.Equal(got, want) {
			t.Errorf("findWorkspaces(a/notCargo.toml tracked) = %q, %v; want %q", got, err, want)
		}
	})
	t.Run("one workspace spelled two ways", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"ws/Cargo.toml": wsManifest, "p/Cargo.toml": pkgManifest + "workspace = \"../link\"\n"})
		if err := os.Symlink("ws", filepath.Join(root, "link")); err != nil {
			t.Skip(err)
		}
		got, err := findWorkspaces(t.Context(), root, "")
		if err != nil || len(got) != 1 {
			t.Errorf("findWorkspaces = %q, %v; want one workspace", got, err)
		}
	})
	t.Run("a workspace above the Git root", func(t *testing.T) {
		above := build(t, map[string]string{"Cargo.toml": wsManifest})
		root := filepath.Join(above, "repo")
		write(t, filepath.Join(root, "a", "Cargo.toml"), pkgManifest+"workspace = \"../..\"\n")
		rusttest.Git(t, root, "init", "-q")
		rusttest.Git(t, root, "add", "-A")
		got, err := findWorkspaces(t.Context(), root, "")
		if err != nil || len(got) != 0 {
			t.Errorf("findWorkspaces(workspace above the Git root) = %q, %v; want none", got, err)
		}
	})
	t.Run("without Git the stack root alone", func(t *testing.T) {
		root := build(t, map[string]string{"a/Cargo.toml": pkgManifest, "b/Cargo.toml": pkgManifest})
		t.Setenv("HOME", filepath.Dir(root))
		got, err := findWorkspaces(t.Context(), "", filepath.Join(root, "a"))
		if want := join(root, "a"); err != nil || !cmp.Equal(got, want) {
			t.Errorf("findWorkspaces(no Git) = %q, %v; want %q", got, err, want)
		}
	})
	for _, tc := range []struct {
		name      string
		n, want   int
		inMembers bool
	}{
		{"21 workspaces", 21, maxWorkspaces, false},
		{"200 manifests are looked at", 205, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{}
			for i := range tc.n {
				dir := fmt.Sprintf("c%03d", i)
				if tc.inMembers {
					dir = "ws/" + dir
				}
				files[dir+"/Cargo.toml"] = pkgManifest
			}
			if tc.inMembers {
				files["ws/Cargo.toml"] = wsManifest
				files["z/Cargo.toml"] = pkgManifest // past the 200th manifest
			}
			root := gitRepo(t, files)
			got, err := findWorkspaces(t.Context(), root, "")
			if err != nil || len(got) != tc.want {
				t.Errorf("findWorkspaces(%d manifests) = %d workspaces, %v; want %d", tc.n, len(got), err, tc.want)
			}
		})
	}
	t.Run("nested workspaces do not count to the 20", func(t *testing.T) {
		files := map[string]string{"a/Cargo.toml": pkgManifest, "b/Cargo.toml": pkgManifest}
		for i := range maxWorkspaces {
			files[fmt.Sprintf("a/n%02d/Cargo.toml", i)] = wsManifest
		}
		root := gitRepo(t, files)
		got, err := findWorkspaces(t.Context(), root, "")
		if want := join(root, "a", "b"); err != nil || !cmp.Equal(got, want) {
			t.Errorf("findWorkspaces(a with %d workspaces below, b) = %q, %v; want %q", maxWorkspaces, got, err, want)
		}
	})
	t.Run("a failing git is an error", func(t *testing.T) {
		root := build(t, map[string]string{"a/Cargo.toml": pkgManifest})
		t.Setenv("GIT_DIR", filepath.Join(root, "nowhere"))
		if got, err := findWorkspaces(t.Context(), root, filepath.Join(root, "a")); err == nil {
			t.Errorf("findWorkspaces(broken git) = %q, nil; want an error", got)
		}
	})
}

// With a Cargo.toml at the stack root the lint item judges that workspace alone; without one (the
// stack is declared at the Git root) it is one offer for the repository. Either way a decline is
// never followed by the next workspace.
func TestLintsTableOffersOnce(t *testing.T) {
	files := map[string]string{
		"a/Cargo.toml": inherit, "b/Cargo.toml": pkgManifest, "c/Cargo.toml": pkgManifest,
		"c/fuzz/Cargo.toml": wsManifest, "c/fuzz/t/Cargo.toml": pkgManifest,
		"m/Cargo.toml": wsManifest, "m/x/Cargo.toml": pkgManifest,
		"out/Cargo.toml":  pkgManifest + "workspace = \"../../elsewhere\"\n",
		"none/Cargo.toml": pkgManifest + "workspace = \"../docs\"\n",
		"docs/x.md":       "",
		// A crate that cargo vendor copied, below no workspace.
		"v/dep/Cargo.toml": pkgManifest, "v/dep/.cargo-checksum.json": "{}",
	}
	for _, tc := range []struct {
		name      string
		stackRoot string // "-" none
		declined  []string
		want      string // the workspace offered, "" for none
		isDecline bool
	}{
		{"its own workspace", "c", nil, "c", false},
		{"its own workspace, declined", "c", []string{"c"}, "c", true},
		{"another one declined", "c", []string{"b"}, "c", false},
		{"its own has the table, a sibling does not", "a", nil, "", false},
		{"a nested workspace", "c/fuzz", nil, "c/fuzz", false},
		{"a member", "m/x", nil, "m", false},
		{"a workspace outside the Git root", "out", nil, "", false},
		{"a workspace folder without a manifest", "none", nil, "", false},
		{"declared: the first with a finding", ".", nil, "b", false},
		{"declared: the first is declined", ".", []string{"b"}, "b", true},
		{"declared: a later one is declined", ".", []string{"m"}, "m", true},
		{"declared: one without a finding is declined", ".", []string{"a"}, "a", true},
		{"no stack root", "-", []string{"c"}, "c", true},
		{"a vendored crate", "v/dep", nil, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := gitRepo(t, files)
			at := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
			elsewhere := filepath.Join(filepath.Dir(root), "elsewhere")
			write(t, filepath.Join(elsewhere, "Cargo.toml"), pkgManifest)
			members := map[string][]member{elsewhere: {{name: "p", tgts: [][]string{libTarget}}}}
			for _, ws := range []string{"a", "b", "c", "c/fuzz", "m", "v/dep"} {
				members[at(ws)] = []member{{name: "p", tgts: [][]string{libTarget}}}
			}
			members[at("c/fuzz")][0].dir, members[at("m")][0].dir = "t", "x"
			p := probe(root)
			p.ItemID = "rust.lints_table"
			if tc.stackRoot != "-" {
				p.StackRoots = map[string]string{"rust": at(tc.stackRoot)}
			}
			p.Declined = func(id, r string) bool {
				return id == p.ItemID && slices.ContainsFunc(tc.declined, func(d string) bool { return at(d) == r })
			}
			res, err := detectors{run: (&fakeCargo{version: "1.100.0", members: members}).run}.lintsTable(t.Context(), p)
			want := setup.Result{}
			if tc.want != "" {
				want = setup.Result{Missing: true, Root: at(tc.want)}
			}
			if tc.want != "" && !tc.isDecline {
				want.Vars = res.Vars
				if res.Vars["workspace"] != at(tc.want) {
					t.Errorf("var workspace = %q, want %q", res.Vars["workspace"], at(tc.want))
				}
			}
			if err != nil || !cmp.Equal(res, want) {
				t.Errorf("lintsTable(stack root %s, declined %q) = %+v, %v; want %+v", tc.stackRoot, tc.declined, res, err, want)
			}
		})
	}
}

// A public fork keeps the checksum file at its Git root: the lint item judges it.
func TestLintsTableAtTheGitRootWithChecksum(t *testing.T) {
	root := gitRepo(t, map[string]string{"Cargo.toml": pkgManifest, ".cargo-checksum.json": "{}"})
	members := map[string][]member{root: {{name: "p", tgts: [][]string{libTarget}}}}
	p := probe(root)
	p.StackRoots = map[string]string{"rust": root}
	res, err := detectors{run: (&fakeCargo{version: "1.100.0", members: members}).run}.lintsTable(t.Context(), p)
	if err != nil || !res.Missing || res.Root != root {
		t.Errorf("lintsTable = %+v, %v; want missing at %s", res, err, root)
	}
}

func TestDetectorsRegistered(t *testing.T) {
	got := Detectors()
	for _, name := range []string{"rust.lints_table", "rust.min_publish_age"} {
		if got[name] == nil {
			t.Errorf("Detectors()[%q] = nil", name)
		}
	}
	if len(got) != 2 {
		t.Errorf("Detectors() has %d entries, want 2", len(got))
	}
}

// snapshot is every file below root with its content and time.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path) // d.Info can hold an old folder time on Windows
		if err != nil {
			return err
		}
		var data []byte
		if d.Type().IsRegular() {
			if data, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		out[path] = fmt.Sprintf("%v %v %s", info.Mode(), info.ModTime().UnixNano(), data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDetectorsReadOnly(t *testing.T) {
	root := gitRepo(t, map[string]string{"ws/Cargo.toml": wsManifest, "ws/a/Cargo.toml": pkgManifest, "ws/a/src/lib.rs": ""})
	ws := filepath.Join(root, "ws")
	d := detectors{run: (&fakeCargo{version: "1.100.0", members: map[string][]member{ws: {{name: "a", dir: "a", tgts: [][]string{libTarget}}}}}).run}
	before := snapshot(t, root)
	for _, tc := range []struct {
		name, at string
		detect   setup.Detector
	}{{"rust.lints_table", ws, d.lintsTable}, {"rust.min_publish_age", root, d.minPublishAge}} {
		res, err := tc.detect(t.Context(), probe(root))
		if err != nil || !res.Missing || res.Root != tc.at {
			t.Errorf("%s = %+v, %v; want missing at %s", tc.name, res, err, tc.at)
		}
	}
	if diff := cmp.Diff(before, snapshot(t, root)); diff != "" {
		t.Errorf("the detectors changed the tree (-before +after):\n%s", diff)
	}
}

// A hanging cargo or git ends the detectors before the shared deadline does.
func TestDetectorsEndInsideTheDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	const deadline = 3 * time.Second
	for _, tool := range []string{"cargo", "git"} {
		for name, detect := range Detectors() {
			t.Run(tool+" "+name, func(t *testing.T) {
				root := gitRepo(t, map[string]string{"a/Cargo.toml": pkgManifest})
				bin := t.TempDir()
				write(t, filepath.Join(bin, tool), "#!/bin/sh\nsleep 30\n")
				if err := os.Chmod(filepath.Join(bin, tool), 0o755); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
				ctx, cancel := context.WithTimeout(t.Context(), deadline)
				defer cancel()
				start := time.Now()
				res, err := detect(ctx, probe(root))
				if took := time.Since(start); err == nil || res.Missing || took >= deadline || ctx.Err() != nil {
					t.Errorf("%s with a hanging %s = %+v, %v after %v; want an error before %v", name, tool, res, err, took, deadline)
				}
			})
		}
	}
}

func TestSkipsAreLogged(t *testing.T) {
	root := gitRepo(t, map[string]string{"a/Cargo.toml": pkgManifest, "a/.cargo/config.toml": "[registry\n"})
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv(cargoproj.LogVariable, log)
	d := detectors{run: (&fakeCargo{version: "1.100.0"}).run}
	for name, detect := range map[string]setup.Detector{"rust.lints_table": d.lintsTable, "rust.min_publish_age": d.minPublishAge} {
		p := probe(root)
		p.ItemID = name
		if res, err := detect(t.Context(), p); res.Missing {
			t.Errorf("%s = %+v, %v; want not missing", name, res, err)
		}
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := json.Marshal(filepath.Join(root, "a"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"rust.lints_table", "rust.min_publish_age", string(workspace)} {
		if !strings.Contains(string(data), want) {
			t.Errorf("log lacks %q:\n%s", want, data)
		}
	}
}

// A file that costs the TOML library too much gives no hit and one log line, and so does one that
// is not TOML; the line names the file and its line and never its text.
func TestRefusedTOMLIsNoHit(t *testing.T) {
	deepKey := strings.Repeat("a.", 32) + "a = 1\n"
	arrays := "a = " + strings.Repeat("[", 200) + strings.Repeat("]", 200) + "\n"
	const broken = "secretkey = secretvalue\n"
	for _, file := range []struct{ name, path, head, item string }{
		{"member manifest", "a/Cargo.toml", pkgManifest, "rust.lints_table"},
		{"cargo configuration", ".cargo/config.toml", "", "rust.min_publish_age"},
	} {
		for _, tc := range []struct{ name, text, want string }{
			{"a key of 33 parts", deepKey, "nested deeper than 32 levels"},
			{"200 open arrays", arrays, "arrays nested deeper than 128 levels"},
			{"not TOML", broken, "not TOML at line "},
		} {
			t.Run(file.name+", "+tc.name, func(t *testing.T) {
				files := map[string]string{"Cargo.toml": wsManifest, "a/Cargo.toml": pkgManifest}
				files[file.path] = tc.text + file.head
				if tc.name == "not TOML" {
					files[file.path] = file.head + tc.text
				}
				root := gitRepo(t, files)
				log := filepath.Join(t.TempDir(), "log")
				t.Setenv(cargoproj.LogVariable, log)
				members := map[string][]member{root: {{name: "a", dir: "a", tgts: [][]string{libTarget}}}}
				d := detectors{run: (&fakeCargo{version: "1.100.0", members: members}).run}
				detect := map[string]setup.Detector{"rust.lints_table": d.lintsTable, "rust.min_publish_age": d.minPublishAge}[file.item]
				p := probe(root)
				p.ItemID = file.item
				if res, err := detect(t.Context(), p); err != nil || res.Missing {
					t.Errorf("%s = %+v, %v; want not missing, nil", file.item, res, err)
				}
				data, err := os.ReadFile(log)
				if err != nil {
					t.Fatal(err)
				}
				if got := string(data); strings.Count(got, "\n") != 1 || !strings.Contains(got, tc.want) || strings.Contains(got, "secret") {
					t.Errorf("log = %q, want one line with %q and no text of the file", got, tc.want)
				}
				// The log is JSON, so a Windows separator stands in it as two backslashes.
				if got := strings.ReplaceAll(string(data), `\\`, "/"); !strings.Contains(got, "/"+file.path) {
					t.Errorf("log = %q, want it to name the file %s", got, file.path)
				}
			})
		}
	}
}
