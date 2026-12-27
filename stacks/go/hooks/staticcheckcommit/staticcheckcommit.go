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
// per module, in the module root, with GOPROXY=off and GOTOOLCHAIN=local, so nothing is downloaded,
// and with GOWORK=off when the go.work in effect does not list the module (see gowork). The whole
// run has a budget (option budget_ms, default 30000); packages it leaves unchecked are named in a
// "Not checked (time)" line.
//
// Env: BUENZLI_GO_LOG (append the outcome, module, timing and finding count of each run as JSON
// lines).
package staticcheckcommit

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/gitcmd"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gowork"
)

const (
	// maxFindings is how many findings the message lists (count of findings).
	maxFindings = 12
	// defaultBudget is the deadline of one hook run in milliseconds (option budget_ms).
	defaultBudget = 30000
	// lookupCap caps the changed-lines lookup of one file (unit: time.Duration).
	lookupCap = 5 * time.Second
	// logVariable names the log file of the Go hooks.
	logVariable = "BUENZLI_GO_LOG"
	// hookName is the hook field of its log lines.
	hookName = "go.staticcheck_commit"
	// header starts the message.
	header = "staticcheck on the Go lines this commit changes:"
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

// hook is the clock of one run; the unit tests set it.
type hook struct {
	clock  func() time.Time // nil = time.Now
	lookup *changes.Lookup  // set by handle: one for all files of a run
}

func (h hook) now() time.Time {
	if h.clock != nil {
		return h.clock()
	}
	return time.Now() // TIME-01: deadlines and elapsed times of a process run are wall-clock durations
}

func (h hook) seconds(t0 time.Time) float64 {
	return math.Round(h.now().Sub(t0).Seconds()*100) / 100
}

func logEvent(ctx context.Context, rec map[string]any) {
	hooklog.EventTo(ctx, logVariable, rec, hookName)
}

// Handle is the hook: on a pre_shell event whose command runs `git commit`, staticcheck's
// findings on the changed Go lines, as advisory context.
func Handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	return hook{}.handle(ctx, ev, env)
}

// finding is one staticcheck finding on a changed line (file absolute).
type finding struct {
	file, code, message string
	line                int
}

func (h hook) handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	if ev.Kind != model.PreShell {
		return model.Decision{}, nil
	}
	h.lookup = new(changes.Lookup)
	rep := env.Explain
	dirs := gitcmd.CommitDirs(ev.Command, ev.Cwd)
	if len(dirs) == 0 {
		rep.Line(2, "decision: skip, the command runs no git commit in a folder the hook can tell")
		return model.Decision{}, nil
	}
	budget := time.Duration(max(1, env.Options.Int("budget_ms", defaultBudget))) * time.Millisecond
	if rep.Enabled() {
		h.explain(ctx, env, dirs, budget)
		return model.Decision{}, nil
	}
	ctx, cancel := context.WithDeadline(ctx, h.now().Add(budget))
	defer cancel()

	var found []finding
	var notChecked []string
	var unloaded []reported.Key // the notices of modules whose dependencies cannot be loaded
	var seen []string           // module roots already run (two invocations in one repository)
	var unchecked gonotice.Unchecked
	for _, dir := range dirs {
		top, files, err := changedGoFiles(ctx, dir)
		root := cmp.Or(top, dir) // the commit's root, or its folder while git has not named the root
		cause := listingCause(ctx.Err() != nil, top, err)
		files, off := env.SwitchedOn(files, top)
		if len(off) > 0 {
			logEvent(ctx, map[string]any{"outcome": "skipped", "reason": "switched off", "files": len(off)})
		}
		switch {
		case cause != "" && env.OffIn(dir, top):
			logEvent(ctx, map[string]any{"outcome": "skipped", "reason": "switched off"})
			continue
		case cause == gonotice.StaticcheckListTimeout:
			logEvent(ctx, map[string]any{"outcome": "timeout", "step": "changed files"})
			unchecked.Add(root, cause, root)
			continue
		case cause != "":
			logEvent(ctx, map[string]any{"outcome": "error", "step": "changed files", "detail": err.Error(), "error": string(errkind.Of(err))})
			unchecked.Add(root, cause, root)
			continue
		case top == "":
			logEvent(ctx, map[string]any{"outcome": "skipped", "reason": "not in a Git worktree"})
			continue
		case len(files) == 0 && len(off) > 0:
			continue
		case len(files) == 0:
			logEvent(ctx, map[string]any{"outcome": "skipped", "reason": "no changed Go files"})
			continue
		}
		mods, orphans := byModule(files, top)
		if len(orphans) > 0 {
			logEvent(ctx, map[string]any{"outcome": "skipped", "reason": "no go.mod above", "files": len(orphans)})
		}
		for _, m := range mods {
			if slices.Contains(seen, m.root) {
				continue
			}
			seen = append(seen, m.root)
			got, late, cause := h.checkModule(ctx, top, m, &unchecked)
			found = append(found, got...)
			if cause != "" {
				unloaded = append(unloaded, gonotice.Key(m.root, cause))
			}
			for _, d := range late {
				notChecked = append(notChecked, gotool.RelTo(ev.Cwd, d))
			}
		}
	}
	set := reported.Open(env.DataDir, ev.SessionID, ev.AgentID)
	var fresh, notices []reported.Key
	open := 0 // the findings told before
	if len(found) > 0 {
		all := keys(found)
		fresh = set.Unseen(ctx, all)
		open = len(all) - len(fresh)
	}
	if len(unloaded) > 0 {
		notices = set.Unseen(ctx, unloaded)
	}
	skipped := set.Unseen(ctx, unchecked.Keys())
	if len(fresh) == 0 && len(notChecked) == 0 && len(notices) == 0 && len(skipped) == 0 && open == 0 {
		return model.Decision{}, nil
	}
	base := ev.Root
	if base == "" {
		base = ev.Cwd
	}
	late := lateLine(env, notices, fresh, notChecked, base, ev.Cwd)
	shown := fit(env, notices, fresh, late, base, ev.Cwd)
	text := ""
	if shown > 0 || len(notices) > 0 || late != "" {
		text = render(notices, fresh, shown, late, base, ev.Cwd)
	}
	// The not-checked notices come after the findings and never take their room.
	text, skipped = unchecked.Append(env, text, ev.Cwd, skipped)
	if shown > 0 || len(fresh) == 0 { // beside a new finding without room the count would read as no new one
		text = appendOpen(env, text, open)
	}
	if text == "" {
		return model.Decision{}, nil // no room: told by a later run
	}
	set.Record(ctx, slices.Concat(notices, skipped, fresh[:shown])) // the ones not shown are told by a later run
	return model.Decision{Context: []string{text}}, nil
}

