package denycommit

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	manifestName = "Cargo.toml"
	lockName     = "Cargo.lock"
	configName   = "deny.toml"
	// exceptionsName is the file of license exceptions beside the configuration.
	exceptionsName = "deny.exceptions.toml"
)

// configs is where cargo-deny looks for its configuration in a folder, in its order
// (src/cargo-deny/common.rs of 0.22.3, default_config_path).
var configs = []string{configName, "." + configName, ".cargo/" + configName, ".config/" + configName}

// watched is the names of the files whose change makes a check worth its time.
var watched = []string{manifestName, lockName, configName, "." + configName, exceptionsName, "." + exceptionsName}

// workspaces groups the changed files by the workspaces that cargo-deny would judge otherwise for them.
func workspaces(ctx context.Context, job checkrun.Job, top string, files []string) (g checkrun.Groups) {
	var read cargoproj.Manifests
	for _, file := range files {
		why := ""
		switch {
		case cargoproj.InBuildFolder(file, top):
			why = "build folder"
		case cargoproj.Vendored(file, top):
			why = "vendored"
		}
		if why != "" {
			g.Left = append(g.Left, checkrun.Left{File: file, Why: why})
			continue
		}
		roots, err := workspacesOf(ctx, &read, file, top)
		if err != nil {
			what := "the workspaces that " + job.Name(file) + " is for"
			if ctx.Err() != nil {
				g.Gaps = append(g.Gaps, job.Late(what)...)
				return g
			}
			g.Gaps = append(g.Gaps, job.GitFailed(file, what))
			continue
		}
		if len(roots) == 0 {
			g.Left = append(g.Left, checkrun.Left{File: file, Why: "no cargo-deny configuration"})
		}
		for _, root := range roots {
			at := slices.IndexFunc(g.Units, func(u checkrun.Unit) bool { return u.Root == root })
			if at < 0 {
				at, g.Units = len(g.Units), append(g.Units, checkrun.Unit{Root: root})
			}
			g.Units[at].Files = append(g.Units[at].Files, file)
		}
	}
	return g
}

// workspacesOf is the workspaces with a configuration that the changed file matters to: for a
// manifest or a lock file the one it belongs to, for a configuration those that it applies to.
func workspacesOf(ctx context.Context, read *cargoproj.Manifests, file, top string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, name := filepath.Dir(file), filepath.Base(file)
	if name == manifestName || name == lockName {
		manifest, ok := cargoproj.NearestManifest(dir, top)
		if !ok {
			return nil, nil // deleted, with nothing above it
		}
		root := read.WorkspaceRoot(manifest, top)
		if configOf(root, top) == "" {
			return nil, nil
		}
		return []string{root}, nil
	}
	dir = configFolder(file)
	manifests := []string{filepath.Join(dir, manifestName)}
	if !fileio.IsFile(manifests[0]) { // else it applies to no other workspace, see configOf
		var err error
		if manifests, err = changes.Tracked(ctx, top, cargoproj.Named(manifestName)); err != nil {
			return nil, err
		}
	}
	var roots []string
	for _, m := range manifests {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !fileio.Within(dir, m) || !fileio.IsFile(m) || cargoproj.Vendored(m, top) {
			continue
		}
		root := read.WorkspaceRoot(m, top)
		if slices.Contains(roots, root) || !fileio.Within(dir, root) {
			continue
		}
		// A configuration nearer to the workspace wins. One in dir or above it is the changed one, or
		// what applies now that the changed one is deleted.
		if config := configOf(root, top); config != "" && fileio.Within(configFolder(config), dir) {
			roots = append(roots, root)
		}
	}
	return roots, nil
}

// configFolder is the folder that the configuration file is for: its own, or the one that holds the
// .cargo or .config it lies in.
func configFolder(file string) string {
	dir := filepath.Dir(file)
	if base := filepath.Base(dir); base == ".cargo" || base == ".config" {
		return filepath.Dir(dir)
	}
	return dir
}

// configOf is the configuration that cargo-deny takes for the workspace folder root, "" when there
// is none that is meant for it: one in root itself, or in the nearest folder above, not above top,
// that has one, unless a Cargo.toml lies on the way. cargo-deny would take that one too, but it is
// the configuration of another workspace, such as that of a crate beside its fuzz crate.
func configOf(root, top string) string {
	for dir := range project.Ancestors(root, top) {
		if dir != root && fileio.IsFile(filepath.Join(dir, manifestName)) {
			return ""
		}
		for _, name := range configs {
			if path := filepath.Join(dir, filepath.FromSlash(name)); fileio.IsFile(path) {
				return path
			}
		}
	}
	return ""
}
