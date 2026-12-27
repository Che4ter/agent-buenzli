package main

import (
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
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

// TestRustHandlersComeFromTheirPackages: each Rust call reaches the package of its own name. All
// handlers have one type, so a swap compiles and every name stays wired.
func TestRustHandlersComeFromTheirPackages(t *testing.T) {
	w := wire()
	for call, pkg := range map[string]string{"rust.fmt_changed": "/fmtchanged.", "rust.clippy_commit": "/clippycommit.", "rust.deny_commit": "/denycommit."} {
		t.Run(call, func(t *testing.T) {
			h, ok := w.Handlers[call]
			if !ok {
				t.Fatalf("wire(): no handler for call %q", call)
			}
			if name := runtime.FuncForPC(reflect.ValueOf(h).Pointer()).Name(); !strings.Contains(name, pkg) {
				t.Errorf("wire().Handlers[%q] = %s, want a function of %s", call, name, pkg)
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

// TestWireMovesTheElixirPin: `buenzli refresh` reaches the Mix pin.
func TestWireMovesTheElixirPin(t *testing.T) {
	want := mixrefresh.Mover{}
	if got := wire().Movers; len(got) != 1 || got["elixir"] != want {
		t.Errorf("wire().Movers = %+v, want only %+v for elixir", got, want)
	}
}
