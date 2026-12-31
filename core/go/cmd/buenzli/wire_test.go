package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrefresh"
)

// stackFile is the part of a stack.toml the wiring answers for: the stack's `detect` and the
// `call` of each hook (the names the built dispatch.json carries).
type stackFile struct {
	Name   string `toml:"name"`
	Detect string `toml:"detect"`
	Hooks  []struct {
		Call string `toml:"call"`
	} `toml:"hooks"`
	Setup []struct {
		Detect string `toml:"detect"`
	} `toml:"setup"`
}

// stackFiles reads core/stack.toml and every stacks/*/stack.toml of the repo.
func stackFiles(t *testing.T) []stackFile {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(root, "stacks", "*", "stack.toml"))
	if err != nil {
		t.Fatal(err)
	}
	paths = append([]string{filepath.Join(root, "core", "stack.toml")}, paths...)
	var out []stackFile
	for _, p := range paths {
		var f stackFile
		if _, err := toml.DecodeFile(p, &f); err != nil {
			t.Fatalf("toml.DecodeFile(%q): %v", p, err)
		}
		out = append(out, f)
	}
	if len(out) < 2 {
		t.Fatalf("stackFiles(%q) = %d files, want core and at least one stack", root, len(out))
	}
	return out
}

// resolverStacks are the stacks that must have a spec resolver (speccheck copes without one: the
// Go stack has none and its spec rows are not resolved).
var resolverStacks = map[string]bool{"elixir": true}

// TestWireCoversDispatchNames: the binary's wiring holds a handler for every `call` of the
// stack.toml files, a stack detector for every stack's `detect`, a spec resolver for each stack of
// resolverStacks, and a setup detector for every setup item of a stack (core's are built into
// package setup).
func TestWireCoversDispatchNames(t *testing.T) {
	w := wire()
	defs := speccheck.Options{Resolvers: w.Resolvers}.Defs()
	for _, f := range stackFiles(t) {
		for _, h := range f.Hooks {
			if _, ok := w.Handlers[h.Call]; !ok {
				t.Errorf("wire(): no handler for call %q (stack %s)", h.Call, f.Name)
			}
		}
		if f.Name != "core" {
			for _, item := range f.Setup {
				if _, ok := w.SetupDetectors[item.Detect]; !ok {
					t.Errorf("wire(): no setup detector %q (stack %s)", item.Detect, f.Name)
				}
			}
		}
		if f.Detect == "" {
			continue
		}
		if _, ok := w.StackDetectors[f.Detect]; !ok {
			t.Errorf("wire(): no stack detector %q (stack %s)", f.Detect, f.Name)
		}
		if !resolverStacks[f.Name] {
			continue
		}
		if !slices.ContainsFunc(defs, func(d stacks.Def) bool { return d.Name == f.Name && d.Detect == f.Detect }) {
			t.Errorf("wire(): no resolver for stack %s with detector %q; have %v", f.Name, f.Detect, defs)
		}
	}
}

// TestChecksAreWired: a call of the shared check run reaches its own check, told by the name in the log
// of a commit outside any repository or of an edit outside the project. All handlers have one type, so
// a swap compiles.
func TestChecksAreWired(t *testing.T) {
	w := wire()
	for call, tc := range map[string]struct{ variable, file string }{ // file: of an edit, "" = a commit
		"go.staticcheck_commit": {variable: "BUENZLI_GO_LOG"},
		"rust.clippy_commit":    {variable: "BUENZLI_RUST_LOG"},
		"rust.deny_commit":      {variable: "BUENZLI_RUST_LOG"},
		"rust.fmt_changed":      {"BUENZLI_RUST_LOG", "a.rs"},
		"go.vet_changed":        {"BUENZLI_GO_LOG", "a.go"},
		"elixir.credo_changed":  {"BUENZLI_CREDO_LOG", "a.ex"},
	} {
		t.Run(call, func(t *testing.T) {
			log, dir := filepath.Join(t.TempDir(), "log"), t.TempDir()
			t.Setenv(tc.variable, log)
			ev := model.Event{Kind: model.PreShell, Cwd: dir, Root: dir, Command: "git commit"}
			if tc.file != "" {
				ev = model.Event{Kind: model.PostEdit, Cwd: dir, Root: dir, Edits: []model.EditedFile{{Path: filepath.Join(t.TempDir(), tc.file)}}}
			}
			if d, err := w.Handlers[call](t.Context(), ev, model.HookEnv{}); err != nil || len(d.Context) != 0 {
				t.Fatalf("handler = %+v, %v, want nothing", d, err)
			}
			if got, err := os.ReadFile(log); err != nil || !strings.Contains(string(got), `"`+call+`"`) {
				t.Errorf("log = %s, %v, want a line of %s", got, err, call)
			}
		})
	}
}

// TestSetupDetectorsRefusesADuplicateName: two stacks that wire one detector name are a wiring
// bug that panics at start-up, naming the detector.
func TestSetupDetectorsRefusesADuplicateName(t *testing.T) {
	m := map[string]setup.Detector{"demo.item": nil}
	defer func() {
		if got, want := recover(), "setup detector wired twice: demo.item"; got != want {
			t.Errorf("setupDetectors(m, m) panicked with %v, want %q", got, want)
		}
	}()
	setupDetectors(m, m)
}

// TestWirePinsOfElixir: the setup check and `buenzli refresh` reach the Mix pin.
func TestWirePinsOfElixir(t *testing.T) {
	want := mixrefresh.Mover{}
	if got := wire().Pinners; len(got) != 1 || got["elixir"] != want {
		t.Errorf("wire().Pinners = %+v, want only %+v for elixir", got, want)
	}
}

// Each stack says since which release the playbook has it.
func TestWireSinceOfEveryStack(t *testing.T) {
	w := wire()
	for _, name := range slices.Sorted(maps.Keys(w.StackDetectors)) {
		stack, _, _ := strings.Cut(name, ".")
		if _, err := versions.Parse(w.Since[stack]); err != nil && stack != "test" {
			t.Errorf("Since[%q] = %q, want a release: %v", stack, w.Since[stack], err)
		}
	}
}
