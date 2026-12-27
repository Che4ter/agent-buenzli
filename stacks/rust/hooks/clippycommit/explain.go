package clippycommit

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

// explainRun reports what the hook would do for the commits of ev in the folders dirs, without
// running cargo or writing anything. It reads what the hook reads: the changed files and lines
// (git, read only) and the manifests.
func explainRun(ctx context.Context, env model.HookEnv, ev model.Event, dirs []string, budget time.Duration) {
	rep := env.Explain
	if len(dirs) == 0 {
		rep.Line(2, "decision: skip, the command runs no git commit in a folder the hook can tell")
		return
	}
	rep.Line(2, "budget: %s for all packages, then the rest is named as not checked", budget)
	for _, dir := range dirs {
		rep.Line(2, "git commit in: %s", dir)
		top, files, err := cargoproj.ChangedFiles(ctx, dir)
		files, off := env.SwitchedOn(files, top)
		for _, f := range off {
			rep.Line(2, "file: %s: skipped, `stacks = []` switches the Rust hooks off there", cargoproj.RelativeTo(top, f))
		}
		switch {
		case err != nil:
			rep.Line(2, "decision: not checked, told once per agent of a session: the changed files cannot be listed (%s)", err.Error())
			continue
		case top == "":
			rep.Line(2, "decision: skip, not in a Git worktree")
			continue
		case len(files) == 0 && len(off) > 0:
			rep.Line(2, "decision: skip, no changed Rust files against HEAD in a project that has the hooks on")
			continue
		case len(files) == 0:
			rep.Line(2, "decision: skip, no changed Rust files against HEAD")
			continue
		}
		explainFiles(ctx, rep, ev, top, files)
	}
}

func explainFiles(ctx context.Context, rep *explain.Report, ev model.Event, top string, files []string) {
	var roots []string
	for _, file := range files {
		name := cargoproj.RelativeTo(ev.Cwd, file)
		if cargoproj.Vendored(file, top) {
			rep.Line(2, "file: %s: skipped, vendored", name)
			continue
		}
		set, all, err := changes.LinesSinceHead(ctx, top, file, lookupCap)
		manifest, ok := cargoproj.NearestManifest(filepath.Dir(file), top)
		if ok {
			_, err := cargoproj.ReadEdition(manifest)
			ok = !errors.Is(err, cargoproj.ErrNoPackage)
		}
		switch {
		case !ok:
			rep.Line(2, "file: %s: skipped, no_package", name)
			continue
		case cargoproj.Gone(file):
			rep.Line(2, "file: %s, deleted", name)
		case err != nil:
			rep.Line(2, "file: %s: the changed lines cannot be read (%s)", name, err.Error())
			continue
		case all:
			rep.Line(2, "file: %s, every line (untracked file, no HEAD commit or no Git repository)", name)
		case len(set) == 0:
			rep.Line(2, "file: %s, no new line (lines were only deleted, or its mode changed)", name)
		case len(set) == 1:
			rep.Line(2, "file: %s, 1 changed line", name)
		default:
			rep.Line(2, "file: %s, %d changed lines", name, len(set))
		}
		if root := cargoproj.WorkspaceRoot(manifest, top); !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	for _, root := range roots {
		rep.Line(2, "workspace: %s (as the manifests tell it; the hook asks cargo metadata, not run by explain)", root)
		rep.Line(2, "would run: cargo %s, with -p for each package of the files and --lib when one has a library (not run by explain)", strings.Join(args(nil), " "))
		rep.Line(2, "would then run, in the time left: the same with --workspace for -p, when other packages use one of these whose library may have changed, or a compile error stopped one of these alone (not run by explain)")
		rep.Line(2, "decision: report the findings on the changed lines and what was not checked, each once per session and agent; the changed packages there was no time for at every commit")
	}
}
