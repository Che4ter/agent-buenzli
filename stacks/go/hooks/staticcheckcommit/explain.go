package staticcheckcommit

import (
	"context"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/modcache"
)

// explain reports what the hook would do for the folders of the command's `git commit`
// invocations, without running staticcheck or writing anything. It reads what the hook reads: the
// changed files (git diff and ls-files, read only), go.mod and PATH.
func (h hook) explain(ctx context.Context, rep *explain.Report, dirs []string, budget time.Duration) {
	rep.Line(2, "budget: %s for all packages, then the rest is named as not checked", budget)
	for _, dir := range dirs {
		rep.Line(2, "git commit in: %s", dir)
		top, files, err := changedGoFiles(ctx, dir)
		switch {
		case err != nil:
			rep.Line(2, "decision: skip, the changed files cannot be listed (%s)", err.Error())
			continue
		case top == "":
			rep.Line(2, "decision: skip, not in a Git worktree")
			continue
		case len(files) == 0:
			rep.Line(2, "decision: skip, no changed Go files against HEAD")
			continue
		}
		mods, orphans := byModule(files, top)
		for _, f := range orphans {
			rep.Line(2, "file: %s: skipped, no go.mod above it", relTo(top, f))
		}
		for _, m := range mods {
			rep.Line(2, "module: %s", m.root)
			for _, f := range m.files {
				rep.Line(2, "changed file: %s", relTo(m.root, f))
			}
			argv, source, err := ResolveTool(ctx, m.root)
			if err != nil {
				rep.Line(2, "decision: skip, %s", err.Error())
				continue
			}
			rep.Line(2, "tool: %s (%s)", strings.Join(argv, " "), source)
			if source == SourcePath {
				rep.Line(2, "tool build: not probed by explain; a staticcheck built with an older Go than the installed one fails and the hook stays silent (logged too_old); the setup check reports that as go.staticcheck_tool")
			}
			rep.Line(2, "would run: %s -f json %s in %s with GOPROXY=off GOTOOLCHAIN=local (not run by explain)",
				strings.Join(argv, " "), strings.Join(m.patterns(), " "), m.root)
			rep.Line(2, "decision: if the tool runs, report the findings on the changed lines, each once per agent of a session (silent for packages that do not compile)")
			rep.Line(2, "module cache: not probed by explain; when every entry of the run is a compile error naming dependencies missing from the module cache, the hook logs %s and tells it once per agent of a session (run go mod download)", modcache.Reason)
		}
	}
}
