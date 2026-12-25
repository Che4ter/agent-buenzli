package fmtchanged

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

// explainRun reports what the hook would do for the event, without running rustfmt or cargo or
// writing anything. It reads what the hook reads: the manifests and the changed lines (git, read
// only).
func explainRun(ctx context.Context, rep *explain.Report, ev model.Event, budget time.Duration) {
	rep.Line(2, "budget: %s for all files, then the rest is named as not checked", budget)
	check, skipped := targets(ev)
	for _, s := range skipped {
		rep.Line(2, "file: %s: skipped, %s", s[0], s[1])
	}
	for _, s := range check {
		explainFile(ctx, rep, ev, s)
	}
}

func explainFile(ctx context.Context, rep *explain.Report, ev model.Event, s target) {
	dir := filepath.Dir(s.manifest)
	rep.Line(2, "file: %s", cargoproj.RelativeTo(ev.Cwd, s.edit.Path))
	set, all, err := changes.ChangedLines(ctx, dir, s.edit, lookupCap)
	switch {
	case err != nil:
		rep.Line(2, "decision: skip, the changed lines cannot be read (%s)", err.Error())
		return
	case all:
		rep.Line(2, "changed lines: whole file (untracked file, no HEAD commit, new text not found or git failed)")
	case len(set) == 0:
		rep.Line(2, "changed lines: none")
		rep.Line(2, "decision: skip, no changed lines")
		return
	default:
		var nums []string
		for _, n := range slices.Sorted(maps.Keys(set)) {
			nums = append(nums, strconv.Itoa(n))
		}
		rep.Line(2, "changed lines: %s", strings.Join(nums, ", "))
	}
	stated, err := cargoproj.ReadEdition(s.manifest)
	edition := stated.Value
	switch {
	case errors.Is(err, cargoproj.ErrNoPackage):
		rep.Line(2, "decision: skip, %s", skipNoPackage)
		return
	case err != nil:
		rep.Line(2, "decision: tell that the edition cannot be read (%s)", err.Error())
		return
	case stated.Inherited:
		edition = "<inherited>"
		rep.Line(2, "edition: inherited from the workspace, read with cargo metadata (not run by explain)")
	default:
		rep.Line(2, "edition: %s", edition)
	}
	rep.Line(2, "would run: rustfmt %s, in %s, the file on standard input (not run by explain)", strings.Join(rustfmtArgs(edition), " "), cargoproj.RelativeTo(ev.Cwd, filepath.Dir(s.edit.Path)))
	rep.Line(2, "decision: report where it would change one of those lines, once per session and agent")
}
