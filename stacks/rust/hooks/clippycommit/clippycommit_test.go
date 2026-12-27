package clippycommit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

// The texts are what cargo 1.100.1 and rustup 1.29.4 printed, with the folders written as /w.
const (
	noToolchain  = "error: toolchain '1.70.0-x86_64-unknown-linux-gnu' is not installed\nhelp: run `rustup toolchain install` to install it\n"
	noClippy     = "error: no such command: `clippy`\n\nhelp: view all installed commands with `cargo --list`\n"
	noComponent  = "error: 'cargo-clippy' is not installed for the toolchain '1.100.1-x86_64-unknown-linux-gnu'.\nhelp: run `rustup component add clippy` to install it\n"
	lockMissing  = "error: cannot create the lock file /w/Cargo.lock because --locked was passed to prevent this\nhelp: to generate the lock file without accessing the network, remove the --locked flag and use --offline instead.\n"
	lockOutdated = "error: cannot update the lock file /w/Cargo.lock because --locked was passed to prevent this\nhelp: to generate the lock file without accessing the network, remove the --locked flag and use --offline instead.\n"
	stray        = "error: current package believes it's in a workspace when it's not:\ncurrent:   /w/stray/Cargo.toml\nworkspace: /w/Cargo.toml\n"
	blocking     = "    Blocking waiting for file lock on build directory\n"
	// the build script of a crate from the registry
	scriptOfDependency = "   Compiling foo-sys v1.0.0\nerror: failed to run custom build command for `foo-sys v1.0.0`\n\nCaused by:\n  process didn't exit successfully: `/w/target/debug/build/foo-sys/build_script_build` (exit status: 1)\n  --- stderr\n  no libfoo\n"
	killedCompiler     = "    Checking app v0.1.0 (/w)\nerror: could not compile `app` (lib)\n\nCaused by:\n  process didn't exit successfully: `clippy-driver rustc --crate-name app` (signal: 9, SIGKILL: kill)\n"
)

const (
	unwrap     = "clippy::unwrap_used"
	unwrapText = "used `unwrap()` on an `Option` value"
	seeError   = "Run the command there to see the whole error"
	afterTime  = " The first build in a new worktree is slower than this hook's budget; run once there: "
)

// stillOpen is the line of a commit whose one finding was told before.
const stillOpen = "cargo clippy: 1 finding told before is still open on the lines this commit changes."

// skipLine is the line that tells once why nothing was checked in the project root.
func skipLine(why, fix string) string {
	return "Rust check skipped in the project root: " + why + ". " + fix + ", then the checks resume."
}

// member is a package named name in the folder dir with a target of each of the kinds at its usual
// place.
func member(dir, name string, kinds ...string) cargoproj.Package {
	p := cargoproj.Package{ID: "path+file://" + filepath.ToSlash(dir) + "#" + name + "@0.1.0", Name: name, Version: "0.1.0", Edition: "2024", Manifest: filepath.Join(dir, "Cargo.toml")}
	for _, k := range kinds {
		file := map[string]string{"lib": "src/lib.rs", "bin": "src/main.rs", "test": "tests/it.rs", "example": "examples/ex.rs", "custom-build": "build.rs", "bench": "benches/b.rs"}[k]
		p.Targets = append(p.Targets, cargoproj.Target{Name: targetName(name, k), Kinds: []string{k}, SrcPath: filepath.Join(dir, filepath.FromSlash(file)), Test: k == "lib" || k == "bin" || k == "test"})
	}
	return p
}

func targetName(pkg, kind string) string {
	switch kind {
	case "test":
		return "it"
	case "example":
		return "ex"
	}
	return pkg
}

// stoppedBuild is what cargo's stderr says of each build of the package that the compiler stopped.
func stoppedBuild(name string, builds ...string) string {
	var out strings.Builder
	for _, b := range builds {
		fmt.Fprintf(&out, "error: could not compile `%s` (%s) due to 1 previous error\n", name, b)
	}
	return out.String()
}

// metadataOf is what `cargo metadata` prints for m.
func metadataOf(t *testing.T, m cargoproj.Metadata) []byte {
	t.Helper()
	var packages []map[string]any
	for _, p := range m.Packages {
		var targets []map[string]any
		for _, x := range p.Targets {
			target := map[string]any{"name": x.Name, "kind": x.Kinds, "src_path": x.SrcPath, "test": x.Test}
			if x.NeedsFeatures {
				target["required-features"] = []string{"f"}
			}
			targets = append(targets, target)
		}
		var dependencies []map[string]any
		for _, dir := range p.DependsOn {
			dependencies = append(dependencies, map[string]any{"name": filepath.Base(dir), "path": dir, "kind": nil})
		}
		for _, dir := range p.TestsDependOn {
			dependencies = append(dependencies, map[string]any{"name": filepath.Base(dir), "path": dir, "kind": "dev"})
		}
		packages = append(packages, map[string]any{"id": p.ID, "name": p.Name, "version": p.Version, "edition": p.Edition, "manifest_path": p.Manifest, "targets": targets, "dependencies": dependencies})
	}
	return jsonLine(t, map[string]any{"workspace_root": m.Root, "packages": packages})
}

// lint is a compiler-message about file at line, from the first target of p.
func lint(t *testing.T, p cargoproj.Package, level, code, text, file string, line int) []byte {
	t.Helper()
	return about(t, p, 0, level, code, text, span(file, line, line, 5, nil))
}

// about is a compiler-message from target number i of p; code "" is no code.
func about(t *testing.T, p cargoproj.Package, i int, level, code, text string, spans ...map[string]any) []byte {
	t.Helper()
	m := map[string]any{"level": level, "message": text, "spans": spans}
	if code != "" {
		m["code"] = map[string]any{"code": code}
	}
	return jsonLine(t, map[string]any{"reason": "compiler-message", "package_id": p.ID,
		"target": map[string]any{"kind": p.Targets[i].Kinds, "src_path": p.Targets[i].SrcPath}, "message": m})
}

func artifact(t *testing.T, p cargoproj.Package, i int, test bool) []byte {
	t.Helper()
	return jsonLine(t, map[string]any{"reason": "compiler-artifact", "package_id": p.ID, "profile": map[string]any{"test": test},
		"target": map[string]any{"kind": p.Targets[i].Kinds, "src_path": p.Targets[i].SrcPath}})
}

// built is the artifacts of every build of the packages that the command asks for.
func built(t *testing.T, ps ...cargoproj.Package) (lines [][]byte) {
	t.Helper()
	for _, p := range ps {
		for i, x := range p.Targets {
			if x.NeedsFeatures {
				continue
			}
			if x.Kinds[0] != "test" && x.Kinds[0] != "bench" {
				lines = append(lines, artifact(t, p, i, false))
			}
			if x.Test {
				lines = append(lines, artifact(t, p, i, true))
			}
		}
	}
	return lines
}

func ended(success bool) []byte {
	return fmt.Appendf(nil, `{"reason":"build-finished","success":%t}`, success)
}

// printed is what the stub of Clippy prints and returns.
type printed struct {
	lines [][]byte
	out   cargoproj.Output
	err   error
	after func() // runs when the lines are out
}

// cargoStub is the run function of a test: it records the calls, answers `cargo metadata` for the
// folder of a package from the workspaces and `cargo clippy` from the function.
type cargoStub struct {
	t          *testing.T
	workspaces []cargoproj.Metadata
	metadata   func(cargoproj.Call) (cargoproj.Output, error) // nil: from workspaces
	clippy     func(cargoproj.Call) printed
	calls      []cargoproj.Call
	deadlines  []time.Time
}

func (s *cargoStub) run(ctx context.Context, c cargoproj.Call) (cargoproj.Output, error) {
	s.calls = append(s.calls, c)
	dl, _ := ctx.Deadline()
	s.deadlines = append(s.deadlines, dl)
	if c.Args[0] == "metadata" {
		if s.metadata != nil {
			return s.metadata(c)
		}
		for _, m := range s.workspaces {
			for _, p := range m.Packages {
				if filepath.Dir(p.Manifest) == c.Dir {
					return cargoproj.Output{Stdout: metadataOf(s.t, m)}, nil
				}
			}
		}
		s.t.Errorf("cargo metadata in %s, which is no package", c.Dir)
		return cargoproj.Output{Code: 101}, nil
	}
	if s.clippy == nil {
		s.t.Errorf("cargo %v ran in %s", c.Args, c.Dir)
		return cargoproj.Output{Code: 101}, nil
	}
	p := s.clippy(c)
	for _, l := range p.lines {
		c.Line(l)
	}
	if p.after != nil {
		p.after()
	}
	return p.out, p.err
}

// clippyCalls is the calls of `cargo clippy`.
func (s *cargoStub) clippyCalls() []cargoproj.Call {
	return slices.DeleteFunc(slices.Clone(s.calls), func(c cargoproj.Call) bool { return c.Args[0] != "clippy" })
}

// always answers every Clippy run with p.
func always(p printed) func(cargoproj.Call) printed {
	return func(cargoproj.Call) printed { return p }
}

// failing is a Clippy that ends before the build with stderr.
func failing(stderr string) func(cargoproj.Call) printed {
	return always(printed{out: cargoproj.Output{Code: 101, Stderr: []byte(stderr)}})
}

const old = "fn old() {}\n"

// repo is a Git repository with the files committed; every .rs file of them then gets a second
// line, which is its one changed line.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	for name, content := range files {
		write(t, root, name, content)
	}
	rusttest.Git(t, root, "init", "-q")
	rusttest.Git(t, root, "add", ".")
	rusttest.Git(t, root, "commit", "-qm", "c")
	for name, content := range files {
		if strings.HasSuffix(name, ".rs") {
			write(t, root, name, content+"fn new() {}\n")
		}
	}
	return root
}

// single is a repository of one package app with a changed file for each of the kinds, and its stub.
func single(t *testing.T, kinds ...string) (string, cargoproj.Package, *cargoStub) {
	t.Helper()
	files := map[string]string{"Cargo.toml": pkg}
	for _, x := range member("", "app", kinds...).Targets {
		files[filepath.ToSlash(x.SrcPath)] = old
	}
	root := repo(t, files)
	p := member(root, "app", kinds...)
	return root, p, &cargoStub{t: t, workspaces: []cargoproj.Metadata{{Root: root, Packages: []cargoproj.Package{p}}}}
}

// several is a repository with the workspace of the library packages names, each in its folder
// with a changed src/lib.rs, and its stub.
func several(t *testing.T, names ...string) (string, []cargoproj.Package, *cargoStub) {
	t.Helper()
	files := map[string]string{"Cargo.toml": "[workspace]\n"}
	for _, n := range names {
		files[n+"/Cargo.toml"] = pkg
		files[n+"/src/lib.rs"] = old
	}
	root := repo(t, files)
	var ps []cargoproj.Package
	for _, n := range names {
		ps = append(ps, member(filepath.Join(root, n), n, "lib"))
	}
	return root, ps, &cargoStub{t: t, workspaces: []cargoproj.Metadata{{Root: root, Packages: ps}}}
}

func commit(root, command string) model.Event {
	return model.Event{Kind: model.PreShell, Cwd: root, Root: root, SessionID: "s1", Command: command}
}

