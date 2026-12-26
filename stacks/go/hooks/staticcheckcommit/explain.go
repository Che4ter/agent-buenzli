package staticcheckcommit

import (
	"context"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
)

// explain reports what the hook would do for the folders of the command's `git commit`
// invocations, without running staticcheck or writing anything. It reads what the hook reads: the
// changed files (git diff and ls-files, read only), go.mod and PATH.
func (h hook) explain(ctx context.Context, env model.HookEnv, dirs []string, budget time.Duration) {
	rep := env.Explain
	rep.Line(2, "budget: %s for all packages, then the rest is named as not checked", budget)
	for _, dir := range dirs {
		rep.Line(2, "git commit in: %s", dir)
		top, files, err := changedGoFiles(ctx, dir)
		files, off := env.SwitchedOn(files, top)
		for _, f := range off {
			rep.Line(2, "file: %s: skipped, `stacks = []` switches the Go hooks off there", gotool.RelTo(top, f))
		}
		switch {
		case err != nil:
			rep.Line(2, "decision: skip, the changed files cannot be listed (%s)", err.Error())
			continue
		case top == "":
			rep.Line(2, "decision: skip, not in a Git worktree")
			continue
		case len(files) == 0 && len(off) > 0:
			rep.Line(2, "decision: skip, no changed Go files against HEAD in a project that has the hooks on")
			continue
		case len(files) == 0:
			rep.Line(2, "decision: skip, no changed Go files against HEAD")
			continue
		}
		mods, orphans := byModule(files, top)
		for _, f := range orphans {
			rep.Line(2, "file: %s: skipped, no go.mod above it", gotool.RelTo(top, f))
		}
		for _, m := range mods {
			rep.Line(2, "module: %s", m.root)
			for _, f := range m.files {
				rep.Line(2, "changed file: %s", gotool.RelTo(m.root, f))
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
			rep.Line(2, "workspace: not probed by explain; staticcheck runs with GOWORK=off when the go.work in effect does not list the module")
			rep.Line(2, "decision: if the tool runs, report the findings on the changed lines, each once per agent of a session (packages that do not compile add no finding)")
			rep.Line(2, "module cache: not probed by explain; when every entry of the run is a compile error and one names dependencies that cannot be loaded, the hook logs the cause (%s, %s or %s) and tells it once per agent of a session with the command that fixes it", gonotice.CacheMissing, gonotice.SumMissing, gonotice.NotProvided)
			rep.Line(2, "not checked: with no go binary or toolchain, a too old `go tool staticcheck`, output over the cap, a failed run, a run in which perhaps no package loaded or out of time, the hook names the package folders, and with a list of changed files that git cannot give it names the commit's root, once per agent of a session per module and reason (the budget's line: every run)")
		}
	}
}
