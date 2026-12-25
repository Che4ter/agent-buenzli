// Package cargoproj finds the Rust project of a path, reads its Cargo manifests and `cargo
// metadata`, and starts the child processes of the Rust hooks.
package cargoproj

import (
	"context"
	"errors"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/userdirs"
)

// LogVariable names the environment variable that holds the log file of the Rust hooks.
const LogVariable = "BUENZLI_RUST_LOG"

const manifestName = "Cargo.toml"

// PackageRoot is the stack detector `rust.package_root`: the folder of the nearest regular
// Cargo.toml at or above start, not above top (without Git, top is "": up to, not including, the
// home folder, and never the file-system root). The folder is spelled as start is. A stat error
// other than "not there" is returned when no root was found.
//
// A project with Git whose root buenzli.toml lists "rust" counts as a Rust project even when no
// manifest is found (the crates are nested): the root is then top. Shell events, which detect from
// the working folder or that of a commit, rely on this.
func PackageRoot(ctx context.Context, start, top string) (string, error) {
	var firstErr error
	for dir := range ancestors(start, top) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		info, err := os.Stat(filepath.Join(dir, manifestName))
		switch {
		case err == nil && info.Mode().IsRegular():
			return dir, nil
		case err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) && firstErr == nil:
			firstErr = err
		}
	}
	if top != "" && ctx.Err() == nil && configListsRust(top) {
		return top, nil
	}
	return "", firstErr
}

// NearestManifest is the absolute path of the regular Cargo.toml at or above the folder dir, with
// the bounds of PackageRoot; ok is false when there is none.
func NearestManifest(dir, top string) (manifest string, ok bool) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	for d := range ancestors(abs, top) {
		if m := filepath.Join(d, manifestName); fileio.IsFile(m) {
			return m, true
		}
	}
	return "", false
}

// Manifests reads each Cargo.toml once, for a caller that asks for the workspaces of many
// manifests. The zero value is ready. It does not see a later change of a file, and it is not safe
// for concurrent use.
type Manifests struct{ read map[string]decoded }

type decoded struct {
	m   map[string]any
	err error
}

func (c *Manifests) manifest(path string) (map[string]any, error) {
	d, ok := c.read[path]
	if !ok {
		d.m, d.err = readManifest(path)
		if c.read == nil {
			c.read = map[string]decoded{}
		}
		c.read[path] = d
	}
	return d.m, d.err
}

// WorkspaceRoot is the folder of the workspace that the manifest (an absolute path) belongs to,
// read from the manifests alone: the manifest's own folder if it has [workspace]; the folder its
// package.workspace names; else, going up to top, what the first manifest above says that has a
// [workspace] not excluding this one (its folder) or a package.workspace (the folder named); else
// its own folder. A folder named by package.workspace is not checked: it may be missing or lie
// outside top. Cargo goes on upwards from a [workspace] that excludes its own folder; this stops
// there. A manifest that cannot be read or parsed counts as having neither.
func WorkspaceRoot(manifest, top string) string {
	return new(Manifests).WorkspaceRoot(manifest, top)
}

// WorkspaceRoot is the function WorkspaceRoot, reading each manifest once.
func (c *Manifests) WorkspaceRoot(manifest, top string) string {
	own := filepath.Dir(manifest)
	m, err := c.manifest(manifest)
	if err == nil {
		if _, ok := m["workspace"]; ok {
			return own
		}
		if to, ok := packageTable(m)["workspace"].(string); ok {
			return resolve(own, to)
		}
	}
	for dir := range ancestors(own, top) {
		if dir == own {
			continue
		}
		above, err := c.manifest(filepath.Join(dir, manifestName))
		if err != nil {
			continue
		}
		if ws, ok := above["workspace"].(map[string]any); ok && !excludes(ws, dir, manifest) {
			return dir
		}
		if to, ok := packageTable(above)["workspace"].(string); ok {
			return resolve(dir, to)
		}
	}
	return own
}

// excludes reports whether the [workspace] table ws of the folder root leaves manifest out, as
// cargo decides it: the manifest is below an exclude entry and below no members entry. An entry is
// a literal path prefix, relative to root or absolute: a glob matches nothing (so a member glob
// does not win over exclude), and cargo does not resolve "..", so an entry holding it matches
// nothing either. On Windows the comparison ignores case, which cargo's does not.
func excludes(ws map[string]any, root, manifest string) bool {
	covers := func(key string) bool {
		list, _ := ws[key].([]any)
		return slices.ContainsFunc(list, func(v any) bool {
			s, ok := v.(string)
			return ok && !slices.Contains(strings.Split(filepath.ToSlash(s), "/"), "..") && fileio.Within(resolve(root, s), manifest)
		})
	}
	return covers("exclude") && !covers("members")
}

// resolve is the "/"-separated or absolute path of a manifest value, taken against the folder dir.
func resolve(dir, path string) string {
	path = filepath.FromSlash(path)
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

// InBuildFolder reports whether path lies below a folder "target" that sits beside a Cargo.toml,
// looking no higher than top (bounds as in PackageRoot). path need not exist.
func InBuildFolder(path, top string) bool {
	below := ""
	for dir := range ancestors(filepath.Dir(path), top) {
		if below == "target" && fileio.IsFile(filepath.Join(dir, manifestName)) {
			return true
		}
		below = filepath.Base(dir)
	}
	return false
}

// Vendored reports whether the file at path belongs to a crate that `cargo vendor` copied: the
// nearest Cargo.toml at or above its folder (bounds as in PackageRoot) has beside it the checksum
// file that cargo writes there. The crate at top, the Git root, is never one: a public fork keeps
// that file there. Without Git (top "") no folder is known to be the project's own, so a project
// that holds the file is taken for a vendored crate.
func Vendored(path, top string) bool {
	manifest, ok := NearestManifest(filepath.Dir(path), top)
	if !ok {
		return false
	}
	dir := filepath.Dir(manifest)
	return !project.SameDir(top)(dir) && fileio.IsFile(filepath.Join(dir, ".cargo-checksum.json"))
}

// ancestors yields start and the folders above it, up to and including top. Without Git (top "")
// it stops below the home folder and before the file-system root. top and the home folder are
// matched as the same folder (os.SameFile), whatever their spelling.
func ancestors(start, top string) iter.Seq[string] {
	return func(yield func(string) bool) {
		nogit := top == ""
		bound := top
		if nogit {
			bound = userdirs.Home()
		}
		isBound := project.SameDir(bound)
		for dir := start; ; dir = filepath.Dir(dir) {
			atRoot := filepath.Dir(dir) == dir
			if nogit && (atRoot || isBound(dir)) {
				return
			}
			if !yield(dir) || atRoot || isBound(dir) {
				return
			}
		}
	}
}

// configListsRust reports whether the stacks list of <top>/buenzli.toml holds "rust"; a config
// that cannot be read or parsed lists nothing.
func configListsRust(top string) bool {
	pc, err := fetchrules.ReadConfig(top)
	if err != nil {
		return false
	}
	list, _ := pc.Raw()["stacks"].([]any)
	return slices.ContainsFunc(list, func(v any) bool { s, _ := v.(string); return s == "rust" })
}
