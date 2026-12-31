// Package staticcheckcommit is the PreToolUse hook `go.staticcheck_commit` (pre_shell): before a
// shell command that runs `git commit`, staticcheck on the packages holding Go files changed against
// HEAD, reporting only the findings on the changed lines, each once per session.
//
// The changed files are staged, unstaged and untracked-not-ignored .go files, from the Git root of
// each `git commit` invocation's folder (`git -C <dir>` and a literal `cd <dir>` before it
// honoured; a commit whose folder is not known is left out, see gitcmd): a superset of what the
// commit takes. The hook is advisory (context, never a block) and fails open: no staticcheck, one
// built with an older Go (too_old) on PATH (the setup item go.staticcheck_tool reports both) leave
// it silent with a log line. A module whose toolchain is not installed, no go binary, a too old `go
// tool staticcheck`, output over the cap, a failed run, a run in which perhaps no package loaded
// and a list of changed files that git cannot give (failed or out of time) are also told, once per
// agent of a session per module and cause, with the folders left unchecked (see gonotice). Packages
// that do not load add no finding of their own, and the packages that import them are not checked:
// staticcheck prints nothing for those. When some packages may have loaded, the message names the
// asked-for folders an error entry names, also when their test variants have findings (those that
// build constraints leave without a Go file in words of their own). An entry that names another
// package, or none ("found packages a and b" is one), does not say which folders it stopped: those
// without a finding outside test files are then named as perhaps stopped, never as broken. When no
// package is known to be loaded, the folders are named as not checked since a package does not
// load, as a perhaps when the entries do not name every folder. A staticcheck.conf that cannot be
// read is no finding: the folders below it are named with that reason, the others without a finding
// as perhaps stopped by it (they may import a package below it), and the log says
// config_unreadable. A run whose every entry is a compile error, one naming dependencies that
// cannot be loaded (see gonotice), is logged with that cause and told once per agent of a session
// per module and cause (shared with vet_changed), with the command that fixes it. staticcheck runs
// per module, in the module root, with GOPROXY=off, so nothing is downloaded,
// and with GOWORK=off when the go.work in effect does not list the module (see gowork). The whole
// run has a budget (option budget_ms, default 30000); packages it leaves unchecked are named in a
// "Not checked by staticcheck (time)" line. The flow around the tool is that of checkrun.
//
// Env: BUENZLI_GO_LOG (append the outcome, module, timing and finding count of each run as JSON
// lines).
package staticcheckcommit

import (
	"context"
	"errors"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gowork"
)

const (
	// defaultBudget is the deadline of one hook run in milliseconds (option budget_ms).
	defaultBudget = 30000
	// logVariable names the log file of the Go hooks.
	logVariable = "BUENZLI_GO_LOG"
	// hookName is the hook field of its log lines.
	hookName = "go.staticcheck_commit"
	// reasonNoneLoaded is the log reason of a run in which no package loaded.
	reasonNoneLoaded = "no package loaded"
	// reasonMaybeNoneLoaded is the log reason of a run without findings whose errors name a package
	// that was not asked for: which of the requested packages it stopped is not known.
	reasonMaybeNoneLoaded = "perhaps no package loaded"
	// reasonConfigUnreadable is the log reason of a run in which every folder asked for is below a
	// staticcheck.conf that cannot be read.
	reasonConfigUnreadable = "config not readable"
	// reasonMaybeNothingChecked is the log reason of another run with such a file and no finding.
	reasonMaybeNothingChecked = "perhaps nothing checked"
)

// check is staticcheck on the modules of a commit.
func check() checkrun.Check {
	return checkrun.Check{
		Hook:        hookName,
		LogVariable: logVariable,
		Language:    "Go",
		Kind:        "Go file",
		Tool:        "staticcheck",
		Header:      "staticcheck on the Go lines this commit changes:",
		Place:       "module",
		Files:       []string{":(glob)**/*.go"},
		Budget:      defaultBudget,
		Group:       checkrun.PerFile(moduleOf),
		Run:         checkrun.Each(run),
		Plan:        plan,
	}
}

// Handler is the hook: on a pre_shell event whose command runs `git commit`, staticcheck's
// findings on the changed Go lines, as advisory context.
func Handler() model.Handler { return check().Commit() }

// missing records that the folders or files at paths were not checked for cause.
type missing func(cause gonotice.Cause, paths ...string)