// handle runs the hook for a commit in root and returns its context.
func handle(t *testing.T, s *cargoStub, root string, env model.HookEnv) []string {
	t.Helper()
	return handleEvent(t.Context(), t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit -m x"), env)
}

func handleEvent(ctx context.Context, t *testing.T, h hook, ev model.Event, env model.HookEnv) []string {
	t.Helper()
	d, err := h.handle(ctx, ev, env)
	if err != nil || len(d.Block) != 0 {
		t.Fatalf("handle = %+v, %v; want no error and no block", d, err)
	}
	return d.Context
}

func want(t *testing.T, what string, got []string, lines ...string) {
	t.Helper()
	var text []string
	if len(lines) > 0 {
		text = []string{strings.Join(lines, "\n")}
	}
	if diff := cmp.Diff(text, got); diff != "" {
		t.Errorf("%s: context (-want +got):\n%s", what, diff)
	}
}

func logLines(t *testing.T) func() []map[string]any {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rust.log")
	t.Setenv(cargoproj.LogVariable, path)
	return func() []map[string]any {
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		var out []map[string]any
		for line := range strings.Lines(string(data)) {
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("log line %q: %v", line, err)
			}
			out = append(out, rec)
		}
		return out
	}
}

func hasRecord(recs []map[string]any, key string, value any) bool {
	return slices.ContainsFunc(recs, func(r map[string]any) bool { return r[key] == value })
}

func TestCommitBinaryOnly(t *testing.T) {
	root, p, s := single(t, "bin")
	s.clippy = always(printed{lines: append(built(t, p), lint(t, p, "warning", unwrap, unwrapText, "src/main.rs", 2), ended(true))})
	env := model.HookEnv{DataDir: t.TempDir()}
	want(t, "first commit", handle(t, s, root, env), header, "- src/main.rs:2: "+unwrap+": "+unwrapText)
	calls := s.clippyCalls()
	if len(calls) != 1 {
		t.Fatalf("clippy ran %d times, want once", len(calls))
	}
	if diff := cmp.Diff(args([]cargoproj.Package{p}), calls[0].Args); diff != "" || slices.Contains(calls[0].Args, "--lib") {
		t.Errorf("args %q (-want +got):\n%s", calls[0].Args, diff)
	}
	if calls[0].Dir != root || calls[0].Name != "cargo" {
		t.Errorf("ran %s in %s, want cargo in %s", calls[0].Name, calls[0].Dir, root)
	}
	want(t, "second commit", handle(t, s, root, env), stillOpen)
	ev := commit(root, "git commit -m x")
	ev.AgentID = "agent-1"
	if got := handleEvent(t.Context(), t, hook{Seams: cargoproj.Seams{Run: s.run}}, ev, env); len(got) != 1 {
		t.Errorf("other agent = %q, want the finding", got)
	}
}

func TestCommitDoubleOnce(t *testing.T) {
	root, p, s := single(t, "lib")
	l := lint(t, p, "warning", unwrap, unwrapText, "src/lib.rs", 2)
	other := about(t, p, 0, "warning", unwrap, unwrapText, span("src/lib.rs", 2, 2, 40, nil)) // the same text further right
	s.clippy = always(printed{lines: append(built(t, p), l, l, other, ended(true))})
	want(t, "commit", handle(t, s, root, model.HookEnv{}), header, "- src/lib.rs:2: "+unwrap+": "+unwrapText)
}

func TestCommitDependencyFindingDropped(t *testing.T) {
	logs := logLines(t)
	root, p, s := single(t, "lib")
	write(t, root, "dep/src/lib.rs", old)
	rusttest.Git(t, root, "add", "dep")
	rusttest.Git(t, root, "commit", "-qm", "dep", "dep")
	s.clippy = always(printed{lines: append(built(t, p),
		lint(t, p, "warning", unwrap, unwrapText, "dep/src/lib.rs", 1),
		lint(t, p, "warning", unwrap, unwrapText, "src/lib.rs", 1), ended(true))})
	want(t, "commit", handle(t, s, root, model.HookEnv{}))
	if recs := logs(); !hasRecord(recs, "outcome", "checked") || !hasRecord(recs, "dropped", 2.0) {
		t.Errorf("log = %v, want checked with 2 dropped", recs)
	}
}

// A finding over several lines counts when it touches a changed one.
func TestCommitFindingOverLines(t *testing.T) {
	root, p, s := single(t, "lib")
	s.clippy = always(printed{lines: append(built(t, p),
		about(t, p, 0, "warning", "l", "touches", span("src/lib.rs", 1, 2, 1, nil)),
		about(t, p, 0, "warning", "l", "does not", span("src/lib.rs", 3, 9, 1, nil)), ended(true))})
	want(t, "commit", handle(t, s, root, model.HookEnv{}), header, "- src/lib.rs:1: l: touches")
}

func TestCommitNestedWorkspace(t *testing.T) {
	root := repo(t, map[string]string{"Cargo.toml": pkg + "[workspace]\nexclude = [\"nested\"]\n", "src/lib.rs": old,
		"nested/Cargo.toml": pkg + "[workspace]\n", "nested/src/lib.rs": old})
	outer, inner := member(root, "app", "lib"), member(filepath.Join(root, "nested"), "nested", "lib")
	s := &cargoStub{t: t, workspaces: []cargoproj.Metadata{
		{Root: root, Packages: []cargoproj.Package{outer}}, {Root: filepath.Join(root, "nested"), Packages: []cargoproj.Package{inner}}}}
	s.clippy = func(c cargoproj.Call) printed {
		p := outer
		if c.Dir != root {
			p = inner
		}
		return printed{lines: append(built(t, p), lint(t, p, "warning", unwrap, unwrapText, "src/lib.rs", 2), ended(true))}
	}
	want(t, "commit", handle(t, s, root, model.HookEnv{}), header,
		"- nested/src/lib.rs:2: "+unwrap+": "+unwrapText, "- src/lib.rs:2: "+unwrap+": "+unwrapText)
	var dirs []string
	for _, c := range s.clippyCalls() {
		dirs = append(dirs, c.Dir)
	}
	if diff := cmp.Diff([]string{filepath.Join(root, "nested"), root}, dirs); diff != "" {
		t.Errorf("clippy ran in (-want +got):\n%s", diff)
	}
}

// toldOnce checks that the commit tells the line, and a second one of the session nothing.
func toldOnce(t *testing.T, s *cargoStub, root, line string) {
	t.Helper()
	logs := logLines(t)
	env := model.HookEnv{DataDir: t.TempDir()}
	want(t, "first commit", handle(t, s, root, env), line)
	want(t, "second commit", handle(t, s, root, env))
	if recs := logs(); !hasRecord(recs, "outcome", "not_checked") || hasRecord(recs, "outcome", "checked") {
		t.Errorf("log = %v, want not_checked and never checked", recs)
	}
}

func TestCommitNotAMember(t *testing.T) {
	root := repo(t, map[string]string{"Cargo.toml": "[workspace]\n", "stray/Cargo.toml": pkg, "stray/src/lib.rs": old})
	s := &cargoStub{t: t, metadata: func(cargoproj.Call) (cargoproj.Output, error) {
		return cargoproj.Output{Code: 101, Stderr: []byte(stray)}, nil
	}}
	toldOnce(t, s, root, skipLine("stray/Cargo.toml is below a workspace that does not list it", "Add its folder to members or exclude of that workspace"))
	if n := len(s.clippyCalls()); n != 0 {
		t.Errorf("clippy ran %d times, want never", n)
	}
}

const (
	toolchainWhy = "the toolchain rust-toolchain.toml names is not installed (the hooks never download)"
	toolchainFix = "Run rustup toolchain install"
)

func TestCommitToolchainMissing(t *testing.T) {
	line := skipLine(toolchainWhy, toolchainFix)
	t.Run("told by metadata", func(t *testing.T) {
		root, _, s := single(t, "lib")
		s.metadata = func(cargoproj.Call) (cargoproj.Output, error) {
			return cargoproj.Output{Code: 1, Stderr: []byte(noToolchain)}, nil
		}
		toldOnce(t, s, root, line)
	})
	t.Run("told by clippy", func(t *testing.T) {
		root, _, s := single(t, "lib")
		s.clippy = failing(noToolchain)
		toldOnce(t, s, root, line)
	})
	t.Run("told by the other hook", func(t *testing.T) {
		root, _, s := single(t, "lib")
		s.clippy = failing(noToolchain)
		env := model.HookEnv{DataDir: t.TempDir()}
		reported.Open(env.DataDir, "s1", "").Record(t.Context(), []reported.Key{cargoproj.NoticeKey(root, cargoproj.ToolchainMissing, "")})
		want(t, "commit", handle(t, s, root, env))
	})
}

func TestCommitNoCargo(t *testing.T) {
	missing := &exec.Error{Name: "cargo", Err: exec.ErrNotFound}
	line := skipLine("cargo is not on PATH", "Put cargo on PATH")
	root, _, s := single(t, "lib")
	s.metadata = func(cargoproj.Call) (cargoproj.Output, error) { return cargoproj.Output{Code: -1}, missing }
	toldOnce(t, s, root, line)
	root, _, s = single(t, "lib")
	s.clippy = always(printed{out: cargoproj.Output{Code: -1}, err: missing})
	toldOnce(t, s, root, line)
}

func TestCommitNoClippy(t *testing.T) {
	for name, stderr := range map[string]string{"cargo": noClippy, "rustup": noComponent} {
		t.Run(name, func(t *testing.T) {
			root, _, s := single(t, "lib")
			s.clippy = failing(stderr)
			toldOnce(t, s, root, skipLine("Clippy is not installed", "Run rustup component add clippy, or install the system's clippy package (a custom toolchain needs its own)"))
		})
	}
}

func TestCommitLockMissing(t *testing.T) {
	root, _, s := single(t, "lib")
	s.clippy = failing(lockMissing)
	toldOnce(t, s, root, skipLine("Cargo.lock is missing", "Run cargo generate-lockfile"))
}

func TestCommitLockOutdated(t *testing.T) {
	root, _, s := single(t, "lib")
	s.clippy = failing(lockOutdated)
	toldOnce(t, s, root, skipLine("Cargo.lock does not match the manifests", "Run cargo check and commit Cargo.lock"))
}

func TestCommitNotDownloaded(t *testing.T) {
	for name, stderr := range map[string]string{
		"crate": "error: failed to download `itoa v1.0.11`\n\nCaused by:\n  attempting to make an HTTP request, but --offline was specified\n",
		"index": "error: no matching package named `itoa` found\nlocation searched: crates.io index\nrequired by package `app v0.1.0 (/w)`\nnote: offline mode (via `--offline`) can sometimes cause surprising resolution failures\nhelp: if this error is too confusing you may wish to retry without `--offline`\n",
		"git":   "error: failed to get `x` as a dependency of package `app v0.1.0 (/w)`\n\nCaused by:\n  failed to load source for dependency `x`\n\nCaused by:\n  unable to update https://example.com/x\n\nCaused by:\n  can't checkout from 'https://example.com/x': you are in the offline mode (--offline)\n",
	} {
		t.Run(name, func(t *testing.T) {
			root, _, s := single(t, "lib")
			s.clippy = failing(stderr)
			toldOnce(t, s, root, skipLine("a dependency is not downloaded (the hooks never download)", "Run cargo fetch and commit Cargo.lock if it changed"))
		})
	}
}

