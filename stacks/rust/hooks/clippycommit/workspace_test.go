package clippycommit

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	wholeBroken = "Does not compile with the whole workspace (this commit changes it or a package it uses; it may have been broken before): "
	noTime      = "Not checked by cargo clippy (time), though they use a package this commit changes: "
	notBuilt    = "Not checked by cargo clippy (not built), though they use a package this commit changes: "
	buildAll    = " in the project root. To build them once, run there: cargo clippy --locked --workspace --lib --bins --tests --examples"
)

// chain is a repository with the workspace core (a library and a test), mid (a library that uses
// core), app (a program that uses mid) and other (a library that uses none), with the one changed
// file, and its stub.
func chain(t *testing.T, changed string) (root string, core, mid, app cargoproj.Package, s *cargoStub) {
	t.Helper()
	root = repo(t, map[string]string{"Cargo.toml": "[workspace]\n", changed: old,
		"core/Cargo.toml": pkg, "mid/Cargo.toml": pkg, "app/Cargo.toml": pkg, "other/Cargo.toml": pkg})
	at := func(name string) string { return filepath.Join(root, name) }
	core = member(at("core"), "core", "lib", "test")
	mid = member(at("mid"), "mid", "lib")
	mid.DependsOn = []string{at("core")}
	app = member(at("app"), "app", "bin")
	app.DependsOn = []string{at("mid")}
	all := []cargoproj.Package{app, core, mid, member(at("other"), "other", "lib")}
	return root, core, mid, app, &cargoStub{t: t, workspaces: []cargoproj.Metadata{{Root: root, Packages: all}}}
}

// asked is the names of the packages of each Clippy run, "workspace" for all of them.
func (s *cargoStub) asked(ps ...cargoproj.Package) (out [][]string) {
	for _, c := range s.clippyCalls() {
		var names []string
		if slices.Contains(c.Args, "--workspace") {
			names = append(names, "workspace")
		}
		for _, p := range ps {
			if slices.Contains(c.Args, p.ID) {
				names = append(names, p.Name)
			}
		}
		out = append(out, names)
	}
	return out
}

// inTurn answers the Clippy runs with ps, one after the other.
func inTurn(ps ...printed) func(toolrun.Call) printed {
	i := -1
	return func(toolrun.Call) printed { i++; return ps[i%len(ps)] }
}

func TestCommitBreaksADependent(t *testing.T) {
	root, core, mid, app, s := chain(t, "core/src/lib.rs")
	s.clippy = inTurn(
		printed{lines: append(built(t, core), lint(t, core, "warning", unwrap, unwrapText, "core/src/lib.rs", 2), ended(true))},
		printed{lines: append(built(t, core, mid), lint(t, app, "error", "E0425", "cannot find function `f`", "app/src/main.rs", 7), ended(false)),
			out: toolrun.Output{Code: 101, Stderr: []byte(stoppedBuild("app", `bin "app"`))}},
	)
	env := model.HookEnv{DataDir: t.TempDir()}
	want(t, "first commit", handle(t, s, root, env), header, "- core/src/lib.rs:2: "+unwrap+": "+unwrapText,
		wholeBroken+"app (app/src/main.rs:7: cannot find function `f`)")
	if diff := cmp.Diff([][]string{{"core"}, {"workspace"}}, s.asked(core, mid, app)); diff != "" {
		t.Errorf("packages of the Clippy runs (-want +got):\n%s", diff)
	}
	want(t, "second commit", handle(t, s, root, env), stillOpen)
}

// Only a change of a library's own code reaches the packages that use it.
func TestCommitWithoutDependentsToCheck(t *testing.T) {
	for _, file := range []string{"core/tests/it.rs", "app/src/main.rs", "other/src/lib.rs"} {
		t.Run(file, func(t *testing.T) {
			root, core, mid, app, s := chain(t, file)
			s.clippy = always(printed{lines: append(built(t, s.workspaces[0].Packages...), ended(true))})
			want(t, "commit", handle(t, s, root, model.HookEnv{}))
			if got := s.asked(core, mid, app); len(got) != 1 {
				t.Errorf("packages of the Clippy runs = %v, want one run", got)
			}
		})
	}
}