// run runs staticcheck on the packages of u.
func run(ctx context.Context, job checkrun.Job, u checkrun.Unit) (out checkrun.Outcome) {
	m := newModule(u)
	rec := map[string]any{"module": gotool.RelTo(u.Top, m.root), "tool": "staticcheck", "packages": len(m.dirs)}
	out.Log = rec
	miss := func(cause gonotice.Cause, paths ...string) {
		out.Gaps = append(out.Gaps, gonotice.Gaps(job, m.root, cause, paths...)...)
	}
	late := func(step string) checkrun.Outcome {
		rec["outcome"], rec["step"] = "timeout", step
		names := make([]string, len(m.dirs))
		for i, d := range m.dirs {
			names[i] = job.Name(d)
		}
		out.Gaps = job.Late(names...)
		return out
	}
	if ctx.Err() != nil {
		return late("not started")
	}
	argv, source, err := ResolveTool(ctx, m.root)
	if err != nil {
		maps.Copy(rec, failure(err))
		out.Silent = "the setup item go.staticcheck_tool reports it"
		return out
	}
	rec["source"] = string(source)
	t0 := job.Now()
	env := gotool.Env()
	excluded, err := gowork.Excludes(ctx, m.root, env)
	if excluded {
		env = append(env, gowork.Off)
	}
	if err != nil && ctx.Err() == nil {
		job.Log(ctx, map[string]any{"module": rec["module"], "outcome": "error", "step": "go.work", "detail": err.Error(), "error": string(errkind.Of(err))})
	}
	// before staticcheck, which may take all the time there is
	leftOut, err := gotool.LeftOut(ctx, m.root, env, m.files)
	if err != nil {
		job.Log(ctx, map[string]any{"module": rec["module"], "outcome": "error", "step": "go list", "detail": err.Error(), "error": string(errkind.Of(err))})
	}
	res, err := runStaticcheck(ctx, m.root, env, argv, m.patterns())
	rec["seconds"] = math.Round(job.Now().Sub(t0).Seconds()*100) / 100
	switch {
	case errors.Is(err, errTimeout):
		return late("staticcheck")
	case err != nil:
		maps.Copy(rec, failure(err))
		if cause := uncheckedCause(source, err); cause != "" {
			miss(cause, m.dirs...)
		} else {
			out.Silent = "the setup item go.staticcheck_tool reports it"
		}
	case res.cause != "":
		rec["outcome"], rec["reason"], rec["detail"] = "skipped", string(res.cause), res.detail
		miss(res.cause, m.root)
	case res.notLoaded != "":
		rec["outcome"], rec["reason"], rec["detail"], rec["not_compiling"] = "skipped", res.notLoaded, res.detail, res.compile
		addNotLoaded(miss, m, res)
	default:
		out.Checked = true
		addPartlyLoaded(miss, m, res, leftOut)
		for _, d := range res.findings {
			at := checkrun.Place{File: gotool.InModule(m.root, filepath.FromSlash(d.Location.File)), First: d.Location.Line, Last: d.Location.Line}
			out.Findings = append(out.Findings, checkrun.Finding{Places: []checkrun.Place{at}, Message: d.Message, Code: d.Code})
		}
		maps.Copy(rec, checkedRecord(m, res))
	}
	return out
}

// checkedRecord is what the log says of a run that may have checked packages of m.
func checkedRecord(m module, res result) map[string]any {
	rec := map[string]any{"outcome": "checked"}
	if res.compile > 0 {
		rec["not_compiling"] = res.compile
	}
	if len(res.config) > 0 {
		rec["config_unreadable"] = true
		detail := gotool.FirstLine(res.config[0].Message)
		if file := res.config[0].Location.File; file != "" {
			detail = file + ": " + detail
		}
		rec["detail"] = detail
		if len(res.findings) == 0 { // nothing shows that a package was checked
			rec["outcome"], rec["reason"] = "skipped", reasonMaybeNothingChecked
			if _, rest := m.belowConfig(res.config); len(rest) == 0 {
				rec["reason"] = reasonConfigUnreadable
			}
		}
	}
	if res.importersUnchecked {
		rec["importers_unchecked"] = true
	}
	return rec
}

// addNotLoaded records the folders of a run in which no package is known to be loaded: those that
// build constraints leave without a Go file apart.
func addNotLoaded(miss missing, m module, res result) {
	excluded, rest := m.split(res.failed.excluded)
	cause := gonotice.StaticcheckNoPackage
	if res.notLoaded == reasonMaybeNoneLoaded {
		cause = gonotice.StaticcheckNoPackageMaybe
	}
	miss(cause, rest...)
	miss(gonotice.StaticcheckExcluded, excluded...)
}