func TestCommitDoesNotCompile(t *testing.T) {
	root, ps, s := several(t, "app", "top", "web")
	app, web := ps[0], ps[2]
	s.clippy = always(printed{lines: append(built(t, web),
		lint(t, app, "error", "E0308", "mismatched types", "app/src/lib.rs", 4),
		lint(t, web, "warning", unwrap, unwrapText, "web/src/lib.rs", 2), ended(false)),
		out: cargoproj.Output{Code: 101, Stderr: []byte("error: could not compile `app` (lib) due to 1 previous error\n")}})
	env := model.HookEnv{DataDir: t.TempDir()}
	want(t, "first commit", handle(t, s, root, env), header, "- web/src/lib.rs:2: "+unwrap+": "+unwrapText,
		"Not checked (does not compile): app (app/src/lib.rs:4: mismatched types)",
		"Not checked (a crate it depends on was not built): top")
	want(t, "second commit", handle(t, s, root, env), stillOpen)
}

// The place of a compile error may be missing, or lie outside the workspace.
func TestCommitDoesNotCompilePlaces(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "gen.rs")
	for _, tc := range []struct {
		name, text string
		spans      []map[string]any
		want       string
	}{
		{"no place", "linking with `cc` failed", nil, "app (linking with `cc` failed)"},
		{"no text", "", nil, "app"},
		{"an absolute path", "bad", []map[string]any{span(outside, 3, 3, 1, nil)}, "app (" + filepath.ToSlash(outside) + ":3: bad)"},
		{"a name that is no path", "bad", []map[string]any{span("<x macros>", 3, 3, 1, nil)}, "app (<x macros>:3: bad)"},
		{"a name with a line break", "bad", []map[string]any{span("src/a\nb.rs", 3, 3, 1, nil)}, "app (src/a b.rs:3: bad)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, p, s := single(t, "lib")
			s.clippy = always(printed{lines: [][]byte{about(t, p, 0, "error", "", tc.text, tc.spans...), ended(false)}, out: cargoproj.Output{Code: 101}})
			toldOnce(t, s, root, "Not checked (does not compile): "+tc.want)
		})
	}
}

func TestCommitDeniedLint(t *testing.T) {
	root := repo(t, map[string]string{"Cargo.toml": pkg + "[workspace]\n", "src/lib.rs": old, "src/main.rs": old,
		"only/Cargo.toml": pkg, "only/src/lib.rs": old, "top/Cargo.toml": pkg, "top/src/lib.rs": old})
	app := member(root, "app", "lib", "bin", "test")
	only, top := member(filepath.Join(root, "only"), "only", "lib"), member(filepath.Join(root, "top"), "top", "lib")
	s := &cargoStub{t: t, workspaces: []cargoproj.Metadata{{Root: root, Packages: []cargoproj.Package{app, only, top}}}}
	s.clippy = always(printed{lines: [][]byte{
		lint(t, app, "error", unwrap, unwrapText, "src/lib.rs", 2),
		lint(t, only, "error", unwrap, unwrapText, "only/src/lib.rs", 2), ended(false)},
		out: cargoproj.Output{Code: 101, Stderr: []byte(stoppedBuild("app", "lib", "lib test") + stoppedBuild("only", "lib test", "lib"))}})
	env := model.HookEnv{DataDir: t.TempDir()}
	want(t, "first commit", handle(t, s, root, env), header,
		"- only/src/lib.rs:2: "+unwrap+": "+unwrapText, "- src/lib.rs:2: "+unwrap+": "+unwrapText,
		"Not checked (a denied lint stopped the build): app (src/main.rs, tests/it.rs)",
		"Not checked (a crate it depends on was not built): top")
	want(t, "second commit", handle(t, s, root, env), "cargo clippy: 2 findings told before are still open on the lines this commit changes.")
}

// The targets that the command does not ask for are never missed, and a library's test build is a
// build of its own.
func TestCommitTargets(t *testing.T) {
	const line = "Not checked (a crate it depends on was not built): app"
	const left = "Not checked (a target that this check does not build): "
	for _, tc := range []struct {
		name  string
		kinds []string
		edit  func(p *cargoproj.Package)
		drop  int // the build of built that did not happen; -1: none
		want  []string
	}{
		{"all built", []string{"lib", "bin", "test", "example", "bench", "custom-build"}, func(p *cargoproj.Package) {}, -1, []string{left + "benches/b.rs"}},
		{"library", []string{"lib"}, func(p *cargoproj.Package) {}, 0, []string{line}},
		{"test build of the library", []string{"lib"}, func(p *cargoproj.Package) {}, 1, []string{line}},
		{"example", []string{"lib", "example"}, func(p *cargoproj.Package) {}, 2, []string{line}},
		{"test", []string{"lib", "test"}, func(p *cargoproj.Package) {}, 2, []string{line}},
		{"a target with required features", []string{"lib", "bin"}, func(p *cargoproj.Package) { p.Targets[1].NeedsFeatures = true }, -1, []string{left + "src/main.rs"}},
		{"a test that is off", []string{"lib", "test"}, func(p *cargoproj.Package) { p.Targets[1].Test = false }, -1, []string{left + "tests/it.rs"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _, s := single(t, tc.kinds...)
			p := &s.workspaces[0].Packages[0]
			tc.edit(p)
			lines := built(t, *p)
			if tc.drop >= 0 {
				lines = slices.Delete(lines, tc.drop, tc.drop+1)
			}
			other := member(filepath.Join(root, "dep"), "dep", "lib") // a member that did not change
			lines = append(lines, about(t, other, 0, "error", "", "bad"), ended(false))
			s.clippy = always(printed{lines: lines, out: cargoproj.Output{Code: 101}})
			want(t, "commit", handle(t, s, root, model.HookEnv{}), tc.want...)
		})
	}
}

// A message does not say which build stopped, cargo's stderr does: a build that neither succeeded
// nor stopped with errors was not checked.
func TestCommitWhichBuildStopped(t *testing.T) {
	const denied = "Not checked (a denied lint stopped the build): app (src/lib.rs)"
	for name, tc := range map[string]struct {
		stderr  string
		want    []string // of a run that finished
		timeout bool     // app is named when the budget ended
	}{
		"both":             {stoppedBuild("app", "lib", "lib test"), nil, false},
		"the plain one":    {stoppedBuild("app", "lib"), []string{denied}, true},
		"the one of tests": {stoppedBuild("app", "lib test"), []string{denied}, true},
		"of another crate": {stoppedBuild("app2", "lib", "lib test"), []string{denied}, true},
		"said by a script": {"warning: app@0.1.0: " + stoppedBuild("app", "lib") + "  " + stoppedBuild("app", "lib test"), []string{denied}, true},
	} {
		t.Run(name, func(t *testing.T) {
			root, p, s := single(t, "lib")
			l := lint(t, p, "error", unwrap, unwrapText, "src/lib.rs", 2)
			found := []string{header, "- src/lib.rs:2: " + unwrap + ": " + unwrapText}
			s.clippy = always(printed{lines: [][]byte{l, ended(false)}, out: cargoproj.Output{Code: 101, Stderr: []byte(tc.stderr)}})
			want(t, "finished", handle(t, s, root, model.HookEnv{}), append(slices.Clone(found), tc.want...)...)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.clippy = overBudget(cancel, tc.stderr, l)
			got := handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), model.HookEnv{})
			if late := strings.Contains(strings.Join(got, ""), "Not checked (time): app"); late != tc.timeout {
				t.Errorf("over budget = %q, want the package named: %v", got, tc.timeout)
			}
		})
	}
}

// cargo names an integration test and an example by their names: one that stopped is not a target
// that was never reached.
func TestCommitStoppedTestOrExample(t *testing.T) {
	const denied = "Not checked (a denied lint stopped the build): app "
	for _, tc := range []struct{ build, file, left string }{
		{`test "it"`, "tests/it.rs", "(examples/ex.rs)"},
		{`example "ex"`, "examples/ex.rs", "(tests/it.rs)"},
	} {
		t.Run(tc.build, func(t *testing.T) {
			root, p, s := single(t, "lib", "test", "example")
			library := p
			library.Targets = p.Targets[:1]
			lines := append(built(t, library), lint(t, p, "error", unwrap, unwrapText, tc.file, 2), ended(false))
			s.clippy = always(printed{lines: lines, out: cargoproj.Output{Code: 101, Stderr: []byte(stoppedBuild("app", tc.build))}})
			want(t, "commit", handle(t, s, root, model.HookEnv{}), header, "- "+tc.file+":2: "+unwrap+": "+unwrapText, denied+tc.left)
		})
	}
}

// A member behind a symbolic link: the root of a target that needs features is still the changed
// file when the budget ends.
func TestCommitFeaturedRootBehindALink(t *testing.T) {
	root := repo(t, map[string]string{"Cargo.toml": "[workspace]\nmembers = [\"link\"]\n", "real/Cargo.toml": pkg, "real/src/main.rs": old})
	if err := os.Symlink("real", filepath.Join(root, "link")); err != nil {
		t.Skip("cannot make a symbolic link:", err)
	}
	p := member(filepath.Join(root, "link"), "app", "bin")
	p.Targets[0].NeedsFeatures = true
	s := &cargoStub{t: t, metadata: func(cargoproj.Call) (cargoproj.Output, error) {
		return cargoproj.Output{Stdout: metadataOf(t, cargoproj.Metadata{Root: root, Packages: []cargoproj.Package{p}})}, nil
	}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.clippy = overBudget(cancel, "")
	want(t, "commit", handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), model.HookEnv{}),
		"Not checked (time): app in the project root."+afterTime+"cargo clippy --locked -p app@0.1.0 --bins --tests --examples"+continues)
}

// A package may be both: a lint denied in the library, a test that does not compile.
func TestCommitBrokenAndDenied(t *testing.T) {
	root, p, s := single(t, "lib", "test")
	s.clippy = always(printed{lines: [][]byte{lint(t, p, "error", unwrap, unwrapText, "src/lib.rs", 2),
		about(t, p, 1, "error", "E0308", "mismatched types", span("tests/it.rs", 1, 1, 1, nil)), ended(false)}, out: cargoproj.Output{Code: 101}})
	want(t, "commit", handle(t, s, root, model.HookEnv{}), header, "- src/lib.rs:2: "+unwrap+": "+unwrapText,
		"Not checked (does not compile): app (tests/it.rs:1: mismatched types)")
}

// An error in Clippy's configuration is not one of the code.
func TestCommitBrokenConfig(t *testing.T) {
	root, ps, s := several(t, "app", "web")
	for _, name := range []string{"clippy.toml", ".clippy.toml"} {
		at := span(filepath.Join(root, name), 3, 3, 1, nil)
		s.clippy = always(printed{lines: [][]byte{about(t, ps[0], 0, "error", "", "unknown field name", at), about(t, ps[1], 0, "error", "", "unknown field name", at), ended(false)},
			out: cargoproj.Output{Code: 101, Stderr: []byte(stoppedBuild("app", "lib") + stoppedBuild("web", "lib"))}})
		toldOnce(t, s, root, skipLine(name+":3: unknown field name", seeError))
	}
}

// A finding that names several places is told at the first of them that changed.
func TestCommitSeveralPlaces(t *testing.T) {
	root, p, s := single(t, "lib")
	s.clippy = always(printed{lines: append(built(t, p),
		about(t, p, 0, "warning", "unused_imports", "unused imports", span("src/lib.rs", 1, 1, 5, nil), span("src/lib.rs", 2, 2, 5, nil)),
		about(t, p, 0, "warning", "dead_code", "in a macro", span("src/lib.rs", 1, 1, 9, span("src/lib.rs", 2, 2, 1, nil))),
		about(t, p, 0, "warning", "l", "elsewhere", span("src/lib.rs", 1, 1, 5, nil), span("src/lib.rs", 3, 3, 5, nil)), ended(true))})
	want(t, "commit", handle(t, s, root, model.HookEnv{}), header, "- src/lib.rs:2: unused_imports: unused imports", "- src/lib.rs:2: dead_code: in a macro")
}