// A package may lack a feature when it is built alone that a package using it switches on.
func TestCommitCompilesWithItsDependents(t *testing.T) {
	for _, file := range []string{"core/src/lib.rs", "core/tests/it.rs"} {
		t.Run(file, func(t *testing.T) {
			root, core, mid, app, s := chain(t, file)
			s.clippy = inTurn(
				printed{lines: [][]byte{artifact(t, core, 0, false), about(t, core, 1, "error", "E0433", "cannot find crate `x`", span("core/tests/it.rs", 1, 1, 1, nil)), ended(false)},
					out: toolrun.Output{Code: 101, Stderr: []byte(stoppedBuild("core", `test "it"`))}},
				printed{lines: append(built(t, core, mid, app), lint(t, core, "warning", unwrap, unwrapText, file, 2), ended(true))},
			)
			want(t, "commit", handle(t, s, root, model.HookEnv{}), header, "- "+file+":2: "+unwrap+": "+unwrapText)
		})
	}
}

// Packages that a broken one keeps from being built are not named beside it.
func TestCommitBrokenWithItsDependents(t *testing.T) {
	root, core, _, _, s := chain(t, "core/src/lib.rs")
	s.clippy = always(printed{lines: [][]byte{lint(t, core, "error", "E0308", "mismatched types", "core/src/lib.rs", 2), ended(false)},
		out: toolrun.Output{Code: 101, Stderr: []byte(stoppedBuild("core", "lib", "lib test"))}})
	want(t, "commit", handle(t, s, root, model.HookEnv{}), "Not checked by cargo clippy (does not compile): core (core/src/lib.rs:2: mismatched types)")
}

func TestCommitDependentsOverTime(t *testing.T) {
	root, core, mid, _, s := chain(t, "core/src/lib.rs")
	env := model.HookEnv{DataDir: t.TempDir()}
	run := func() []string {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s.clippy = inTurn(printed{lines: append(built(t, core), ended(true))},
			printed{lines: built(t, core, mid), after: cancel, out: toolrun.Output{Code: -1}, err: context.DeadlineExceeded})
		return handleEvent(ctx, t, check(cargoproj.Seams{Run: s.run}), commit(root, "git commit"), env)
	}
	want(t, "first commit", run(), noTime+"app"+buildAll+continues)
	want(t, "second commit", run())
}

// Without time for the changed packages themselves, the line about them says enough.
func TestCommitNoTimeForDependents(t *testing.T) {
	root, core, mid, app, s := chain(t, "core/src/lib.rs")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.clippy = overBudget(cancel, "")
	got := handleEvent(ctx, t, check(cargoproj.Seams{Run: s.run}), commit(root, "git commit"), model.HookEnv{})
	want(t, "commit", got, "Not checked by cargo clippy (time): core in the project root."+afterTime+
		"cargo clippy --locked -p core@0.1.0 --lib --bins --tests --examples"+continues)
	if n := len(s.asked(core, mid, app)); n != 1 {
		t.Errorf("%d Clippy runs, want 1", n)
	}
}

// What keeps a dependent from being built on this machine is not a fault of the commit.
func TestCommitDependentThatCannotBeBuiltHere(t *testing.T) {
	root, core, mid, app, s := chain(t, "core/src/lib.rs")
	s.clippy = inTurn(printed{lines: append(built(t, core), ended(true))},
		printed{lines: append(built(t, core, mid), ended(false)), out: toolrun.Output{Code: 101,
			Stderr: []byte("error: failed to run custom build command for `app v0.1.0 (" + filepath.Dir(app.Manifest) + ")`\n")}})
	want(t, "commit", handle(t, s, root, model.HookEnv{}), notBuilt+"app")
}

