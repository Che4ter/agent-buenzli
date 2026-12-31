package cargoproj

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
)

const (
	// metadataTimeout bounds one `cargo metadata` (unit: time.Duration).
	metadataTimeout = 5 * time.Second
	// maxMetadata is the largest output of `cargo metadata` that is read (unit: bytes).
	maxMetadata = 16 << 20
)

// ErrMetadata is the error for a `cargo metadata` that exited with a failure.
var ErrMetadata = errors.New("cargo metadata failed")

// Target is one target of a package.
type Target struct {
	Name    string
	Kinds   []string // "lib", "rlib", "bin", "example", "custom-build", …
	SrcPath string   // the target's root file
	Test    bool     // "test" of the metadata: `cargo test` builds it
	// NeedsFeatures: of its required-features one is not on without feature flags. Another package
	// built with it may still switch that one on.
	NeedsFeatures bool
}

// Package is one package of a workspace.
type Package struct {
	ID, Name, Version, Edition, Manifest string // Edition is resolved; Manifest is the path of Cargo.toml
	Targets                              []Target
	// DependsOn is the folders of the dependencies that lie on this machine or have the name of a
	// member, for any platform and whether they are optional or not; TestsDependOn is those of its
	// dev-dependencies, which no package that uses this one is built with.
	DependsOn, TestsDependOn []string
}

// HasLib reports whether the package has a library target, of any library kind.
func (p Package) HasLib() bool {
	return p.hasKind(func(kind string) bool {
		switch kind {
		case "bin", "example", "test", "bench", "custom-build":
			return false
		}
		return true
	})
}

// HasBin reports whether the package has a binary target.
func (p Package) HasBin() bool {
	return p.hasKind(func(kind string) bool { return kind == "bin" })
}

func (p Package) hasKind(match func(string) bool) bool {
	return slices.ContainsFunc(p.Targets, func(t Target) bool { return slices.ContainsFunc(t.Kinds, match) })
}

// Metadata is a workspace as cargo sees it.
type Metadata struct {
	Root     string // the workspace's folder
	Packages []Package
}

// Package is the package whose manifest is at the path manifest; the folders are compared as
// folders, whatever their spelling. A virtual workspace manifest has none.
func (m Metadata) Package(manifest string) (Package, bool) {
	same := project.SameDir(filepath.Dir(manifest))
	i := slices.IndexFunc(m.Packages, func(p Package) bool {
		return filepath.Base(p.Manifest) == filepath.Base(manifest) && same(filepath.Dir(p.Manifest))
	})
	if i < 0 {
		return Package{}, false
	}
	return m.Packages[i], true
}

// ReadMetadata asks cargo, through run, for the workspace of the folder dir; it takes at most 5 s.
// A cargo that exits with a failure is an error wrapping ErrMetadata, and the Output holds its
// stderr; an error of run (exec.ErrNotFound, the errors of ctx) comes back as it is.
func ReadMetadata(ctx context.Context, run RunFunc, dir string) (Metadata, toolrun.Output, error) {
	ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()
	out, err := run(ctx, toolrun.Call{
		Dir:    dir,
		Name:   "cargo",
		Args:   []string{"metadata", "--no-deps", "--offline", "--format-version", "1"},
		MaxOut: maxMetadata,
	})
	if err != nil {
		return Metadata{}, out, err
	}
	if out.Code != 0 {
		return Metadata{}, out, fmt.Errorf("%w: %s", ErrMetadata, out.Status)
	}
	m, err := parseMetadata(out.Stdout)
	if err != nil {
		if out.StdoutTruncated {
			err = fmt.Errorf("output over the cap: %v", err)
		}
		return Metadata{}, out, fmt.Errorf("parse cargo metadata: %v", err)
	}
	return m, out, nil
}

// dependency is one declared dependency of a package.
type dependency struct {
	Name     string   `json:"name"`
	Rename   string   `json:"rename"` // the name the package calls it by, "" for Name
	Target   string   `json:"target"` // the platform it is for, "" for all
	Path     string   `json:"path"`   // its folder, for a path dependency
	Kind     string   `json:"kind"`   // "dev", "build", or "" for a normal one
	Optional bool     `json:"optional"`
	Features []string `json:"features"`
}

// calledBy is the name by which features name the dependency.
func (d dependency) calledBy() string { return cmp.Or(d.Rename, d.Name) }