// A changed file that no build reads is not silent: told where the metadata names it as the root
// of a target, else only logged.
func TestCommitTargetNotBuilt(t *testing.T) {
	logs := logLines(t)
	root, _, s := single(t, "lib", "bench", "bin")
	write(t, root, "benches/util/mod.rs", old)
	p := &s.workspaces[0].Packages[0]
	p.Targets[2].NeedsFeatures = true
	env := model.HookEnv{DataDir: t.TempDir()}
	s.clippy = always(printed{lines: append(built(t, *p), ended(true))})
	want(t, "first commit", handle(t, s, root, env), "Not checked (a target that this check does not build): benches/b.rs, src/main.rs")
	want(t, "second commit", handle(t, s, root, env))
	if recs := logs(); !hasRecord(recs, "file", filepath.Join(root, "benches", "util", "mod.rs")) {
		t.Errorf("log = %v, want the file of no target", recs)
	}
	// Default features may switch the target on: then it was built.
	s.clippy = always(printed{lines: append(built(t, *p), artifact(t, *p, 2, false), artifact(t, *p, 1, true), ended(true))})
	want(t, "built after all", handle(t, s, root, model.HookEnv{}))
}

func TestCommitWarningsDenied(t *testing.T) {
	root, p, s := single(t, "lib")
	s.clippy = always(printed{lines: append(built(t, p), lint(t, p, "warning", unwrap, unwrapText, "src/lib.rs", 2), ended(true)),
		out: cargoproj.Output{Code: 101, Stderr: []byte("error: warnings are denied by `build.warnings` configuration\n")}})
	env := model.HookEnv{DataDir: t.TempDir()}
	want(t, "first commit", handle(t, s, root, env), header, "- src/lib.rs:2: "+unwrap+": "+unwrapText)
	want(t, "second commit", handle(t, s, root, env), stillOpen)
}

// overBudget is a Clippy that the end of the budget stops after the lines.
func overBudget(cancel func(), stderr string, lines ...[]byte) func(cargoproj.Call) printed {
	return always(printed{lines: lines, after: cancel, out: cargoproj.Output{Code: -1, Stderr: []byte(stderr)}, err: context.DeadlineExceeded})
}

func TestCommitLockWait(t *testing.T) {
	for name, tc := range map[string]struct{ stderr, more string }{
		"held":                     {blocking, " Another cargo run held the build lock."},
		"not held":                 {"    Checking app v0.1.0 (/w)\n", ""},
		"said by a build script":   {"warning: app@0.1.0: waiting for file lock\n", ""},
		"held after another line":  {"    Updating x\n" + blocking + "    Checking app v0.1.0 (/w)\n", " Another cargo run held the build lock."},
		"held for the crate cache": {"    Blocking waiting for file lock on package cache\n", " Another cargo run held the build lock."},
	} {
		t.Run(name, func(t *testing.T) {
			root, _, s := single(t, "lib")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.clippy = overBudget(cancel, tc.stderr)
			got := handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), model.HookEnv{})
			want(t, "commit", got, "Not checked (time): app in the project root."+afterTime+
				"cargo clippy --locked -p app@0.1.0 --lib --bins --tests --examples"+continues+tc.more)
		})
	}
}

func TestCommitBudget(t *testing.T) {
	logs := logLines(t)
	root, ps, s := several(t, "app", "broken", "cli", "done")
	app, broken, done := ps[0], ps[1], ps[3]
	env := model.HookEnv{DataDir: t.TempDir()}
	line := "Not checked (time): app, cli in the project root." + afterTime +
		"cargo clippy --locked -p app@0.1.0 -p cli@0.1.0 -p done@0.1.0 --lib --bins --tests --examples" + continues
	run := func() []string {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		lines := append(built(t, done), artifact(t, app, 0, false),
			lint(t, app, "warning", unwrap, unwrapText, "app/src/lib.rs", 2),
			lint(t, broken, "error", "", "bad", "broken/src/lib.rs", 1))
		s.clippy = overBudget(cancel, "", lines...)
		return handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), env)
	}
	want(t, "first commit", run(), header, "- app/src/lib.rs:2: "+unwrap+": "+unwrapText,
		"Not checked (does not compile): broken (broken/src/lib.rs:1: bad)", line)
	want(t, "second commit", run(), line, stillOpen)
	if recs := logs(); !hasRecord(recs, "outcome", "timeout") {
		t.Errorf("log = %v, want a timeout", recs)
	}
}

// Units after the end of the budget are named and not started.
func TestCommitBudgetNextUnit(t *testing.T) {
	root := repo(t, map[string]string{"a/Cargo.toml": pkg, "a/src/lib.rs": old, "b/Cargo.toml": pkg, "b/src/main.rs": old})
	a, b := member(filepath.Join(root, "a"), "a", "lib"), member(filepath.Join(root, "b"), "b", "bin")
	s := &cargoStub{t: t, workspaces: []cargoproj.Metadata{{Root: filepath.Join(root, "a"), Packages: []cargoproj.Package{a}}, {Root: filepath.Join(root, "b"), Packages: []cargoproj.Package{b}}}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.clippy = overBudget(cancel, "")
	got := handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), model.HookEnv{})
	want(t, "commit", got,
		"Not checked (time): a in a."+afterTime+"cargo clippy --locked -p a@0.1.0 --lib --bins --tests --examples"+continues,
		"Not checked (time): b in b."+afterTime+"cargo clippy --locked -p b@0.1.0 --bins --tests --examples"+continues)
	if n := len(s.clippyCalls()); n != 1 {
		t.Errorf("clippy ran %d times, want once", n)
	}
}

// A build that ended just before the budget did is judged by its end.
func TestCommitBudgetAfterTheBuild(t *testing.T) {
	root, ps, s := several(t, "app", "top", "web")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.clippy = overBudget(cancel, stoppedBuild("app", "lib", "lib test"), append(built(t, ps[2]),
		lint(t, ps[0], "error", unwrap, unwrapText, "app/src/lib.rs", 2), ended(false))...)
	want(t, "commit", handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), model.HookEnv{}), header,
		"- app/src/lib.rs:2: "+unwrap+": "+unwrapText, "Not checked (a crate it depends on was not built): top")
}

func TestCommitBudgetBeforeMetadata(t *testing.T) {
	t.Run("file list", func(t *testing.T) {
		root, _, s := single(t, "lib")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		for range 2 {
			got := handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), model.HookEnv{DataDir: t.TempDir()})
			want(t, "commit", got, "Not checked (time): the changed Rust files in the project root.")
		}
		if len(s.calls) != 0 {
			t.Errorf("cargo ran: %v", s.calls)
		}
	})
	t.Run("lines", func(t *testing.T) {
		root, _, s := single(t, "lib", "bin")
		first := true
		h := hook{Seams: cargoproj.Seams{Run: s.run, Clock: func() time.Time {
			if first {
				first = false
				return time.Now()
			}
			return time.Now().Add(time.Hour)
		}}}
		got := handleEvent(t.Context(), t, h, commit(root, "git commit"), model.HookEnv{})
		want(t, "commit", got, "Not checked (time): 2 changed Rust files in the project root.")
		if len(s.calls) != 0 {
			t.Errorf("cargo ran: %v", s.calls)
		}
	})
	t.Run("metadata at its own cap", func(t *testing.T) {
		root, _, s := single(t, "lib")
		s.metadata = func(cargoproj.Call) (cargoproj.Output, error) {
			return cargoproj.Output{Code: -1}, context.DeadlineExceeded
		}
		env := model.HookEnv{DataDir: t.TempDir()}
		for range 2 {
			want(t, "commit", handle(t, s, root, env), "Not checked (time): 1 changed Rust file in the project root.")
		}
		if n := len(s.clippyCalls()); n != 0 {
			t.Errorf("clippy ran %d times, want never", n)
		}
	})
	// What was grouped before is still checked.
	t.Run("metadata of a second workspace", func(t *testing.T) {
		root := repo(t, map[string]string{"a/Cargo.toml": pkg, "a/src/lib.rs": old, "b/Cargo.toml": pkg, "b/src/lib.rs": old})
		a := member(filepath.Join(root, "a"), "a", "lib")
		s := &cargoStub{t: t}
		s.metadata = func(c cargoproj.Call) (cargoproj.Output, error) {
			if filepath.Base(c.Dir) == "a" {
				return cargoproj.Output{Stdout: metadataOf(t, cargoproj.Metadata{Root: c.Dir, Packages: []cargoproj.Package{a}})}, nil
			}
			return cargoproj.Output{Code: -1}, context.DeadlineExceeded
		}
		s.clippy = always(printed{lines: append(built(t, a), lint(t, a, "warning", unwrap, unwrapText, "src/lib.rs", 2), ended(true))})
		want(t, "commit", handle(t, s, root, model.HookEnv{}), header, "- a/src/lib.rs:2: "+unwrap+": "+unwrapText,
			"Not checked (time): 1 changed Rust file in the project root.")
	})
}

// TestCommitDeadline: the option is the deadline of every child, 30 s without it.
func TestCommitDeadline(t *testing.T) {
	for name, tc := range map[string]struct {
		options map[string]any
		want    time.Duration
	}{"default": {nil, 30 * time.Second}, "option": {map[string]any{"budget_ms": json.Number("120000")}, 2 * time.Minute}} {
		t.Run(name, func(t *testing.T) {
			root, p, s := single(t, "lib")
			s.clippy = always(printed{lines: append(built(t, p), ended(true))})
			start := time.Now()
			h := hook{Seams: cargoproj.Seams{Run: s.run, Clock: func() time.Time { return start }}}
			handleEvent(t.Context(), t, h, commit(root, "git commit"), model.HookEnv{Options: model.NewOptions(tc.options)})
			if n := len(s.deadlines); n != 2 || !s.deadlines[1].Equal(start.Add(tc.want)) {
				t.Errorf("deadlines %v from %v, want clippy's after %v", s.deadlines, start, tc.want)
			}
		})
	}
}

