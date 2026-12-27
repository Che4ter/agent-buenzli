package credochanged

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrun"
)

// explainFile reports what Handle would do for one Elixir file of the event, without taking the
// lock, creating _build or running Credo. It reads what the hook reads: the changed lines (git
// ls-files and diff, read only) and the runner (mise ls and mise which, read only).
func explainFile(ctx context.Context, rep *explain.Report, root string, edited model.EditedFile) {
	rel, err := filepath.Rel(root, edited.Path)
	if err != nil {
		rel = edited.Path
	}
	rep.Line(2, "file: %s", rel)
	rep.Line(2, "mix root: %s", root)
	if !fileio.IsFile(edited.Path) {
		rep.Line(2, "decision: skip, the file does not exist")
		return
	}
	lines, all, err := changes.ChangedLines(ctx, root, edited, lookupCap)
	if err != nil {
		var le *changes.LookupError
		detail := err.Error()
		if errors.As(err, &le) {
			detail = le.Detail
		}
		rep.Line(2, "decision: not checked, told once per agent of a session: the changed lines cannot be read (%s)", detail)
		return
	}
	source := "the diff against HEAD"
	if !edited.ByDiff {
		source = "the new text of the edit"
	}
	switch {
	case all:
		rep.Line(2, "changed lines: whole file (%s gives none: untracked file, no HEAD commit or no Git repository)", source)
	case len(lines) == 0:
		rep.Line(2, "changed lines: none (of %s)", source)
		rep.Line(2, "decision: skip, no changed lines")
		return
	default:
		nums := make([]int, 0, len(lines))
		for n := range lines {
			nums = append(nums, n)
		}
		slices.Sort(nums)
		text := make([]string, len(nums))
		for i, n := range nums {
			text[i] = strconv.Itoa(n)
		}
		rep.Line(2, "changed lines: %s (of %s)", strings.Join(text, ", "), source)
	}
	mix, err := mixrun.Resolve(ctx, root, nil, probeTimeout)
	if err != nil {
		rep.Line(2, "decision: not checked, told once per agent of a session: mise cannot resolve mix (%s)", err.Error())
		return
	}
	rep.Line(2, "would run: %s credo --strict --format json --mute-exit-status %s (runner %s; not run by explain)",
		strings.Join(mix.Args, " "), rel, mix.Runner)
	rep.Line(2, "decision: report the Credo issues on those lines; blocking checks stop the edit (the size of the report is not estimated); a file Credo does not check is told as Not checked")
}
