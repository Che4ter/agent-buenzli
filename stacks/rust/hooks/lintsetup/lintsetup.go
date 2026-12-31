// Package lintsetup holds the Rust stack's setup detectors (rust.lints_table and
// rust.min_publish_age) and its part of `buenzli fetch-rules --init`.
//
// Both detectors only read. The lint tables are judged in the workspace the session works in; the
// publish age is one offer for the repository, since cargo reads its configuration upwards. What
// cannot be told, of a workspace or of the whole project, is logged or returned as an error and
// never "missing".
package lintsetup

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	// manifestName is the file that makes a folder a package or a workspace.
	manifestName = "Cargo.toml"
	// maxManifests bounds the tracked manifests that are mapped to their workspaces.
	maxManifests = 200
	// maxWorkspaces bounds the workspaces the items look at.
	maxWorkspaces = 20
	// gitTimeout bounds the git call that lists the manifests (unit: time.Duration).
	gitTimeout = 2 * time.Second
	// margin is how long before the shared deadline the detectors stop their children: a
	// detector that answers after it is dropped, and a child of it may live on (unit:
	// time.Duration).
	margin = time.Second
)

// Detectors are the Rust setup detectors by the `detect` names of their items.
func Detectors() map[string]setup.Detector {
	d := detectors{run: cargoproj.Run}
	return map[string]setup.Detector{
		"rust.lints_table":     d.lintsTable,
		"rust.min_publish_age": d.minPublishAge,
	}
}

// detectors starts the cargo of both items through run.
type detectors struct{ run cargoproj.RunFunc }

// beforeDeadline is ctx, ending margin before its own deadline.
func beforeDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	d, ok := ctx.Deadline()
	if !ok {
		return context.WithCancel(ctx)
	}
	return context.WithDeadline(ctx, d.Add(-margin))
}

// workspaces is findWorkspaces for the probe, shared by the run's detectors.
func workspaces(ctx context.Context, p setup.Probe) ([]string, error) {
	stackRoot := p.StackRoots["rust"]
	v, err := p.Memo("rust.workspaces\x00"+p.Top+"\x00"+stackRoot, func() (any, error) {
		return findWorkspaces(ctx, p.Top, stackRoot)
	})
	roots, _ := v.([]string)
	return roots, err
}

// stackManifest is the Cargo.toml of the folder stackRoot, "" when there is none.
func stackManifest(stackRoot string) string {
	if m := filepath.Join(stackRoot, manifestName); stackRoot != "" && fileio.IsFile(m) {
		return m
	}
	return ""
}

// isWorkspace reports whether the folder ws is a workspace of the project: inside top (the Git
// root, "" without Git) and with a Cargo.toml.
func isWorkspace(ws, top string) bool {
	return (top == "" || fileio.Within(top, ws) || project.Inside(top, ws)) && fileio.IsFile(filepath.Join(ws, manifestName))
}

// findWorkspaces are the workspaces of the repository, sorted, at most maxWorkspaces: those of the
// Cargo.toml files Git tracks below top (the Git root), at most maxManifests of them and none below
// a folder testdata, fixtures, vendor or target, and of the Cargo.toml of stackRoot, which may be
// untracked and is all there is without Git (top ""). The manifest of a crate that cargo vendor
// copied counts in neither place. A workspace below another one of the list is left out: a fuzz
// crate, a test crate, an example.
func findWorkspaces(ctx context.Context, top, stackRoot string) ([]string, error) {
	var manifests []string
	if top != "" {
		args := []string{"ls-files", "-z", "--", "*" + manifestName}
		out, _, code, err := gitrun.Run(ctx, top, args, gitTimeout, false)
		if err != nil {
			return nil, fmt.Errorf("git ls-files: %w", err)
		}
		if code != 0 {
			return nil, fmt.Errorf("git ls-files: exit %d", code)
		}
		for _, rel := range strings.Split(string(out), "\x00") {
			m := filepath.Join(top, filepath.FromSlash(rel))
			if len(manifests) < maxManifests && path.Base(rel) == manifestName &&
				!slices.ContainsFunc(strings.Split(path.Dir(rel), "/"), skippedFolder) && !cargoproj.Vendored(m, top) {
				manifests = append(manifests, m)
			}
		}
	}
	if own := stackManifest(stackRoot); own != "" && !cargoproj.Vendored(own, top) {
		manifests = append(manifests, own)
	}
	var (
		cache    cargoproj.Manifests
		found    []string
		infos    []os.FileInfo // of found: one folder can be spelled in two ways
		lookedAt = map[string]bool{}
	)
	for _, m := range manifests {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ws := cache.WorkspaceRoot(m, top)
		if lookedAt[ws] {
			continue
		}
		lookedAt[ws] = true
		if !isWorkspace(ws, top) {
			continue
		}
		info, err := os.Stat(ws)
		if err != nil || slices.ContainsFunc(infos, func(i os.FileInfo) bool { return os.SameFile(i, info) }) {
			continue
		}
		found, infos = append(found, ws), append(infos, info)
	}
	roots := slices.DeleteFunc(slices.Clone(found), func(ws string) bool {
		return slices.ContainsFunc(found, func(o string) bool { return o != ws && fileio.Within(o, ws) })
	})
	slices.Sort(roots)
	return roots[:min(len(roots), maxWorkspaces)], nil
}

func skippedFolder(name string) bool {
	switch name {
	case "testdata", "fixtures", "vendor", "target":
		return true
	}
	return false
}

// readTOML is the decoded TOML file at path. The error names the path and never quotes the file.
func readTOML(path string) (map[string]any, error) {
	data, err := fileio.Read(path, setup.MaxFileBytes)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	m, err := cargoproj.DecodeTOML(data)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return m, nil
}

// table is the table key of m, nil when it has none.
func table(m map[string]any, key string) map[string]any {
	t, _ := m[key].(map[string]any)
	return t
}

// pathVar is a path as a var of an item: one line of printable characters, its braces doubled so
// that the setup check shows them.
func pathVar(s string) string {
	return strings.NewReplacer("{", "{{", "}", "}}").Replace(notchecked.OneLine(s, 4096))
}

func logSkip(ctx context.Context, item, workspace, reason string) {
	hooklog.EventTo(ctx, cargoproj.LogVariable, map[string]any{
		"event": "setup_check", "item": item, "outcome": "skipped", "workspace": workspace, "reason": reason,
	}, "setup_check")
}