func TestCommitLinkedWorktree(t *testing.T) {
	root, _, s := single(t, "lib")
	tree := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-linked")
	rusttest.Git(t, root, "worktree", "add", "-q", tree)
	t.Cleanup(func() { _ = os.RemoveAll(tree) })
	write(t, tree, "src/lib.rs", old+old)
	s.workspaces = []cargoproj.Metadata{{Root: tree, Packages: []cargoproj.Package{member(tree, "app", "lib")}}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.clippy = overBudget(cancel, "")
	got := handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git -C "+filepath.ToSlash(tree)+" commit"), model.HookEnv{})
	want(t, "commit", got, "Not checked (time): app in "+tree+"."+afterTime+"cargo clippy --locked -p app@0.1.0 --lib --bins --tests --examples"+continues)
	if calls := s.clippyCalls(); len(calls) != 1 || calls[0].Dir != tree {
		t.Errorf("clippy calls = %v, want one in %s", calls, tree)
	}
}

func TestCommitBuildScriptFails(t *testing.T) {
	script := func(dir string) string {
		return "   Compiling app v0.1.0 (" + dir + ")\nerror: app@0.1.0: need libfoo\nerror: failed to run custom build command for `app v0.1.0 (" + dir + ")`\n\nCaused by:\n  process didn't exit successfully: `/w/build_script_build` (exit status: 1)\n"
	}
	t.Run("of a dependency", func(t *testing.T) {
		root, _, s := single(t, "lib")
		s.clippy = always(printed{lines: [][]byte{ended(false)}, out: cargoproj.Output{Code: 101, Stderr: []byte(scriptOfDependency)}})
		toldOnce(t, s, root, skipLine("error: failed to run custom build command for `foo-sys v1.0.0` Caused by: process didn't exit successfully: `/w/target/debug/build/foo-sys/build_script_build` (exit status: 1)", seeError))
	})
	t.Run("of the package", func(t *testing.T) {
		root, p, s := single(t, "lib", "custom-build")
		s.clippy = always(printed{lines: [][]byte{artifact(t, p, 1, false), ended(false)}, out: cargoproj.Output{Code: 101, Stderr: []byte(script(root))}})
		toldOnce(t, s, root, "Not checked (does not compile): app (failed to run custom build command: need libfoo)")
	})
	t.Run("without a word of its own", func(t *testing.T) {
		root, _, s := single(t, "lib")
		stderr := strings.Replace(script(root), "error: app@0.1.0: need libfoo\n", "", 1)
		s.clippy = always(printed{lines: [][]byte{ended(false)}, out: cargoproj.Output{Code: 101, Stderr: []byte(stderr)}})
		toldOnce(t, s, root, "Not checked (does not compile): app (failed to run custom build command)")
	})
	// A script that says cargo::error= and exits with 0: cargo names no failed command.
	logged := "   Compiling app v0.1.0\nerror: app@0.1.0: need libfoo\nerror: app@0.1.0: and libbar\nerror: build script logged errors\n"
	t.Run("errors of its own that it logged", func(t *testing.T) {
		root, p, s := single(t, "lib", "custom-build")
		s.clippy = always(printed{lines: [][]byte{artifact(t, p, 1, false), ended(false)}, out: cargoproj.Output{Code: 101, Stderr: []byte(logged)}})
		toldOnce(t, s, root, "Not checked (does not compile): app (failed to run custom build command: need libfoo)")
	})
	t.Run("errors logged by a dependency of another version", func(t *testing.T) {
		root, _, s := single(t, "lib")
		s.clippy = always(printed{lines: [][]byte{ended(false)}, out: cargoproj.Output{Code: 101, Stderr: []byte(strings.ReplaceAll(logged, "app@0.1.0", "app@1.0.0"))}})
		toldOnce(t, s, root, skipLine("error: app@1.0.0: and libbar", seeError))
	})
	t.Run("of a member that another needs", func(t *testing.T) {
		root, ps, s := several(t, "app", "web")
		s.clippy = always(printed{lines: [][]byte{ended(false)}, out: cargoproj.Output{Code: 101, Stderr: []byte(script(filepath.Dir(ps[0].Manifest)))}})
		env := model.HookEnv{DataDir: t.TempDir()}
		want(t, "commit", handle(t, s, root, env), "Not checked (does not compile): app (failed to run custom build command: need libfoo)",
			"Not checked (a crate it depends on was not built): web")
	})
}

// A run that ended in a way that no message explains is never a clean one.
func TestCommitUnknownFailure(t *testing.T) {
	long := "error: " + strings.Repeat("x", 300)
	none := skipLine("the command failed without an error line", seeError)
	for _, tc := range []struct {
		name   string
		answer func(t *testing.T, p cargoproj.Package) printed
		want   string
	}{
		{"cargo's first error line, cut", func(*testing.T, cargoproj.Package) printed {
			return printed{out: cargoproj.Output{Code: 101, Stderr: []byte("warning: w\n\n" + long + "\n")}}
		}, skipLine("error: "+strings.Repeat("x", 192)+"…", seeError)},
		{"killed by a signal before the build", func(*testing.T, cargoproj.Package) printed {
			return printed{out: cargoproj.Output{Code: -1}}
		}, none},
		{"killed by a signal when all was built", func(t *testing.T, p cargoproj.Package) printed {
			return printed{lines: built(t, p), out: cargoproj.Output{Code: -1, Stderr: []byte("    Checking app v0.1.0 (/w)\n")}}
		}, none},
		{"all built, exit 0, no end", func(t *testing.T, p cargoproj.Package) printed {
			return printed{lines: built(t, p)}
		}, none},
		{"exit 0 without a word", func(*testing.T, cargoproj.Package) printed { return printed{} }, none},
		{"cannot start", func(*testing.T, cargoproj.Package) printed {
			return printed{out: cargoproj.Output{Code: -1}, err: errors.New("fork: no memory")}
		}, skipLine("fork: no memory", seeError)},
		{"the compiler killed", func(*testing.T, cargoproj.Package) printed {
			return printed{lines: [][]byte{ended(false)}, out: cargoproj.Output{Code: 101, Stderr: []byte(killedCompiler)}}
		}, skipLine("error: could not compile `app` (lib) Caused by: process didn't exit successfully: `clippy-driver rustc --crate-name app` (signal: 9, SIGKILL: kill)", seeError)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, p, s := single(t, "lib")
			s.clippy = always(tc.answer(t, p))
			toldOnce(t, s, root, tc.want)
		})
	}
	// A package whose own compiler died is not one whose dependency failed.
	t.Run("the compiler killed beside a broken package", func(t *testing.T) {
		root, ps, s := several(t, "app", "web")
		s.clippy = always(printed{lines: [][]byte{lint(t, ps[1], "error", "", "bad", "web/src/lib.rs", 1), ended(false)},
			out: cargoproj.Output{Code: 101, Stderr: []byte(killedCompiler + "error: could not compile `web` (lib) due to 1 previous error\n")}})
		got := handle(t, s, root, model.HookEnv{})
		if len(got) != 1 || !strings.Contains(got[0], "SIGKILL") || !strings.Contains(got[0], "(does not compile): web (") || strings.Contains(got[0], "depends on") {
			t.Errorf("context = %q, want the killed compiler and the broken package", got)
		}
	})
}

// What could not be read of a run is told, and what was read is reported.
func TestCommitPartOfTheOutput(t *testing.T) {
	const line = "Not checked (part of Clippy's output could not be read): app"
	for name, tc := range map[string]struct {
		more []byte
		out  cargoproj.Output
	}{
		"a dropped line":    {nil, cargoproj.Output{StdoutTruncated: true}},
		"an unread message": {[]byte(`{"reason":"compiler-message"}`), cargoproj.Output{}},
	} {
		t.Run(name, func(t *testing.T) {
			root, p, s := single(t, "lib")
			s.clippy = always(printed{lines: append(built(t, p), tc.more, lint(t, p, "warning", unwrap, unwrapText, "src/lib.rs", 2), ended(true)), out: tc.out})
			env := model.HookEnv{DataDir: t.TempDir()}
			want(t, "first commit", handle(t, s, root, env), header, "- src/lib.rs:2: "+unwrap+": "+unwrapText, line)
			want(t, "second commit", handle(t, s, root, env), stillOpen)
		})
	}
	t.Run("too many findings", func(t *testing.T) {
		root, p, s := single(t, "lib")
		lines := built(t, p)
		one := string(lint(t, p, "warning", unwrap, unwrapText, "src/lib.rs", 7777))
		for i := range maxFindings + 1 {
			lines = append(lines, []byte(strings.ReplaceAll(one, "7777", strconv.Itoa(i+3))))
		}
		s.clippy = always(printed{lines: append(lines, ended(true))})
		want(t, "commit", handle(t, s, root, model.HookEnv{}), line)
	})
	t.Run("at the end of the budget", func(t *testing.T) {
		root, ps, s := several(t, "app", "cli")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s.clippy = overBudget(cancel, "", append(built(t, ps[0]), []byte(`{"reason":"compiler-message"}`))...)
		got := handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), model.HookEnv{})
		want(t, "commit", got, line, "Not checked (time): cli in the project root."+afterTime+
			"cargo clippy --locked -p app@0.1.0 -p cli@0.1.0 --lib --bins --tests --examples"+continues)
	})
	// What stderr lost says nothing about a build that the end of the budget stopped.
	t.Run("stderr cut at the end of the budget", func(t *testing.T) {
		root, p, s := single(t, "lib")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s.clippy = always(printed{lines: [][]byte{artifact(t, p, 0, false)}, after: cancel,
			out: cargoproj.Output{Code: -1, StderrTruncated: true}, err: context.DeadlineExceeded})
		got := handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), model.HookEnv{})
		want(t, "commit", got, "Not checked (time): app in the project root."+afterTime+
			"cargo clippy --locked -p app@0.1.0 --lib --bins --tests --examples"+continues)
	})
	t.Run("a package that does not compile", func(t *testing.T) {
		root, p, s := single(t, "lib")
		s.clippy = always(printed{lines: [][]byte{lint(t, p, "error", "", "bad", "src/lib.rs", 1), ended(false)}, out: cargoproj.Output{Code: 101, StdoutTruncated: true}})
		want(t, "commit", handle(t, s, root, model.HookEnv{}), "Not checked (does not compile): app (src/lib.rs:1: bad)")
	})
}

func TestCommitTwelve(t *testing.T) {
	root, p, s := single(t, "lib")
	var lines [][]byte
	for i := range 13 {
		lines = append(lines, lint(t, p, "warning", fmt.Sprintf("l%02d", i), "m", "src/lib.rs", 2))
	}
	s.clippy = always(printed{lines: append(append(built(t, p), lines...), ended(true))})
	env := model.HookEnv{DataDir: t.TempDir()}
	first := handle(t, s, root, env)
	if len(first) != 1 || strings.Count(first[0], "\n- ") != 12 || !strings.HasSuffix(first[0], "\n… and 1 more") {
		t.Errorf("first commit = %q, want 12 findings and 1 more", first)
	}
	want(t, "second commit", handle(t, s, root, env), header, "- src/lib.rs:2: l12: m",
		"cargo clippy: 12 findings told before are still open on the lines this commit changes.")
}

// The count of the open findings does not stand alone while a new finding found no room.
func TestCommitOpenBesideACutFinding(t *testing.T) {
	root, p, s := single(t, "lib")
	old := lint(t, p, "warning", unwrap, unwrapText, "src/lib.rs", 2)
	added := lint(t, p, "warning", "l1", strings.Repeat("m", 200), "src/lib.rs", 2)
	env := model.HookEnv{DataDir: t.TempDir()}
	s.clippy = always(printed{lines: append(built(t, p), old, ended(true))})
	want(t, "first commit", handle(t, s, root, env), header, "- src/lib.rs:2: "+unwrap+": "+unwrapText)
	s.clippy = always(printed{lines: append(built(t, p), old, added, ended(true))})
	narrow := env
	narrow.Budget, narrow.Room = model.Budget{Unit: model.Bytes, Max: 10000}, len(stillOpen)
	want(t, "room for the count only", handle(t, s, root, narrow))
	want(t, "ample room", handle(t, s, root, env), header, "- src/lib.rs:2: l1: "+strings.Repeat("m", 200), stillOpen)
}

func TestCommitNotACommit(t *testing.T) {
	root, _, s := single(t, "lib")
	logs := logLines(t)
	other := commit(root, "git commit")
	other.Kind = model.PostShell
	for _, ev := range []model.Event{commit(root, "git status"), commit(root, "echo git commit"), other} {
		want(t, ev.Command, handleEvent(t.Context(), t, hook{Seams: cargoproj.Seams{Run: s.run}}, ev, model.HookEnv{}))
	}
	if recs := logs(); len(s.calls) != 0 || len(recs) != 0 {
		t.Errorf("calls %v, log %v; want neither", s.calls, recs)
	}
}