// The same package may break in another way later in the session.
func TestCommitBreaksADependentAgain(t *testing.T) {
	root, core, mid, app, s := chain(t, "core/src/lib.rs")
	env := model.HookEnv{DataDir: t.TempDir()}
	for _, text := range []string{"cannot find function `f`", "cannot find function `g`"} {
		s.clippy = inTurn(printed{lines: append(built(t, core), ended(true))},
			printed{lines: append(built(t, core, mid), lint(t, app, "error", "E0425", text, "app/src/main.rs", 7), ended(false)), out: toolrun.Output{Code: 101}})
		want(t, text, handle(t, s, root, env), wholeBroken+"app (app/src/main.rs:7: "+text+")")
	}
}

// A feature that only a package using it switches on may also break it.
func TestCommitBrokenOnlyWithItsDependents(t *testing.T) {
	root, core, _, _, s := chain(t, "core/src/lib.rs")
	s.clippy = inTurn(printed{lines: append(built(t, core), ended(true))},
		printed{lines: [][]byte{lint(t, core, "error", "E0308", "mismatched types", "core/src/lib.rs", 2), ended(false)}, out: toolrun.Output{Code: 101}})
	want(t, "commit", handle(t, s, root, model.HookEnv{}), wholeBroken+"core (core/src/lib.rs:2: mismatched types)")
}

// The changed packages of every workspace are checked before the packages that use them.
func TestCommitDependentsAfterEveryWorkspace(t *testing.T) {
	root := repo(t, map[string]string{"one/Cargo.toml": pkg, "one/src/lib.rs": old, "one/user/Cargo.toml": pkg, "two/Cargo.toml": pkg, "two/src/lib.rs": old})
	one, two := member(filepath.Join(root, "one"), "one", "lib"), member(filepath.Join(root, "two"), "two", "lib")
	user := member(filepath.Join(root, "one", "user"), "user", "lib")
	user.DependsOn = []string{filepath.Join(root, "one")}
	s := &cargoStub{t: t, workspaces: []cargoproj.Metadata{{Root: filepath.Join(root, "one"), Packages: []cargoproj.Package{one, user}},
		{Root: filepath.Join(root, "two"), Packages: []cargoproj.Package{two}}}}
	s.clippy = always(printed{lines: append(built(t, one, user, two), ended(true))})
	want(t, "commit", handle(t, s, root, model.HookEnv{}))
	if diff := cmp.Diff([][]string{{"one"}, {"two"}, {"workspace"}}, s.asked(one, user, two)); diff != "" {
		t.Errorf("packages of the Clippy runs (-want +got):\n%s", diff)
	}
}

func TestUsersOf(t *testing.T) {
	uses := func(name string, normal, tests []string) cargoproj.Package {
		p := member("/w/"+name, name, "lib")
		for _, n := range normal {
			p.DependsOn = append(p.DependsOn, filepath.FromSlash("/w/"+n))
		}
		for _, n := range tests {
			p.TestsDependOn = append(p.TestsDependOn, filepath.FromSlash("/w/"+n))
		}
		return p
	}
	m := cargoproj.Metadata{Root: "/w", Packages: []cargoproj.Package{
		uses("top", []string{"left", "right"}, nil),
		uses("left", []string{"core"}, nil),
		uses("right", []string{"core"}, nil),
		uses("core", nil, []string{"fixtures"}), // a circle that cargo allows
		uses("fixtures", []string{"core"}, nil),
		uses("tested", nil, []string{"left"}),
		uses("behind", []string{"tested"}, nil),
		uses("apart", nil, nil),
	}}
	for from, want := range map[string][]string{
		"core":   {"top", "left", "right", "core", "fixtures", "tested"},
		"left":   {"top", "tested"},
		"tested": {"behind"},
		"apart":  nil,
	} {
		t.Run(from, func(t *testing.T) {
			i := slices.IndexFunc(m.Packages, func(p cargoproj.Package) bool { return p.Name == from })
			var got []string
			for _, u := range usersOf(m, m.Packages[i:i+1]) {
				got = append(got, u.Name)
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("usersOf(%s) (-want +got):\n%s", from, diff)
			}
		})
	}
}