// addPartlyLoaded records what a run that may have checked some packages left unchecked: the
// folders below an unreadable staticcheck.conf, those that an entry names, and, when such a file or
// an entry naming another package or none may have stopped others, the rest without a finding
// outside test files (such a finding shows that its package loaded). A changed file of leftOut, which
// this host does not build, is named when its folder is not.
func addPartlyLoaded(miss missing, m module, res result, leftOut []string) {
	found := map[string]bool{}
	for _, d := range res.findings {
		if file := gotool.InModule(m.root, filepath.FromSlash(d.Location.File)); !strings.HasSuffix(file, "_test.go") {
			found[filepath.Dir(file)] = true
		}
	}
	below, _ := m.belowConfig(res.config)
	broken, _ := m.split(res.failed.broken)
	excluded, _ := m.split(res.failed.excluded)
	for _, dir := range m.dirs {
		switch {
		case slices.Contains(below, dir):
			miss(gonotice.StaticcheckConfig, dir)
		case slices.Contains(broken, dir):
			miss(gonotice.StaticcheckPartial, dir)
		case slices.Contains(excluded, dir):
			miss(gonotice.StaticcheckExcluded, dir)
		case found[dir]:
		case len(res.config) > 0:
			miss(gonotice.StaticcheckConfigMaybe, dir)
		case res.failed.unclear:
			miss(gonotice.StaticcheckMaybe, dir)
		}
	}
	for _, file := range leftOut {
		if !slices.Contains(slices.Concat(below, broken, excluded), filepath.Dir(file)) {
			miss(gonotice.StaticcheckExcludedFile, file)
		}
	}
}

// uncheckedCause is the cause of the notice for a failed run, "" when it is only logged: a too old
// staticcheck on PATH and no staticcheck, which the setup item go.staticcheck_tool reports (it
// never runs `go tool staticcheck`).
func uncheckedCause(source Source, err error) gonotice.Cause {
	switch {
	case errors.Is(err, errNoGo):
		return gonotice.StaticcheckNoGo
	case errors.Is(err, gotool.ErrToolchain):
		return gonotice.StaticcheckNoToolchain
	case errors.Is(err, errCut):
		return gonotice.StaticcheckOverCap
	case errors.Is(err, ErrToolTooOld) && source == SourceGoTool:
		return gonotice.StaticcheckTooOld
	case errors.Is(err, errFailed):
		return gonotice.StaticcheckFailed
	}
	return ""
}

// failure is what the log says of a staticcheck that did not run or failed: no tool (no_tool), one
// too old for the Go toolchain (too_old), no go binary, the module's toolchain not installed, an
// output over the cap, or a failed run.
func failure(err error) map[string]any {
	reason := ""
	switch {
	case errors.Is(err, ErrNoTool):
		reason = "no_tool"
	case errors.Is(err, ErrToolTooOld):
		reason = "too_old"
	case errors.Is(err, errNoGo):
		reason = "no go binary"
	case errors.Is(err, errCut):
		reason = "output over the cap"
	case errors.Is(err, gotool.ErrToolchain):
		reason = "toolchain not available"
	default:
		return map[string]any{"outcome": "error", "detail": err.Error(), "error": string(errkind.Of(err))}
	}
	return map[string]any{"outcome": "skipped", "reason": reason, "detail": err.Error()}
}

// plan is what run would do with u. It reads go.mod and PATH.
func plan(ctx context.Context, u checkrun.Unit) (steps []string, skip string) {
	argv, source, err := ResolveTool(ctx, u.Root)
	if err != nil {
		return nil, err.Error()
	}
	command := strings.Join(argv, " ")
	lines := []string{"tool: " + command + " (" + string(source) + ")"}
	if source == SourcePath {
		lines = append(lines, "tool build: not probed by explain; a staticcheck built with an older Go than the installed one fails and the hook stays silent (logged too_old); the setup check reports that as go.staticcheck_tool")
	}
	return append(lines,
		"would run: "+command+" -f json "+strings.Join(newModule(u).patterns(), " ")+" in "+u.Root+" with GOPROXY=off (not run by explain)",
		"workspace: not probed by explain; staticcheck runs with GOWORK=off when the go.work in effect does not list the module",
		"module cache: not probed by explain; dependencies that cannot be loaded are told with the command that fixes it"), ""
}