// appendOpen adds to text the line that counts the open findings told before, if there are any and
// the line fits into the room env leaves.
func appendOpen(env model.HookEnv, text string, open int) string {
	if open == 0 {
		return text
	}
	next := notchecked.StillOpen("staticcheck", open)
	if text != "" {
		next = text + "\n" + next
	}
	if env.Budget.Max > 0 && env.Budget.Len(next) > env.Room {
		return text
	}
	return next
}

// listingCause is the cause of the notice when the changed files of a commit were not listed, ""
// when they were. ended reports that the run's time is over: then a root git did not name (top "")
// is time, too, not a folder outside Git.
func listingCause(ended bool, top string, err error) gonotice.Cause {
	switch {
	case ended && (err != nil || top == ""):
		return gonotice.StaticcheckListTimeout
	case err != nil:
		return gonotice.StaticcheckListFailed
	}
	return ""
}

// checkModule runs staticcheck on the packages of m and returns its findings on the changed lines,
// the package folders it could not check in time, and the cause when the module's dependencies
// cannot be loaded (then it checked nothing). Packages left unchecked for another reason that
// nothing else reports are added to unchecked.
func (h hook) checkModule(ctx context.Context, top string, m module, unchecked *gonotice.Unchecked) (found []finding, late []string, cause gonotice.Cause) {
	rel := gotool.RelTo(top, m.root)
	if ctx.Err() != nil {
		logEvent(ctx, map[string]any{"module": rel, "outcome": "timeout", "packages": len(m.dirs), "step": "not started"})
		return nil, m.dirs, ""
	}
	lines, failed, ok := h.lookups(ctx, m)
	if !ok {
		logEvent(ctx, map[string]any{"module": rel, "outcome": "timeout", "packages": len(m.dirs), "step": "changed lines"})
		return nil, m.dirs, ""
	}
	unchecked.Add(m.root, gonotice.StaticcheckGitFailed, failed...)
	if len(failed) == len(m.files) {
		return nil, nil, ""
	}
	argv, source, err := ResolveTool(ctx, m.root)
	if err != nil {
		logSkip(ctx, rel, "", err)
		return nil, nil, ""
	}
	t0 := h.now()
	env := gotool.Env()
	excluded, err := gowork.Excludes(ctx, m.root, env)
	if excluded {
		env = append(env, gowork.Off)
	}
	if err != nil && ctx.Err() == nil {
		logEvent(ctx, map[string]any{"module": rel, "outcome": "error", "step": "go.work", "detail": err.Error(), "error": string(errkind.Of(err))})
	}
	// before staticcheck, which may take all the time there is
	leftOut, err := gotool.LeftOut(ctx, m.root, env, m.files)
	if err != nil {
		logEvent(ctx, map[string]any{"module": rel, "outcome": "error", "step": "go list", "detail": err.Error(), "error": string(errkind.Of(err))})
	}
	res, err := runStaticcheck(ctx, m.root, env, argv, m.patterns())
	if errors.Is(err, errTimeout) {
		logEvent(ctx, map[string]any{"module": rel, "tool": "staticcheck", "source": string(source), "outcome": "timeout", "packages": len(m.dirs), "seconds": h.seconds(t0)})
		return nil, m.dirs, ""
	}
	if err != nil {
		logSkip(ctx, rel, source, err)
		if c := uncheckedCause(source, err); c != "" {
			unchecked.Add(m.root, c, m.dirs...)
		}
		return nil, nil, ""
	}
	if res.cause != "" {
		logEvent(ctx, map[string]any{"module": rel, "tool": "staticcheck", "source": string(source), "outcome": "skipped", "reason": string(res.cause),
			"detail": res.detail, "packages": len(m.dirs), "seconds": h.seconds(t0)})
		return nil, nil, res.cause
	}
	if res.notLoaded != "" {
		logEvent(ctx, map[string]any{"module": rel, "tool": "staticcheck", "source": string(source), "outcome": "skipped", "reason": res.notLoaded,
			"detail": res.detail, "packages": len(m.dirs), "not_compiling": res.compile, "seconds": h.seconds(t0)})
		addNotLoaded(unchecked, m, res)
		return nil, nil, ""
	}
	addPartlyLoaded(unchecked, m, res, leftOut)
	for _, d := range res.findings {
		file := gotool.InModule(m.root, filepath.FromSlash(d.Location.File))
		if !slices.Contains(m.files, file) || !lines[file].has(d.Location.Line) {
			continue
		}
		found = append(found, finding{file: file, line: d.Location.Line, code: d.Code, message: d.Message})
	}
	rec := map[string]any{"module": rel, "tool": "staticcheck", "source": string(source), "outcome": "checked", "packages": len(m.dirs),
		"seconds": h.seconds(t0), "issues": len(found)}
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
	logEvent(ctx, rec)
	return found, nil, ""
}