// defaultFeatures is what a required feature of the package in folder may name and be on when the
// command builds it without feature flags: features, and as "dependency/feature" those of
// dependencies.
//
// A dependency of any kind counts, since the command builds tests and examples. A declaration for
// a single platform does not, whatever that platform is: nothing it would switch on is expected.
func defaultFeatures(folder string, features map[string][]string, deps []dependency) map[string]bool {
	deps = slices.DeleteFunc(slices.Clone(deps), func(d dependency) bool { return d.Target != "" })
	// By the name features call it: whether it is declared as always built, and as built only when
	// switched on. A dev-dependency is always built and may stand beside an optional one.
	plain, optional := map[string]bool{}, map[string]bool{}
	// On at the start: "default", and what the package asks of itself as its own dev-dependency.
	start := []string{"default"}
	for _, d := range deps {
		if d.Optional {
			optional[d.calledBy()] = true
		} else {
			plain[d.calledBy()] = true
		}
		if d.Path != "" && filepath.Clean(d.Path) == folder {
			start = append(start, d.Features...)
		}
	}
	on, built, asked := switchOn(features, plain, optional, start)
	for _, d := range deps {
		if !d.Optional || built[d.calledBy()] {
			for _, f := range d.Features {
				asked = append(asked, d.calledBy()+"/"+f)
			}
		}
	}
	for _, v := range asked {
		if dep, _, _ := strings.Cut(v, "/"); plain[dep] || optional[dep] {
			on[v] = true
		}
	}
	return on
}

// switchOn follows what the features of start switch on: the features of the package, the optional
// dependencies that are built then, and the "dependency/feature" that hold.
func switchOn(features map[string][]string, plain, optional map[string]bool, start []string) (on, built map[string]bool, asked []string) {
	on, built = map[string]bool{}, map[string]bool{}
	var weak []string // "dependency?/feature", which holds only if something else builds the dependency
	queue := slices.Clone(start)
	for i := 0; i < len(queue); i++ {
		name := queue[i]
		values, ok := features[name]
		if !ok || on[name] {
			continue
		}
		on[name] = true
		for _, v := range values {
			if dep, ok := strings.CutPrefix(v, "dep:"); ok { // builds it, without a feature of its name
				built[dep] = true
				continue
			}
			dep, feature, ofDep := strings.Cut(v, "/")
			if !ofDep {
				queue = append(queue, v)
				continue
			}
			if dep, ok := strings.CutSuffix(dep, "?"); ok {
				weak = append(weak, dep+"/"+feature)
				continue
			}
			asked = append(asked, v)
			// An optional dependency is built then, and its feature of the same name is on.
			if optional[dep] {
				built[dep] = true
				queue = append(queue, dep)
			}
		}
	}
	for _, v := range weak {
		if dep, _, _ := strings.Cut(v, "/"); plain[dep] || built[dep] {
			asked = append(asked, v)
		}
	}
	return on, built, asked
}

// parseMetadata reads the output of `cargo metadata --format-version 1`.
func parseMetadata(data []byte) (Metadata, error) {
	var doc struct {
		WorkspaceRoot string `json:"workspace_root"`
		Packages      []struct {
			ID           string              `json:"id"`
			Name         string              `json:"name"`
			Version      string              `json:"version"`
			Edition      string              `json:"edition"`
			Manifest     string              `json:"manifest_path"`
			Features     map[string][]string `json:"features"`
			Dependencies []dependency        `json:"dependencies"`
			Targets      []struct {
				Name     string   `json:"name"`
				Kinds    []string `json:"kind"`
				SrcPath  string   `json:"src_path"`
				Test     bool     `json:"test"`
				Required []string `json:"required-features"`
			} `json:"targets"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return Metadata{}, err
	}
	m := Metadata{Root: doc.WorkspaceRoot}
	folders := map[string]string{} // of the members, by name
	for _, p := range doc.Packages {
		folders[p.Name] = filepath.Dir(p.Manifest)
	}
	for _, p := range doc.Packages {
		pkg := Package{ID: p.ID, Name: p.Name, Version: p.Version, Edition: p.Edition, Manifest: p.Manifest}
		on := defaultFeatures(filepath.Dir(p.Manifest), p.Features, p.Dependencies)
		for _, t := range p.Targets {
			needs := slices.ContainsFunc(t.Required, func(f string) bool { return !on[f] })
			pkg.Targets = append(pkg.Targets, Target{Name: t.Name, Kinds: t.Kinds, SrcPath: t.SrcPath, Test: t.Test, NeedsFeatures: needs})
		}
		for _, d := range p.Dependencies {
			folder := d.Path
			if folder == "" && d.Name != p.Name {
				folder = folders[d.Name] // [patch] may put the member in the registry's place
			}
			switch {
			case folder == "":
			case d.Kind == "dev":
				pkg.TestsDependOn = append(pkg.TestsDependOn, filepath.Clean(folder))
			default:
				pkg.DependsOn = append(pkg.DependsOn, filepath.Clean(folder))
			}
		}
		m.Packages = append(m.Packages, pkg)
	}
	return m, nil
}
