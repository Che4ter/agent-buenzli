package vetchanged

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
)

// explainModule reports what the hook would do for the edited files of one module, without taking
// the lock, draining the queue, running a Go tool or writing anything. It reads what the hook
// reads: the changed lines (git ls-files and diff, read only).
func (h hook) explainModule(ctx context.Context, rep *explain.Report, dataDir, mod string, files []string) {
	rep.Line(2, "module: %s", mod)
	if lock, _ := h.statePaths(dataDir, mod); lock != "" {
		rep.Line(2, "lock: %s (waits up to %s, then queues the files for the next run)", lock, lockWait)
	} else {
		rep.Line(2, "lock: none (no data or cache folder; every run checks)")
	}
	var dirs []string
	for _, f := range files {
		rel := gotool.RelTo(mod, f)
		rep.Line(2, "file: %s", rel)
		lines, all, err := changes.LinesSinceHead(ctx, mod, f, lookupCap)
		var le *changes.LookupError
		switch {
		case errors.Is(err, changes.ErrGit):
			rep.Line(2, "decision: not checked, and told as `git failed` (%s)", err.Error())
			continue
		case errors.As(err, &le):
			rep.Line(2, "decision: skip, the changed lines cannot be read (%s)", le.Detail)
			continue
		case err != nil:
			rep.Line(2, "decision: skip, the changed lines cannot be read (%s)", err.Error())
			continue
		case all:
			rep.Line(2, "changed lines: whole file (untracked file, no HEAD commit or no Git repository)")
		case len(lines) == 0:
			rep.Line(2, "changed lines: none since HEAD")
			rep.Line(2, "decision: skip, no changed lines")
			continue
		default:
			nums := slices.Sorted(maps.Keys(lines))
			text := make([]string, len(nums))
			for i, n := range nums {
				text[i] = strconv.Itoa(n)
			}
			rep.Line(2, "changed lines: %s (since HEAD)", strings.Join(text, ", "))
		}
		rep.Line(2, "would run: gofmt -l %s (not run by explain)", rel)
		if d := filepath.Dir(f); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	if len(dirs) > 0 {
		rep.Line(2, "would run: go list -e -find on their folders (not run by explain); a changed file that this host's build leaves out is told as not checked, and a folder with no other changed file is not vetted")
	}
	for _, d := range dirs {
		rep.Line(2, "would run: go vet on the package in %s, in %s with GOPROXY=off GOTOOLCHAIN=local (not run by explain)", gotool.RelTo(mod, d), mod)
	}
	if len(dirs) > 0 {
		rep.Line(2, "workspace: not probed by explain; go vet runs with GOWORK=off when the go.work in effect does not list the module")
	}
	if len(dirs) > 0 {
		rep.Line(2, "decision: report the gofmt and vet findings on those lines, each once per session (silent while the package does not load or parse)")
		rep.Line(2, "module cache: not probed by explain; when go cannot load the package because of the module's dependencies, the hook logs the cause (%s, %s or %s) and tells it once per agent of a session with the command that fixes it", gonotice.CacheMissing, gonotice.SumMissing, gonotice.NotProvided)
		rep.Line(2, "not checked: with no go binary or toolchain, output over the cap, out of time, a go vet, go list or go env that fails for another reason, a package it imports that does not build, an analyzer that fails, no gofmt, or a lock or queue that cannot be used, the hook names the package folders or files, once per agent of a session per module and reason (per folder or file where the reason is its own)")
	}
}