func TestOfLibrary(t *testing.T) {
	root := t.TempDir()
	p := member(root, "app", "lib", "bin", "test", "example", "bench")
	tool := cargoproj.Target{Name: "tool", Kinds: []string{"bin"}, SrcPath: filepath.Join(root, "src", "bin", "tool.rs")}
	p.Targets = append(p.Targets, tool)
	script := member(root, "app", "lib", "test", "custom-build")
	program := member(root, "app", "bin")
	inner := member(filepath.Join(root, "inner"), "inner", "lib")
	for _, tc := range []struct {
		name string
		p    cargoproj.Package
		file string
		want bool
	}{
		{"the library", p, "src/lib.rs", true},
		{"a module", p, "src/a/b.rs", true},
		{"the program beside it", p, "src/main.rs", false},
		{"a program in src/bin", p, "src/bin/tool.rs", false},
		{"a module of that program", p, "src/bin/more.rs", false},
		{"a test", p, "tests/it.rs", false},
		{"a module of the tests", p, "tests/common/mod.rs", false},
		{"an example", p, "examples/ex.rs", false},
		{"a bench", p, "benches/b.rs", false},
		{"below no target", p, "generated/x.rs", true},
		{"the build script", script, "build.rs", true},
		{"a test beside a build script", script, "tests/it.rs", false},
		{"a program alone", program, "src/main.rs", false},
		{"a package inside", p, "inner/src/lib.rs", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := cargoproj.Metadata{Root: root, Packages: []cargoproj.Package{tc.p, inner}}
			if got := ofLibrary(m, tc.p, filepath.Join(root, filepath.FromSlash(tc.file))); got != tc.want {
				t.Errorf("ofLibrary(%s) = %t, want %t", tc.file, got, tc.want)
			}
		})
	}
}

// A run that ends before the build, or a denied lint of a package in between, leaves the users
// unchecked: silence would read as "they compile".
func TestCommitDependentsNotBuilt(t *testing.T) {
	root, core, mid, _, s := chain(t, "core/src/lib.rs")
	alone := printed{lines: append(built(t, core), ended(true))}
	for name, tc := range map[string]struct {
		second printed
		want   string
	}{
		"not started": {printed{out: toolrun.Output{Code: 101, Stderr: []byte("error: no matching package named `x` found\n")}}, "app, mid"},
		"a denied lint": {printed{lines: append(built(t, core), lint(t, mid, "error", unwrap, unwrapText, "mid/src/lib.rs", 1), ended(false)),
			out: toolrun.Output{Code: 101, Stderr: []byte(stoppedBuild("mid", "lib", "lib test"))}}, "app"},
	} {
		t.Run(name, func(t *testing.T) {
			s.clippy = inTurn(alone, tc.second)
			want(t, "commit", handle(t, s, root, model.HookEnv{}), notBuilt+tc.want)
		})
	}
}

// A broken configuration of one package is no compile error of it.
func TestCommitDependentWithABrokenConfig(t *testing.T) {
	root, core, mid, app, s := chain(t, "core/src/lib.rs")
	s.clippy = inTurn(printed{lines: append(built(t, core), ended(true))},
		printed{lines: append(built(t, core, mid), lint(t, app, "error", "", "unknown field `x`", "app/clippy.toml", 1), ended(false)), out: toolrun.Output{Code: 101}})
	want(t, "commit", handle(t, s, root, model.HookEnv{}), notBuilt+"app")
}