func TestCommitOtherFolder(t *testing.T) {
	root, p, s := single(t, "lib")
	s.clippy = always(printed{lines: append(built(t, p), lint(t, p, "warning", unwrap, unwrapText, "src/lib.rs", 2), ended(true))})
	cwd := t.TempDir()
	rel, err := filepath.Rel(cwd, root)
	if err != nil {
		t.Fatal(err)
	}
	rel = filepath.ToSlash(rel)
	for _, command := range []string{"cd " + rel + " && git commit", "git -C " + rel + " commit", "git -C " + filepath.ToSlash(root) + " commit", "cd " + rel + "/src && git commit && git -C .. commit"} {
		t.Run(command, func(t *testing.T) {
			s.calls = nil
			ev := commit(root, command)
			ev.Cwd, ev.Root = cwd, ""
			want(t, "commit", handleEvent(t.Context(), t, hook{Seams: cargoproj.Seams{Run: s.run}}, ev, model.HookEnv{}), header,
				"- "+filepath.Join(root, "src", "lib.rs")+":2: "+unwrap+": "+unwrapText)
			if n := len(s.clippyCalls()); n != 1 {
				t.Errorf("clippy ran %d times, want once", n)
			}
		})
	}
}

func TestCommitNoRustChange(t *testing.T) {
	outside := t.TempDir()
	clean := repo(t, map[string]string{"Cargo.toml": pkg})
	write(t, clean, "notes.txt", "x")
	bare := repo(t, map[string]string{"x.rs": old})
	for name, tc := range map[string]struct{ dir, reason string }{
		"no Rust file":     {clean, "no changed Rust files"},
		"no package":       {bare, "no_package"},
		"not in a Git one": {outside, "not in a Git worktree"},
	} {
		t.Run(name, func(t *testing.T) {
			logs := logLines(t)
			s := &cargoStub{t: t}
			want(t, "commit", handle(t, s, tc.dir, model.HookEnv{}))
			if recs := logs(); len(s.calls) != 0 || !hasRecord(recs, "reason", tc.reason) {
				t.Errorf("calls %v, log %v; want none and the reason %q", s.calls, recs, tc.reason)
			}
		})
	}
}

// Lines that are gone cannot hold a finding, but the package may not compile without them.
func TestCommitOnlyLinesGone(t *testing.T) {
	root, p, s := single(t, "lib")
	write(t, root, "src/lib.rs", "")
	s.clippy = always(printed{lines: [][]byte{lint(t, p, "warning", unwrap, unwrapText, "src/lib.rs", 1),
		lint(t, p, "error", "E0425", "cannot find function `old`", "src/a.rs", 3), ended(false)}, out: cargoproj.Output{Code: 101}})
	want(t, "commit", handle(t, s, root, model.HookEnv{}), "Not checked (does not compile): app (src/a.rs:3: cannot find function `old`)")
}

func TestCommitFailsOpen(t *testing.T) {
	for name, file := range map[string]string{"no list of the changes": ".git/index", "no root": ".git/HEAD"} {
		t.Run(name, func(t *testing.T) {
			root, _, s := single(t, "lib")
			logs := logLines(t)
			write(t, root, file, "damaged")
			want(t, "commit", handle(t, s, root, model.HookEnv{}), "Not checked (git failed): the changed Rust files in the project root.")
			if recs := logs(); len(s.calls) != 0 || !hasRecord(recs, "outcome", "error") {
				t.Errorf("calls %v, log %v; want none and an error", s.calls, recs)
			}
		})
	}
}

// A finding of cargo and a changed file are the same file under another spelling of its folder,
// and a member outside the workspace's folder has absolute names.
func TestCommitPaths(t *testing.T) {
	root, p, s := single(t, "lib")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skip("cannot make a symbolic link:", err)
	}
	line := func(p cargoproj.Package, file string) func(cargoproj.Call) printed {
		return always(printed{lines: append(built(t, p), lint(t, p, "warning", unwrap, unwrapText, file, 2), ended(true))})
	}
	told := []string{header, "- src/lib.rs:2: " + unwrap + ": " + unwrapText}
	s.clippy = line(p, filepath.Join(link, "src", "lib.rs"))
	want(t, "absolute, through a link", handle(t, s, root, model.HookEnv{}), told...)
	s.clippy = line(p, "src/../src/lib.rs")
	want(t, "with a step back", handle(t, s, root, model.HookEnv{}), told...)
	linked := member(link, "app", "lib")
	s.metadata = func(cargoproj.Call) (cargoproj.Output, error) {
		return cargoproj.Output{Stdout: metadataOf(t, cargoproj.Metadata{Root: link, Packages: []cargoproj.Package{linked}})}, nil
	}
	s.clippy = line(linked, "src/lib.rs")
	want(t, "workspace through a link", handle(t, s, root, model.HookEnv{}), told...)
}

// A member that is a link to its folder is the same file under the name that cargo gives it. A
// changed link is not a changed line of the file it names.
func TestCommitLinks(t *testing.T) {
	root := repo(t, map[string]string{"Cargo.toml": "[workspace]\nmembers = [\"link\"]\n", "real/Cargo.toml": pkg, "real/src/lib.rs": old, "real/src/other.rs": old})
	if err := errors.Join(os.Symlink("real", filepath.Join(root, "link")), os.Symlink("other.rs", filepath.Join(root, "real", "src", "z.rs"))); err != nil {
		t.Skip("cannot make a symbolic link:", err)
	}
	p := member(filepath.Join(root, "link"), "app", "lib")
	s := &cargoStub{t: t, metadata: func(cargoproj.Call) (cargoproj.Output, error) {
		return cargoproj.Output{Stdout: metadataOf(t, cargoproj.Metadata{Root: root, Packages: []cargoproj.Package{p}})}, nil
	}}
	s.clippy = always(printed{lines: append(built(t, p),
		lint(t, p, "warning", "l1", "m", "link/src/lib.rs", 2),
		lint(t, p, "warning", "l2", "m", "link/src/z.rs", 1), // an old line of other.rs
		lint(t, p, "warning", "l3", "m", "link/src/z.rs", 2), ended(true))})
	want(t, "commit", handle(t, s, root, model.HookEnv{}), header, "- real/src/lib.rs:2: l1: m", "- real/src/other.rs:2: l3: m")
}

// TestCommitRoomOfTheHarness: for every room the message fits in it, and what it leaves out of the
// lines told once comes with the next run.
func TestCommitRoomOfTheHarness(t *testing.T) {
	root, ps, s := several(t, "app", "broken", "cli", "top")
	app, broken := ps[0], ps[1]
	b := model.Budget{Unit: model.Bytes, Max: 100000}
	examine := func(timeout bool) *run {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		lines := append(built(t, app), lint(t, app, "warning", "l1", "ü", "app/src/lib.rs", 2), lint(t, app, "warning", "l2", "m", "app/src/lib.rs", 2),
			lint(t, broken, "error", "", "bad", "broken/src/lib.rs", 1))
		if s.clippy = overBudget(cancel, "", lines...); !timeout {
			s.clippy = always(printed{lines: append(lines, ended(false)), out: cargoproj.Output{Code: 101}})
		}
		return hook{Seams: cargoproj.Seams{Run: s.run}}.examine(ctx, commit(root, "git commit"), model.HookEnv{}, []string{root}, time.Minute)
	}
	late, finished := examine(true), examine(false)
	tell := func(r *run, dataDir string, room int) string {
		return strings.Join(r.decision(t.Context(), model.HookEnv{DataDir: dataDir, Budget: b, Room: room}).Context, "\n\n")
	}
	whole := tell(late, "", 100000)
	if !strings.Contains(whole, "l2: m\nNot checked (does not compile)") || !strings.Contains(whole, "\nNot checked (time): cli, top") {
		t.Fatalf("with room = %q, want findings, the broken package and the time line", whole)
	}
	short := "Not checked (time): 4 changed Rust files in the project root."
	for name, r := range map[string]*run{"over budget": late, "finished": finished} {
		for room := 0; room <= b.Len(whole); room += 5 {
			dataDir := t.TempDir()
			first := tell(r, dataDir, room)
			if b.Len(first) > room {
				t.Fatalf("%s, room %d: %d used by %q", name, room, b.Len(first), first)
			}
			if r == late && room >= len(short) && !strings.Contains(first, "Not checked (time)") {
				t.Errorf("%s, room %d: %q lacks the time line", name, room, first)
			}
			second := tell(finished, dataDir, 100000)
			for _, part := range []string{"l1: ü", "l2: m", "broken (broken/src/lib.rs:1: bad)"} {
				if strings.Contains(first, part) == strings.Contains(second, part) {
					t.Errorf("%s, room %d: %q is not told exactly once:\n%s\n---\n%s", name, room, part, first, second)
				}
			}
		}
	}
	if got := tell(late, "", b.Len(whole)); got != whole {
		t.Errorf("with just enough room = %q, want all of it", got)
	}
}

// Of two lines with room for one, the other is told by the next run.
func TestCommitCutNoticeComesLater(t *testing.T) {
	root := repo(t, map[string]string{"a/Cargo.toml": pkg, "a/src/lib.rs": old, "b/Cargo.toml": pkg, "b/src/lib.rs": old})
	s := &cargoStub{t: t, metadata: func(cargoproj.Call) (cargoproj.Output, error) {
		return cargoproj.Output{Code: 1, Stderr: []byte(lockMissing)}, nil
	}}
	env := model.HookEnv{DataDir: t.TempDir(), Budget: model.Budget{Unit: model.Bytes, Max: 10000}, Room: 150}
	for _, dir := range []string{"a", "b"} {
		want(t, "commit", handle(t, s, root, env), "Rust check skipped in "+dir+": Cargo.lock is missing. Run cargo generate-lockfile, then the checks resume.")
	}
	want(t, "third commit", handle(t, s, root, env))
}

// A list of packages is cut as the findings are, and goes on in the next run.
func TestCommitManyPackages(t *testing.T) {
	var names []string
	for i := range 14 {
		names = append(names, fmt.Sprintf("p%02d", i))
	}
	root, ps, s := several(t, names...)
	var lines [][]byte
	for _, p := range ps {
		lines = append(lines, about(t, p, 0, "error", "", ""))
	}
	s.clippy = always(printed{lines: append(lines, ended(false)), out: cargoproj.Output{Code: 101}})
	env := model.HookEnv{DataDir: t.TempDir()}
	want(t, "first commit", handle(t, s, root, env), "Not checked (does not compile): "+strings.Join(names[:12], ", ")+", … and 2 more")
	want(t, "second commit", handle(t, s, root, env), "Not checked (does not compile): p12, p13")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.clippy = overBudget(cancel, "")
	got := handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), env)
	if len(got) != 1 || !strings.HasPrefix(got[0], "Not checked (time): "+strings.Join(names[:12], ", ")+", … and 2 more in the project root.") || !strings.Contains(got[0], "-p p13@0.1.0 ") {
		t.Errorf("over budget = %q, want 12 names, the count and the whole command", got)
	}
}

