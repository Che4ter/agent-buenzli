package main

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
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