// addNotLoaded records the folders of a run in which no package is known to be loaded: those that
// build constraints leave without a Go file apart.
func addNotLoaded(unchecked *gonotice.Unchecked, m module, res result) {
	excluded, rest := m.split(res.failed.excluded)
	cause := gonotice.StaticcheckNoPackage
	if res.notLoaded == reasonMaybeNoneLoaded {
		cause = gonotice.StaticcheckNoPackageMaybe
	}
	unchecked.Add(m.root, cause, rest...)
	unchecked.Add(m.root, gonotice.StaticcheckExcluded, excluded...)
}

// addPartlyLoaded records what a run that may have checked some packages left unchecked: the
// folders below an unreadable staticcheck.conf, those that an entry names, and, when such a file or
// an entry naming another package or none may have stopped others, the rest without a finding
// outside test files (such a finding shows that its package loaded). A changed file of leftOut, which
// this host does not build, is named when its folder is not.
func addPartlyLoaded(unchecked *gonotice.Unchecked, m module, res result, leftOut []string) {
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
			unchecked.Add(m.root, gonotice.StaticcheckConfig, dir)
		case slices.Contains(broken, dir):
			unchecked.Add(m.root, gonotice.StaticcheckPartial, dir)
		case slices.Contains(excluded, dir):
			unchecked.Add(m.root, gonotice.StaticcheckExcluded, dir)
		case found[dir]:
		case len(res.config) > 0:
			unchecked.Add(m.root, gonotice.StaticcheckConfigMaybe, dir)
		case res.failed.unclear:
			unchecked.Add(m.root, gonotice.StaticcheckMaybe, dir)
		}
	}
	for _, file := range leftOut {
		if !slices.Contains(slices.Concat(below, broken, excluded), filepath.Dir(file)) {
			unchecked.Add(m.root, gonotice.StaticcheckExcludedFile, file)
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

// logSkip logs why a module was not checked: no tool (no_tool), a staticcheck too old for the Go
// toolchain (too_old), no go binary, the module's toolchain not installed, an output over the cap,
// or a failed run.
func logSkip(ctx context.Context, mod string, source Source, err error) {
	rec := map[string]any{"module": mod, "tool": "staticcheck", "outcome": "skipped"}
	if source != "" {
		rec["source"] = string(source)
	}
	switch {
	case errors.Is(err, ErrNoTool):
		rec["reason"] = "no_tool"
	case errors.Is(err, ErrToolTooOld):
		rec["reason"], rec["detail"] = "too_old", err.Error()
	case errors.Is(err, errNoGo):
		rec["reason"] = "no go binary"
	case errors.Is(err, errCut):
		rec["reason"] = "output over the cap"
	case errors.Is(err, gotool.ErrToolchain):
		rec["reason"], rec["detail"] = "toolchain not available", err.Error()
	default:
		rec["outcome"], rec["detail"], rec["error"] = "error", err.Error(), string(errkind.Of(err))
	}
	logEvent(ctx, rec)
}

// lineSet is the changed lines of one file: all = every line (an untracked file, no HEAD commit).
type lineSet struct {
	lines map[int]bool
	all   bool
}

func (s lineSet) has(line int) bool { return s.all || s.lines[line] }

// lookups is the changed lines of each file of m, looked up before staticcheck runs so that a run
// ending near the deadline still has them. failed is the files for which git failed (logged), which
// have no lines; ok is false when a lookup timed out, and the module is then unchecked.
func (h hook) lookups(ctx context.Context, m module) (lines map[string]lineSet, failed []string, ok bool) {
	lines = make(map[string]lineSet, len(m.files))
	for _, file := range m.files {
		timeout := lookupCap
		if dl, has := ctx.Deadline(); has {
			timeout = max(0, min(timeout, dl.Sub(h.now())))
		}
		got, all, err := h.lookup.LinesSinceHead(ctx, m.root, file, timeout)
		if err != nil {
			if errors.Is(err, changes.ErrTimeout) {
				return nil, nil, false
			}
			failed = append(failed, file)
			logEvent(ctx, map[string]any{"file": gotool.RelTo(m.root, file), "outcome": "error", "step": "changed lines", "detail": err.Error(), "error": string(errkind.Of(err))})
		}
		lines[file] = lineSet{lines: got, all: all && err == nil}
	}
	return lines, failed, true
}

// keys is the findings as reported-set keys, each once, in their order; the message carries the
// check's code.
func keys(fs []finding) []reported.Key {
	var out []reported.Key
	for _, f := range fs {
		k := reported.Key{File: f.file, Line: f.line, Message: fmt.Sprintf("%s (%s)", f.message, f.code)}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// moreLine stands for the closing line of the message in its two-digit form: room is kept for it
// when not every finding fits.
const moreLine = "\n(NN more not shown)"

// lateLine is the line of the packages the budget left unchecked, "" when there are none or not
// even their count fits. It takes what the notices and the header leave of the room, at most half
// of that when there are findings to show.
func lateLine(env model.HookEnv, notices, fresh []reported.Key, notChecked []string, base, cwd string) string {
	if len(notChecked) == 0 {
		return ""
	}
	b := env.Budget
	room := env.Room - b.Len(render(notices, nil, 0, "", base, cwd)) - b.Len(header) - len("\n\n")
	if len(fresh) > 0 {
		room /= 2
	}
	line, _ := notchecked.Append(model.HookEnv{Budget: b, Room: room}, "", "time", notChecked)
	return line
}

// fit is how many of fresh the message shows: at most maxFindings, and as many as fit in the
// room env left for it after the notices, the header, the line of unchecked packages and the line
// counting the rest.
func fit(env model.HookEnv, notices, fresh []reported.Key, late, base, cwd string) int {
	n := min(len(fresh), maxFindings)
	b := env.Budget
	fixed := b.Len(render(notices, nil, 0, late, base, cwd))
	if late == "" && len(fresh) > 0 { // render prints the header only when it has something under it
		fixed += b.Len(header)
		if len(notices) > 0 {
			fixed++ // the line break before the header
		}
	}
	lines := make([]string, n)
	for i, k := range fresh[:n] {
		lines[i] = findingLine(k, cwd)
	}
	room := env.Room - fixed
	got := b.Fit(lines, "", room)
	if got < len(fresh) { // the "more" line is printed
		got = b.Fit(lines, "", room-b.Len(moreLine))
	}
	return got
}

// render is the message: one line per notice (dependencies that cannot be loaded, the module
// relative to the project root base), then, when there are findings or unchecked packages, the
// header, the first shown findings with paths relative to the session's folder cwd, how many
// more were left out, and late, the line of the packages the budget left unchecked.
func render(notices, fresh []reported.Key, shown int, late, base, cwd string) string {
	var b strings.Builder
	for i, k := range notices {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(gonotice.Text(gotool.RelTo(gonotice.Resolve(base), k.File), gonotice.Cause(k.Message), nil))
	}
	if len(fresh) == 0 && late == "" {
		return b.String()
	}
	if len(notices) > 0 {
		b.WriteString("\n")
	}
	b.WriteString(header)
	for _, k := range fresh[:shown] {
		b.WriteString(findingLine(k, cwd))
	}
	if len(fresh) > shown {
		fmt.Fprintf(&b, "\n(%d more not shown)", len(fresh)-shown)
	}
	if late != "" {
		b.WriteString("\n" + late)
	}
	return b.String()
}

// findingLine is one finding of the message, with its line break, the path relative to cwd.
func findingLine(k reported.Key, cwd string) string {
	return fmt.Sprintf("\n%s:%d: %s", gotool.RelTo(cwd, k.File), k.Line, k.Message)
}