// TestCommitRecordedAfterTheBudget: what a run over the budget told is not told again.
func TestCommitRecordedAfterTheBudget(t *testing.T) {
	root, p, s := single(t, "lib")
	env := model.HookEnv{DataDir: t.TempDir()}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.clippy = overBudget(cancel, "", append(built(t, p), lint(t, p, "warning", unwrap, unwrapText, "src/lib.rs", 2))...)
	want(t, "over budget", handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), env), header, "- src/lib.rs:2: "+unwrap+": "+unwrapText)
	s.clippy = always(printed{lines: append(built(t, p), lint(t, p, "warning", unwrap, unwrapText, "src/lib.rs", 2), ended(true))})
	want(t, "next commit", handle(t, s, root, env), stillOpen)
}

// featured is the metadata of the stub with the features and dependencies of its first package and
// the features that its targets of a kind need.
func featured(t *testing.T, s *cargoStub, features map[string][]string, required map[string]string) func(cargoproj.Call) (cargoproj.Output, error) {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(metadataOf(t, s.workspaces[0]), &doc); err != nil {
		t.Fatal(err)
	}
	p := doc["packages"].([]any)[0].(map[string]any)
	p["features"] = features
	for _, x := range p["targets"].([]any) {
		x := x.(map[string]any)
		if f, ok := required[x["kind"].([]any)[0].(string)]; ok {
			x["required-features"] = []string{f}
		}
	}
	out := jsonLine(t, doc)
	return func(cargoproj.Call) (cargoproj.Output, error) { return cargoproj.Output{Stdout: out}, nil }
}

// A target whose features are on without a flag is one that cargo builds: an unbuilt one is told.
func TestCommitFeaturesOnByDefault(t *testing.T) {
	for name, features := range map[string]map[string][]string{
		"named":   {"default": {"cli"}, "cli": {}},
		"a chain": {"default": {"a"}, "a": {"b"}, "b": {"cli"}, "cli": {}},
	} {
		t.Run(name, func(t *testing.T) {
			root, p, s := single(t, "lib", "bin")
			s.metadata = featured(t, s, features, map[string]string{"bin": "cli"})
			denied := lint(t, p, "error", unwrap, unwrapText, "src/lib.rs", 2)
			found := []string{header, "- src/lib.rs:2: " + unwrap + ": " + unwrapText}
			s.clippy = always(printed{lines: [][]byte{denied, ended(false)}, out: cargoproj.Output{Code: 101, Stderr: []byte(stoppedBuild("app", "lib", "lib test"))}})
			want(t, "denied", handle(t, s, root, model.HookEnv{}), append(found, "Not checked (a denied lint stopped the build): app (src/main.rs)")...)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.clippy = overBudget(cancel, "", artifact(t, p, 0, false), artifact(t, p, 0, true))
			got := handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), model.HookEnv{})
			want(t, "over budget", got, "Not checked (time): app in the project root."+afterTime+
				"cargo clippy --locked -p app@0.1.0 --lib --bins --tests --examples"+continues)
		})
	}
}

// Another selected package may switch features on: a target that cargo then built, or tried to, is
// not one that this check does not build.
func TestCommitBuiltThoughNotExpected(t *testing.T) {
	root, _, s := single(t, "lib", "bin")
	write(t, root, "src/cli.rs", old)
	p := &s.workspaces[0].Packages[0]
	p.Targets[1].NeedsFeatures = true
	lib := [][]byte{artifact(t, *p, 0, false), artifact(t, *p, 0, true)}
	denied := about(t, *p, 1, "error", unwrap, unwrapText, span("src/cli.rs", 1, 1, 5, nil))
	found := []string{header, "- src/cli.rs:1: " + unwrap + ": " + unwrapText}
	s.clippy = always(printed{lines: append(slices.Clone(lib), denied, ended(false)),
		out: cargoproj.Output{Code: 101, Stderr: []byte(stoppedBuild("app", `bin "app"`, `bin "app" test`))}})
	want(t, "a denied lint in a module of it", handle(t, s, root, model.HookEnv{}), found...)
	s.clippy = always(printed{lines: append(slices.Clone(lib), ended(false)),
		out: cargoproj.Output{Code: 101, Stderr: []byte(stoppedBuild("app", `bin "app" test`))}})
	want(t, "stopped", handle(t, s, root, model.HookEnv{}))
	s.clippy = always(printed{lines: append(slices.Clone(lib), ended(false)),
		out: cargoproj.Output{Code: 101, Stderr: []byte(stoppedBuild("app", `bin "app"`))}})
	want(t, "the plain build stopped", handle(t, s, root, model.HookEnv{}))
	s.clippy = always(printed{lines: append(slices.Clone(lib), lint(t, *p, "error", unwrap, unwrapText, "src/lib.rs", 2), ended(false)),
		out: cargoproj.Output{Code: 101, Stderr: []byte("error: could not compile `app` (bin \"app\")\n")}})
	got := handle(t, s, root, model.HookEnv{})
	if len(got) != 1 || !strings.Contains(got[0], "Rust check skipped in the project root: error: could not compile `app` (bin") {
		t.Errorf("the compiler killed beside a denied lint = %q, want it told", got)
	}
	s.clippy = always(printed{lines: append(slices.Clone(lib), ended(false)),
		out: cargoproj.Output{Code: 101, Stderr: []byte("error: could not compile `app` (bin \"app\")\n")}})
	got = handle(t, s, root, model.HookEnv{})
	if len(got) != 1 || !strings.HasPrefix(got[0], "Rust check skipped in the project root: error: could not compile `app` (bin") {
		t.Errorf("the compiler killed = %q, want it told", got)
	}
}

// When the run did not finish, a target that needs features may still have been one that cargo
// builds: with a changed root file its package is not checked.
func TestCommitFeaturedRootAtTheDeadline(t *testing.T) {
	for name, tc := range map[string]struct {
		changed bool
		want    []string
	}{
		"changed": {true, []string{"Not checked (time): app in the project root." + afterTime +
			"cargo clippy --locked -p app@0.1.0 --lib --bins --tests --examples" + continues}},
		"unchanged": {false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			root, _, s := single(t, "lib", "bin")
			p := &s.workspaces[0].Packages[0]
			p.Targets[1].NeedsFeatures = true
			if !tc.changed {
				rusttest.Git(t, root, "checkout", "-q", "--", "src/main.rs")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.clippy = overBudget(cancel, "", built(t, *p)...)
			want(t, "commit", handleEvent(ctx, t, hook{Seams: cargoproj.Seams{Run: s.run}}, commit(root, "git commit"), model.HookEnv{}), tc.want...)
		})
	}
}

// A bench with `test` is built by --tests.
func TestCommitBenchWithTests(t *testing.T) {
	root, _, s := single(t, "lib", "bench")
	p := &s.workspaces[0].Packages[0]
	p.Targets[1].Test = true
	s.clippy = always(printed{lines: append(built(t, *p), ended(true))})
	want(t, "built", handle(t, s, root, model.HookEnv{}))
	lib := [][]byte{artifact(t, *p, 0, false), artifact(t, *p, 0, true)}
	s.clippy = always(printed{lines: append(slices.Clone(lib), lint(t, *p, "error", unwrap, unwrapText, "src/lib.rs", 2), ended(false)),
		out: cargoproj.Output{Code: 101}})
	want(t, "not reached", handle(t, s, root, model.HookEnv{}), header, "- src/lib.rs:2: "+unwrap+": "+unwrapText,
		"Not checked (a denied lint stopped the build): app (benches/b.rs)")
	s.clippy = always(printed{lines: append(slices.Clone(lib), ended(false)),
		out: cargoproj.Output{Code: 101, Stderr: []byte(stoppedBuild("app", `bench "app"`))}})
	want(t, "stopped by errors", handle(t, s, root, model.HookEnv{}))
}

// A file that a message named was read, wherever it lies.
func TestCommitNamedFileIsRead(t *testing.T) {
	logs := logLines(t)
	root := repo(t, map[string]string{"app/Cargo.toml": pkg, "app/src/lib.rs": old, "app/shared/s.rs": old, "app/shared/broken.rs": old, "app/shared/no.rs": old})
	p := member(filepath.Join(root, "app"), "app", "lib")
	s := &cargoStub{t: t, workspaces: []cargoproj.Metadata{{Root: filepath.Join(root, "app"), Packages: []cargoproj.Package{p}}}}
	s.clippy = always(printed{lines: append(built(t, p), lint(t, p, "warning", unwrap, unwrapText, "src/../shared/s.rs", 1),
		lint(t, p, "error", "", "bad", "shared/broken.rs", 1), ended(true))})
	handle(t, s, root, model.HookEnv{})
	write(t, root, "app/linked/l.rs", old)
	if err := os.Symlink("linked", filepath.Join(root, "app", "through")); err != nil {
		t.Log("cannot make a symbolic link:", err)
	} else {
		s.clippy = always(printed{lines: append(built(t, p), lint(t, p, "warning", unwrap, unwrapText, "src/../shared/s.rs", 1),
			lint(t, p, "error", "", "bad", "shared/broken.rs", 1), lint(t, p, "warning", unwrap, unwrapText, "through/l.rs", 1), ended(true))})
		logs = logLines(t)
		handle(t, s, root, model.HookEnv{})
	}
	var unread []any
	for _, r := range logs() {
		if r["detail"] == "below no target that was built" {
			unread = append(unread, r["file"])
		}
	}
	if diff := cmp.Diff([]any{filepath.Join(root, "app", "shared", "no.rs")}, unread); diff != "" {
		t.Errorf("logged as not read (-want +got):\n%s", diff)
	}
}

// Only what a cut stream may have held counts as not read.
func TestCommitCutStream(t *testing.T) {
	const line = "Not checked (part of Clippy's output could not be read): app"
	for name, tc := range map[string]struct {
		out     cargoproj.Output
		success bool
		drop    bool // one build has no artifact
		want    []string
	}{
		"stderr of a success":                 {cargoproj.Output{StderrTruncated: true}, true, false, nil},
		"stderr of a success, a build unseen": {cargoproj.Output{StderrTruncated: true}, true, true, nil},
		"stderr of a failure, all built":      {cargoproj.Output{Code: 101, StderrTruncated: true}, false, false, nil},
		"stderr of a failure, a build unseen": {cargoproj.Output{Code: 101, StderrTruncated: true}, false, true, []string{line}},
		"stdout of a success":                 {cargoproj.Output{StdoutTruncated: true}, true, false, []string{line}},
		"stdout of a failure, a build unseen": {cargoproj.Output{Code: 101, StdoutTruncated: true}, false, true, []string{line}},
	} {
		t.Run(name, func(t *testing.T) {
			root, p, s := single(t, "lib")
			lines := built(t, p)
			if tc.drop {
				lines = lines[1:]
			}
			s.clippy = always(printed{lines: append(lines, ended(tc.success)), out: tc.out})
			want(t, "commit", handle(t, s, root, model.HookEnv{}), tc.want...)
		})
	}
}

// A run that says it succeeded has built what it was asked to, whatever the artifacts say.
func TestCommitSuccessWithoutAnArtifact(t *testing.T) {
	root, p, s := single(t, "lib")
	s.clippy = always(printed{lines: append(built(t, p)[1:], ended(true))})
	want(t, "commit", handle(t, s, root, model.HookEnv{}))
}