// Each package is judged by the run that got to it: what compiled alone stays checked.
func TestCommitJudgesEachPackageByItsRun(t *testing.T) {
	root, ps, s := several(t, "lacks", "right")
	lacks, right := ps[0], ps[1]
	s.workspaces[0].Packages = append(s.workspaces[0].Packages, member(filepath.Join(root, "other"), "other", "lib"))
	s.clippy = inTurn(
		printed{lines: append(built(t, right), lint(t, lacks, "error", "E0433", "no x", "lacks/src/lib.rs", 1), ended(false)), out: toolrun.Output{Code: 101}},
		printed{lines: append(built(t, lacks), lint(t, right, "error", "", "x and y exclude each other", "right/src/lib.rs", 1), ended(false)), out: toolrun.Output{Code: 101}},
	)
	want(t, "commit", handle(t, s, root, model.HookEnv{}), wholeBroken+"right (right/src/lib.rs:1: x and y exclude each other)")
}

// Another library's users that there was no time for are news.
func TestCommitDependentsOverTimeOfAnotherLibrary(t *testing.T) {
	root := repo(t, map[string]string{"Cargo.toml": "[workspace]\n", "a/Cargo.toml": pkg, "a/src/lib.rs": old, "b/Cargo.toml": pkg, "b/src/lib.rs": old, "app/Cargo.toml": pkg})
	a, b, app := member(filepath.Join(root, "a"), "a", "lib"), member(filepath.Join(root, "b"), "b", "lib"), member(filepath.Join(root, "app"), "app", "bin")
	app.DependsOn = []string{filepath.Join(root, "a"), filepath.Join(root, "b")}
	s := &cargoStub{t: t, workspaces: []cargoproj.Metadata{{Root: root, Packages: []cargoproj.Package{a, b, app}}}}
	env := model.HookEnv{DataDir: t.TempDir()}
	run := func(p cargoproj.Package) []string {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s.clippy = inTurn(printed{lines: append(built(t, p), ended(true))}, printed{after: cancel, out: toolrun.Output{Code: -1}, err: context.DeadlineExceeded})
		return handleEvent(ctx, t, check(cargoproj.Seams{Run: s.run}), commit(root, "git commit"), env)
	}
	write(t, root, "b/src/lib.rs", old)
	want(t, "a changed", run(a), noTime+"app"+buildAll+continues)
	want(t, "a again", run(a))
	write(t, root, "a/src/lib.rs", old)
	write(t, root, "b/src/lib.rs", old+"fn new() {}\n")
	want(t, "b changed", run(b), noTime+"app"+buildAll+continues)
}

// The changed package compiles, but a library it uses lacks a feature when it is built without the
// member that switches it on.
func TestCommitADependencyLacksAFeatureAlone(t *testing.T) {
	root, _, mid, app, s := chain(t, "app/src/main.rs")
	s.clippy = inTurn(
		printed{lines: [][]byte{lint(t, mid, "error", "E0433", "no x", "mid/src/lib.rs", 1), ended(false)}, out: toolrun.Output{Code: 101, Stderr: []byte(stoppedBuild("mid", "lib"))}},
		printed{lines: append(built(t, s.workspaces[0].Packages...), lint(t, app, "warning", unwrap, unwrapText, "app/src/main.rs", 2), ended(true))},
	)
	want(t, "commit", handle(t, s, root, model.HookEnv{}), header, "- app/src/main.rs:2: "+unwrap+": "+unwrapText)
}

