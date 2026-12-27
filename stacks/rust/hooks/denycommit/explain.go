package denycommit

import (
	"context"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

// explainRun reports what the hook would do for the commits in the folders dirs, without running
// cargo-deny or writing anything. It reads what the hook reads: the changed files (git, read only)
// and the manifests.
func explainRun(ctx context.Context, env model.HookEnv, dirs []string, budget time.Duration) {
	rep := env.Explain
	if len(dirs) == 0 {
		rep.Line(2, "decision: skip, the command runs no git commit in a folder the hook can tell")
		return
	}
	rep.Line(2, "budget: %s for all workspaces, then the rest is named as not checked", budget)
	for _, dir := range dirs {
		rep.Line(2, "git commit in: %s", dir)
		c, err := lookUp(ctx, env, dir)
		if err != nil {
			rep.Line(2, "decision: not checked, told once per agent of a session: the changed files cannot be listed (%s)", err.Error())
			continue
		}
		for _, f := range c.changed {
			rep.Line(2, "file: %s, differs from HEAD", cargoproj.RelativeTo(c.top, f))
		}
		if len(c.roots) == 0 {
			rep.Line(2, "decision: skip, %s", c.why())
			continue
		}
		for _, root := range c.roots {
			rep.Line(2, "workspace: %s, rules: %s", root, cargoproj.RelativeTo(c.top, configOf(root, c.top)))
		}
		rep.Line(2, "would run: cargo %s in each workspace (not run by explain)", strings.Join(args, " "))
		rep.Line(2, "decision: report the errors in the workspace and what was not checked, each once per session and agent")
	}
}
