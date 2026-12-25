package clippycommit

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

// unit is one Clippy run: the changed packages of one workspace and their changed files.
type unit struct {
	meta  cargoproj.Metadata
	pkgs  []cargoproj.Package // in the order their first file came in
	files []string
}

// miss is a package whose workspace cargo did not tell: its files are not checked.
type miss struct {
	manifest string           // the package's Cargo.toml
	root     string           // the workspace folder, read from the manifests alone
	out      cargoproj.Output // of `cargo metadata`; its Stderr is for cargoproj.Classify
	err      error
}

// errNotListed is the error of an answer of `cargo metadata` without a workspace folder or without
// the package that was asked about.
var errNotListed = errors.New("cargo metadata does not list the package")

// units groups files (absolute paths below the Git root top) by the workspace of their package,
// asking `cargo metadata` once per workspace. A file that belongs to no package is logged and left
// out. A package whose metadata failed is a miss, asked about once. When ctx or the time for one
// `cargo metadata` ends, cargo is not asked again: late is then the files whose workspace is not
// known.
func units(ctx context.Context, run cargoproj.RunFunc, top string, files []string) (found []unit, misses []miss, late []string) {
	manifests := map[string]string{} // by folder: the manifest of its package, "" without one
	unitOf := map[string]int{}       // by manifest: the index in found, or missed
	const missed = -1
	for _, file := range files {
		dir := filepath.Dir(file)
		manifest, ok := manifests[dir]
		if !ok {
			manifest = packageManifest(dir, top)
			manifests[dir] = manifest
		}
		if manifest == "" {
			cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "skipped", "reason": "no_package", "file": file})
			continue
		}
		at, known := unitOf[manifest]
		if !known {
			at = slices.IndexFunc(found, func(u unit) bool { _, ok := u.meta.Package(manifest); return ok })
			if at < 0 {
				if len(late) > 0 || ctx.Err() != nil {
					late = append(late, file)
					continue
				}
				meta, out, err := cargoproj.ReadMetadata(ctx, run, filepath.Dir(manifest))
				if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
					late = append(late, file)
					continue
				}
				if _, listed := meta.Package(manifest); err == nil && (!listed || meta.Root == "") {
					err = errNotListed
				}
				if err != nil {
					misses = append(misses, miss{manifest: manifest, root: cargoproj.WorkspaceRoot(manifest, top), out: out, err: err})
					unitOf[manifest] = missed
					continue
				}
				if at = slices.IndexFunc(found, func(u unit) bool { return u.meta.Root == meta.Root }); at < 0 {
					at, found = len(found), append(found, unit{meta: meta})
				}
			}
			unitOf[manifest] = at
			p, _ := found[at].meta.Package(manifest)
			if !slices.ContainsFunc(found[at].pkgs, func(q cargoproj.Package) bool { return q.ID == p.ID }) {
				found[at].pkgs = append(found[at].pkgs, p)
			}
		}
		if at != missed {
			found[at].files = append(found[at].files, file)
		}
	}
	return found, misses, late
}

// packageManifest is the Cargo.toml of the package that the files of dir belong to, "" without one.
// A virtual manifest has no package; a manifest that cannot be read is for cargo to tell.
func packageManifest(dir, top string) string {
	manifest, ok := cargoproj.NearestManifest(dir, top)
	if !ok {
		return ""
	}
	if _, err := cargoproj.ReadEdition(manifest); errors.Is(err, cargoproj.ErrNoPackage) {
		return ""
	}
	return manifest
}