// Users that were not built are named beside a compile error that does not explain it.
func TestCommitUsersNotBuiltBesideAnError(t *testing.T) {
	root, core, mid, _, s := chain(t, "core/src/lib.rs")
	other := s.workspaces[0].Packages[3]
	midDenies := append(built(t, core), lint(t, mid, "error", unwrap, unwrapText, "mid/src/lib.rs", 1))
	stderr := []byte(stoppedBuild("mid", "lib", "lib test"))
	t.Run("alone only", func(t *testing.T) {
		s.clippy = inTurn(
			printed{lines: [][]byte{artifact(t, core, 0, false), about(t, core, 1, "error", "E0433", "no x", span("core/tests/it.rs", 1, 1, 1, nil)), ended(false)}, out: toolrun.Output{Code: 101}},
			printed{lines: append(slices.Clone(midDenies), ended(false)), out: toolrun.Output{Code: 101, Stderr: stderr}})
		want(t, "commit", handle(t, s, root, model.HookEnv{}), notBuilt+"app")
	})
	t.Run("of an unrelated package", func(t *testing.T) {
		write(t, root, "other/src/lib.rs", "fn new() {}\n")
		defer func() { write(t, root, "other/src/lib.rs", "") }()
		bad := lint(t, other, "error", "E0308", "mismatched types", "other/src/lib.rs", 1)
		s.clippy = inTurn(printed{lines: append(built(t, core), bad, ended(false)), out: toolrun.Output{Code: 101}},
			printed{lines: append(slices.Clone(midDenies), bad, ended(false)), out: toolrun.Output{Code: 101, Stderr: stderr}})
		want(t, "commit", handle(t, s, root, model.HookEnv{}), notBuilt+"app", "Not checked by cargo clippy (does not compile): other (other/src/lib.rs:1: mismatched types)")
	})
	t.Run("of what they use", func(t *testing.T) {
		s.clippy = inTurn(printed{lines: append(built(t, core), ended(true))},
			printed{lines: append(built(t, core), lint(t, mid, "error", "E0425", "no f", "mid/src/lib.rs", 1), ended(false)), out: toolrun.Output{Code: 101}})
		want(t, "commit", handle(t, s, root, model.HookEnv{}), wholeBroken+"mid (mid/src/lib.rs:1: no f)")
	})
}

// Without time at the first commit and stopped by a lint at the second: two reasons, both told.
func TestCommitUsersLateThenNotBuilt(t *testing.T) {
	root, core, mid, _, s := chain(t, "core/src/lib.rs")
	env := model.HookEnv{DataDir: t.TempDir()}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	alone := printed{lines: append(built(t, core), ended(true))}
	s.clippy = inTurn(alone, printed{lines: built(t, core, mid), after: cancel, out: toolrun.Output{Code: -1}, err: context.DeadlineExceeded})
	want(t, "first commit", handleEvent(ctx, t, check(cargoproj.Seams{Run: s.run}), commit(root, "git commit"), env), noTime+"app"+buildAll+continues)
	s.clippy = inTurn(alone, printed{lines: append(built(t, core), lint(t, mid, "error", unwrap, unwrapText, "mid/src/lib.rs", 1), ended(false)),
		out: toolrun.Output{Code: 101, Stderr: []byte(stoppedBuild("mid", "lib", "lib test"))}})
	want(t, "second commit", handle(t, s, root, env), notBuilt+"app")
}

// A run that succeeded built everything, whatever its messages name.
func TestCommitWorkspaceSuccessWithoutAnArtifact(t *testing.T) {
	root, core, mid, _, s := chain(t, "core/src/lib.rs")
	s.clippy = inTurn(printed{lines: append(built(t, core), ended(true))}, printed{lines: append(built(t, core, mid), ended(true))})
	want(t, "commit", handle(t, s, root, model.HookEnv{}))
}

// A target that either run built is checked.
func TestCommitTargetBuiltAloneOnly(t *testing.T) {
	root, core, _, _, s := chain(t, "core/src/lib.rs")
	core.Targets[1].NeedsFeatures = true
	s.workspaces[0].Packages[1] = core
	write(t, root, "core/tests/it.rs", "fn new() {}\n")
	s.clippy = inTurn(printed{lines: append(built(t, core), artifact(t, core, 1, true), ended(true))},
		printed{lines: [][]byte{lint(t, core, "error", "", "x and y exclude each other", "core/src/lib.rs", 1), ended(false)}, out: toolrun.Output{Code: 101}})
	want(t, "commit", handle(t, s, root, model.HookEnv{}), wholeBroken+"core (core/src/lib.rs:1: x and y exclude each other)")
}
