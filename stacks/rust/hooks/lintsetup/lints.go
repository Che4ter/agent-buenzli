package lintsetup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

// maxListed is how many names a var lists.
const maxListed = 5

// lintState says what is missing of a workspace's lint tables: the var "state".
type lintState string

const (
	lintsMissing      lintState = "missing"       // no table anywhere
	lintsNotInherited lintState = "not_inherited" // a [workspace.lints] that members do not inherit
)

// lintsTable is the item rust.lints_table: a workspace in which neither the workspace nor a member
// has a lint table, or which has [workspace.lints] and a member without a [lints] table. A member
// with a table of its own is left alone. The members are cargo's; a workspace cargo cannot read
// is skipped, the hooks tell why.
//
// It is one offer in one place: the workspace of the stack root's Cargo.toml, else the first of the
// repository's workspaces with a finding. A decline there is never followed by another workspace.
func (d detectors) lintsTable(ctx context.Context, p setup.Probe) (setup.Result, error) {
	ctx, cancel := beforeDeadline(ctx)
	defer cancel()
	roots, err := lintWorkspaces(ctx, p)
	if err != nil {
		return setup.Result{}, err
	}
	for _, ws := range roots {
		if p.Declined != nil && p.Declined(p.ItemID, ws) {
			return setup.Result{Missing: true, Root: ws}, nil // the setup check shows it as declined
		}
	}
	for _, ws := range roots {
		if ctx.Err() != nil {
			break
		}
		vars, err := d.checkLints(ctx, ws)
		if err != nil {
			logSkip(ctx, p.ItemID, ws, err.Error())
			continue
		}
		if vars != nil {
			vars["workspace"] = setup.Names(ws)
			return setup.Result{Missing: true, Root: ws, Vars: vars}, nil
		}
	}
	return setup.Result{}, ctx.Err()
}

// lintWorkspaces are the workspaces the lint item judges: the one of the stack root's Cargo.toml
// alone, and none when that is a crate that cargo vendor copied. A stack root without one is the Git root of a project whose buenzli.toml lists rust, and
// then they are all of the repository's.
func lintWorkspaces(ctx context.Context, p setup.Probe) ([]string, error) {
	own := stackManifest(p.StackRoots["rust"])
	if own == "" {
		return workspaces(ctx, p)
	}
	if cargoproj.Vendored(own, p.Top) {
		return nil, nil
	}
	if ws := cargoproj.WorkspaceRoot(own, p.Top); isWorkspace(ws, p.Top) {
		return []string{ws}, nil
	}
	return nil, nil
}

// checkLints is the item's vars for the workspace ws, nil when nothing is missing there.
func (d detectors) checkLints(ctx context.Context, ws string) (map[string]string, error) {
	meta, out, err := cargoproj.ReadMetadata(ctx, d.run, ws)
	if err != nil {
		reason, detail := cargoproj.Failure(out, err, ws, filepath.Join(ws, manifestName))
		return nil, fmt.Errorf("cargo metadata: %s %s", reason, detail)
	}
	// Cargo's own answer wins over the reading of the manifests; only a workspace that is this
	// folder is judged, so that the answer and the decline are about the same folder.
	if meta.Root == "" || !project.SameDir(ws)(meta.Root) {
		return nil, errors.New("cargo names another workspace: " + meta.Root)
	}
	if len(meta.Packages) == 0 {
		return nil, nil
	}
	root, err := readTOML(filepath.Join(ws, manifestName))
	if err != nil {
		return nil, err
	}
	_, shared := table(root, "workspace")["lints"]
	anyTable, binary := shared, false
	var without, libraries []string
	for _, pkg := range meta.Packages {
		m, err := readTOML(pkg.Manifest)
		if err != nil {
			return nil, err
		}
		if _, ok := m["lints"]; ok {
			anyTable = true
		} else {
			without = append(without, pkg.Name)
		}
		binary = binary || pkg.HasBin()
		if pkg.HasLib() {
			libraries = append(libraries, pkg.Name)
		}
	}
	state, kind := lintsMissing, "library"
	switch {
	case shared && len(without) > 0:
		// The project's own table is never replaced: the members only inherit it.
		state, kind, libraries = lintsNotInherited, "none", nil
	case anyTable:
		return nil, nil
	case binary:
		kind = "binary"
	default:
		libraries = nil // a library needs no line of its own beside the library table
	}
	return map[string]string{"state": string(state), "table": kind, "libraries": list(libraries), "members": list(without)}, nil
}

// list is the names, sorted, as a var: at most maxListed of them, "none" for none.
func list(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	slices.Sort(names)
	more := len(names) - maxListed
	if more > 0 {
		names = names[:maxListed]
	}
	out := setup.Names(strings.Join(names, ", "))
	if more > 0 {
		out += fmt.Sprintf(" and %d more", more)
	}
	return out
}