func TestBrokenPackages(t *testing.T) {
	app := member(filepath.FromSlash("/w/app"), "app", "lib", "custom-build")
	dir := filepath.Dir(app.Manifest)
	built := func(i int, test bool) map[targetKey]bool {
		return map[targetKey]bool{{app.ID, app.Targets[i].SrcPath, test}: true}
	}
	failed := func(name, dir string) string {
		return "error: failed to run custom build command for `" + name + " v0.1.0 (" + dir + ")`\n"
	}
	said := finding{Text: "compile error"}
	const logged = "error: build script logged errors\n"
	for name, tc := range map[string]struct {
		broken map[string]finding
		stderr string
		want   string // the text of app's error, "" for none
	}{
		"the script":                   {nil, "error: app@0.1.0: first\nerror: app@0.1.0: second\n" + failed("app", dir), "failed to run custom build command: first"},
		"a message told it":            {map[string]finding{app.ID: said}, failed("app", dir), "compile error"},
		"another line with a colon":    {nil, "warning: x: y\n" + failed("app", dir), "failed to run custom build command"},
		"another error with a colon":   {nil, "error: x: y\n" + failed("app", dir), "failed to run custom build command"},
		"logged errors":                {nil, "error: app@0.1.0: first\n" + logged, "failed to run custom build command: first"},
		"logged errors, CRLF":          {nil, "error: app@0.1.0: first\r\nerror: build script logged errors\r\n", "failed to run custom build command: first"},
		"its line without cargo's":     {nil, "error: app@0.1.0: first\n", ""},
		"cargo's line without its own": {nil, logged, ""},
		"logged by another version":    {nil, "error: app@0.1.01: first\nerror: app@10.1.0: first\n" + logged, ""},
		"another line with the folder": {nil, "note: `app v0.1.0 (" + dir + ")`\n", ""},
		"a package with a longer name": {nil, failed("app-sys", dir), ""},
		"the same name elsewhere":      {nil, failed("app", filepath.FromSlash("/other/app")), ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := brokenPackages(unit{pkgs: []cargoproj.Package{app}}, result{broken: tc.broken}, tc.stderr)
			if got[app.ID].Text != tc.want || len(got) != min(1, len(tc.want)) {
				t.Errorf("brokenPackages = %v, want the text %q", got, tc.want)
			}
		})
	}
	t.Run("errors logged under the name and version of a package that was built", func(t *testing.T) {
		// A crate of a registry may have both: cargo compiles a package only after its build script
		// ended well.
		const stderr = "error: app@0.1.0: first\n" + logged
		for name, tc := range map[string]struct {
			seen   map[targetKey]bool
			stderr string
			broken bool
		}{
			"its library":                {built(0, false), stderr, false},
			"its tests":                  {built(0, true), stderr, false},
			"only its build script":      {built(1, false), stderr, true},
			"and cargo names its script": {built(0, false), stderr + failed("app", dir), true},
		} {
			got := brokenPackages(unit{pkgs: []cargoproj.Package{app}}, result{seen: tc.seen}, tc.stderr)
			if _, ok := got[app.ID]; ok != tc.broken {
				t.Errorf("%s: brokenPackages = %v, want the package broken: %t", name, got, tc.broken)
			}
		}
	})
}

// A file that is the root of a built target and of one that is left out is read, whatever their
// order; files and roots are compared with their links resolved.
func TestCheckTargetsSharedRootsAndLinks(t *testing.T) {
	root := t.TempDir()
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	write(t, root, "src/shared.rs", old)
	write(t, root, "benches/b.rs", old)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skip("cannot make a symbolic link:", err)
	}
	target := func(dir, file string, off bool) cargoproj.Target {
		return cargoproj.Target{Name: "x", Kinds: []string{"bin"}, SrcPath: filepath.Join(dir, filepath.FromSlash(file)), NeedsFeatures: off}
	}
	on, off := target(root, "src/shared.rs", false), target(root, "src/shared.rs", true)
	for name, tc := range map[string]struct {
		targets []cargoproj.Target
		file    string
		want    []string
	}{
		"built first":             {[]cargoproj.Target{on, off}, filepath.Join(root, "src", "shared.rs"), nil},
		"left out first":          {[]cargoproj.Target{off, on}, filepath.Join(root, "src", "shared.rs"), nil},
		"a root through a link":   {[]cargoproj.Target{target(link, "benches/b.rs", true)}, filepath.Join(root, "benches", "b.rs"), []string{"benches/b.rs"}},
		"a file through the link": {[]cargoproj.Target{target(root, "benches/b.rs", true)}, filepath.Join(link, "benches", "b.rs"), []string{"b.rs"}},
	} {
		t.Run(name, func(t *testing.T) {
			p := cargoproj.Package{ID: "p", Name: "app", Targets: tc.targets}
			r := &run{ev: model.Event{Cwd: root}, packages: map[cargoproj.Reason][]item{}}
			r.checkTargets(t.Context(), unit{meta: cargoproj.Metadata{Root: root}, pkgs: []cargoproj.Package{p}, files: []string{tc.file}}, answer{})
			var got []string
			for _, i := range r.packages[targetNotBuilt] {
				got = append(got, filepath.Base(i.text))
			}
			var want []string
			for _, w := range tc.want {
				want = append(want, filepath.Base(w))
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("told (-want +got):\n%s", diff)
			}
		})
	}
}

// The files of which the changed lines were not looked up in time are counted, not those before.
func TestCommitBudgetAtTheSecondFile(t *testing.T) {
	root, p, s := single(t, "lib", "bin")
	s.clippy = always(printed{lines: append(built(t, p), ended(true))})
	calls := 0
	h := hook{Seams: cargoproj.Seams{Run: s.run, Clock: func() time.Time {
		if calls++; calls <= 2 { // the deadline, and the first file
			return time.Now()
		}
		return time.Now().Add(time.Hour)
	}}}
	got := handleEvent(t.Context(), t, h, commit(root, "git commit"), model.HookEnv{})
	want(t, "commit", got, "Not checked (time): 1 changed Rust file in the project root.")
}

// failingGit puts a git first on PATH that ends with exit 128 when arg is one of its arguments.
func failingGit(t *testing.T, arg string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake git is a shell script")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\" " + arg + " \"*) exit 128;; esac\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(filepath.ListSeparator)+os.Getenv("PATH"))
}

// A git that fails is told once per agent, with the files it failed for, or with the worktree when it
// could not list them.
func TestCommitGitFails(t *testing.T) {
	for name, tc := range map[string]struct{ sub, want string }{
		"on the lines": {"-U0", "Not checked (git failed): src/lib.rs"},
		"on the list":  {"--numstat", "Not checked (git failed): the changed Rust files in the project root."},
	} {
		t.Run(name, func(t *testing.T) {
			root, _, s := single(t, "lib")
			failingGit(t, tc.sub)
			env := model.HookEnv{DataDir: t.TempDir()}
			want(t, "first commit", handle(t, s, root, env), tc.want)
			want(t, "second commit", handle(t, s, root, env))
			if len(s.calls) != 0 {
				t.Errorf("cargo ran: %v", s.calls)
			}
		})
	}
}

// Crates that `cargo vendor` copied are not the project's: nothing of them is looked up or
// checked, and one log line counts their files.
func TestCommitVendored(t *testing.T) {
	setup := func(t *testing.T) (string, *cargoStub) {
		t.Helper()
		files := map[string]string{"Cargo.toml": pkg, "src/lib.rs": old}
		for _, crate := range []string{"third_party/a/", "third_party/b/"} {
			files[crate+"Cargo.toml"] = pkg
			files[crate+".cargo-checksum.json"] = "{}"
			files[crate+"src/lib.rs"] = old
		}
		root := repo(t, files)
		p := member(root, "app", "lib")
		s := &cargoStub{t: t, workspaces: []cargoproj.Metadata{{Root: root, Packages: []cargoproj.Package{p}}}}
		s.clippy = always(printed{lines: append(built(t, p), lint(t, p, "warning", unwrap, unwrapText, "src/lib.rs", 2), ended(true))})
		return root, s
	}
	vendored := func(recs []map[string]any) (out []any) {
		for _, r := range recs {
			if r["reason"] == "vendored" {
				out = append(out, r["files"])
			}
		}
		return out
	}
	t.Run("beside the project's files", func(t *testing.T) {
		root, s := setup(t)
		logs := logLines(t)
		want(t, "commit", handle(t, s, root, model.HookEnv{}), header, "- src/lib.rs:2: "+unwrap+": "+unwrapText)
		if diff := cmp.Diff([]any{2.0}, vendored(logs())); diff != "" {
			t.Errorf("vendored files in the log (-want +got):\n%s", diff)
		}
	})
	t.Run("alone", func(t *testing.T) {
		root, s := setup(t)
		rusttest.Git(t, root, "checkout", "-q", "--", "src/lib.rs")
		want(t, "commit", handle(t, s, root, model.HookEnv{}))
		if len(s.calls) != 0 {
			t.Errorf("cargo ran: %v", s.calls)
		}
	})
	// A public fork keeps the checksum file at its Git root.
	t.Run("at the Git root", func(t *testing.T) {
		root, s := setup(t)
		write(t, root, ".cargo-checksum.json", "{}")
		rep := explain.New()
		want(t, "commit", handle(t, s, root, model.HookEnv{}), header, "- src/lib.rs:2: "+unwrap+": "+unwrapText)
		handle(t, s, root, model.HookEnv{Explain: rep})
		if got := rep.String(); strings.Contains(got, "file: src/lib.rs: skipped, vendored") {
			t.Errorf("explain = %s\nwant the file of the root crate not skipped", got)
		}
	})
	t.Run("before the lines are looked up", func(t *testing.T) {
		root, s := setup(t)
		first := true
		h := hook{Seams: cargoproj.Seams{Run: s.run, Clock: func() time.Time {
			if first {
				first = false
				return time.Now()
			}
			return time.Now().Add(time.Hour)
		}}}
		got := handleEvent(t.Context(), t, h, commit(root, "git commit"), model.HookEnv{})
		want(t, "commit", got, "Not checked (time): 1 changed Rust file in the project root.")
	})
	t.Run("explain", func(t *testing.T) {
		root, s := setup(t)
		rep := explain.New()
		handle(t, s, root, model.HookEnv{Explain: rep})
		if got := rep.String(); !strings.Contains(got, "file: third_party/a/src/lib.rs: skipped, vendored") {
			t.Errorf("explain = %s\nwant the vendored file skipped", got)
		}
	})
}

// A package that its workspace does not list is named by its manifest.
func TestCommitNotAMemberOfTheRun(t *testing.T) {
	root, _, s := several(t, "app")
	s.clippy = failing(stray)
	got := handle(t, s, root, model.HookEnv{})
	if len(got) != 1 || !strings.Contains(got[0], "`app/Cargo.toml`") && !strings.Contains(got[0], ": app/Cargo.toml is below") {
		t.Errorf("context = %q, want the package's manifest named", got)
	}
}

// What is left out for want of room is counted in the log.
func TestCommitNotToldIsLogged(t *testing.T) {
	root, p, s := single(t, "lib")
	var lines [][]byte
	for i := range 14 {
		lines = append(lines, lint(t, p, "warning", fmt.Sprintf("l%02d", i), "m", "src/lib.rs", 2))
	}
	s.clippy = always(printed{lines: append(append(built(t, p), lines...), ended(true))})
	logs := logLines(t)
	handle(t, s, root, model.HookEnv{DataDir: t.TempDir()})
	var counts []any
	for _, r := range logs() {
		if r["outcome"] == "not_told" {
			counts = append(counts, r["count"])
		}
	}
	if diff := cmp.Diff([]any{2.0}, counts); diff != "" {
		t.Errorf("not_told counts (-want +got):\n%s", diff)
	}
}
