// Package staticcheckcommit is the PreToolUse hook `go.staticcheck_commit` (pre_shell): before a
// shell command that runs `git commit`, staticcheck on the packages holding Go files changed against
// HEAD, reporting only the findings on the changed lines, each once per session.
//
// The changed files are staged, unstaged and untracked-not-ignored .go files, from the Git root of
// each `git commit` invocation's folder (`git -C <dir>` honoured): a superset of what the commit
// takes. The hook is advisory (context, never a block) and fails open: no staticcheck, one built
// with an older Go (too_old), a module whose toolchain is not installed and a failing run each
// leave it silent with a log line. Packages that do not compile add no finding. A run whose every
// entry is a compile error naming dependencies missing from the module cache is logged as
// modules_missing and told once per agent of a session per module (shared with vet_changed): run
// go mod download there. staticcheck runs
// per module, in the module root, with GOPROXY=off and GOTOOLCHAIN=local, so nothing is
// downloaded. The whole run has a budget (option budget_ms, default 30000); packages it leaves
// unchecked are named in a "Not checked (time)" line.
//
// Env: BUENZLI_GO_LOG (append the outcome, module, timing and finding count of each run as JSON
// lines).
package staticcheckcommit

import (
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
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/modcache"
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
)

// hook is the clock of one run; the unit tests set it.
type hook struct {
	clock func() time.Time // nil = time.Now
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
	rep := env.Explain
	dirs := commitDirs(ev)
	if len(dirs) == 0 {
		rep.Line(2, "decision: skip, the command runs no git commit")
		return model.Decision{}, nil
	}
	budget := time.Duration(max(1, env.Options.Int("budget_ms", defaultBudget))) * time.Millisecond
	if rep.Enabled() {
		h.explain(ctx, rep, dirs, budget)
		return model.Decision{}, nil
	}
	ctx, cancel := context.WithDeadline(ctx, h.now().Add(budget))
	defer cancel()

	var found []finding
	var notChecked []string
	var missing []string // module roots whose dependencies are not in the module cache
	var seen []string    // module roots already run (two invocations in one repository)
	for _, dir := range dirs {
		top, files, err := changedGoFiles(ctx, dir)
		switch {
		case err != nil && ctx.Err() != nil:
			logEvent(ctx, map[string]any{"outcome": "timeout", "step": "changed files"})
			continue
		case err != nil:
			logEvent(ctx, map[string]any{"outcome": "error", "step": "changed files", "detail": err.Error(), "error": string(errkind.Of(err))})
			continue
		case top == "":
			logEvent(ctx, map[string]any{"outcome": "skipped", "reason": "not in a Git worktree"})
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
			got, late, noCache := h.checkModule(ctx, top, m)
			found = append(found, got...)
			if noCache {
				missing = append(missing, m.root)
			}
			for _, d := range late {
				notChecked = append(notChecked, relTo(ev.Cwd, d))
			}
		}
	}
	set := reported.Open(env.DataDir, ev.SessionID, ev.AgentID)
	var fresh, notices []reported.Key
	if len(found) > 0 {
		fresh = set.Unseen(ctx, keys(found))
	}
	if len(missing) > 0 {
		var ks []reported.Key
		for _, root := range missing {
			ks = append(ks, modcache.Key(root))
		}
		notices = set.Unseen(ctx, ks)
	}
	if len(fresh) == 0 && len(notChecked) == 0 && len(notices) == 0 {
		return model.Decision{}, nil
	}
	base := ev.Root
	if base == "" {
		base = ev.Cwd
	}
	shown := fit(env, notices, fresh, notChecked, base, ev.Cwd)
	if shown == 0 && len(notices) == 0 && len(notChecked) == 0 {
		return model.Decision{}, nil // no room for a finding: told by a later run
	}
	text := render(notices, fresh, shown, notChecked, base, ev.Cwd)
	set.Record(ctx, append(notices, fresh[:shown]...)) // the ones not shown are told by a later run
	return model.Decision{Context: []string{text}}, nil
}

// commitDirs is the folder of each `git commit` invocation of the event's command (a relative
// `-C` against the call's cwd), each once, in order.
func commitDirs(ev model.Event) []string {
	var out []string
	for _, inv := range gitcmd.Commits(ev.Command) {
		d := ev.Cwd
		switch {
		case inv.Dir == "":
		case filepath.IsAbs(inv.Dir):
			d = filepath.Clean(inv.Dir)
		default:
			d = filepath.Join(ev.Cwd, filepath.FromSlash(inv.Dir))
		}
		if d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// checkModule runs staticcheck on the packages of m and returns its findings on the changed lines,
// the package folders it could not check in time, and whether the run found the module's
// dependencies missing from the module cache (then it checked nothing).
func (h hook) checkModule(ctx context.Context, top string, m module) (found []finding, late []string, noCache bool) {
	rel := relTo(top, m.root)
	if ctx.Err() != nil {
		logEvent(ctx, map[string]any{"module": rel, "outcome": "timeout", "packages": len(m.dirs), "step": "not started"})
		return nil, m.dirs, false
	}
	lines, ok := h.lookups(ctx, m)
	if !ok {
		logEvent(ctx, map[string]any{"module": rel, "outcome": "timeout", "packages": len(m.dirs), "step": "changed lines"})
		return nil, m.dirs, false
	}
	argv, source, err := ResolveTool(ctx, m.root)
	if err != nil {
		logSkip(ctx, rel, "", err)
		return nil, nil, false
	}
	t0 := h.now()
	res, err := runStaticcheck(ctx, m.root, argv, m.patterns())
	if errors.Is(err, errTimeout) {
		logEvent(ctx, map[string]any{"module": rel, "tool": "staticcheck", "source": string(source), "outcome": "timeout", "packages": len(m.dirs), "seconds": h.seconds(t0)})
		return nil, m.dirs, false
	}
	if err != nil {
		logSkip(ctx, rel, source, err)
		return nil, nil, false
	}
	if res.missing != "" {
		logEvent(ctx, map[string]any{"module": rel, "tool": "staticcheck", "source": string(source), "outcome": "skipped", "reason": modcache.Reason,
			"detail": res.missing, "packages": len(m.dirs), "seconds": h.seconds(t0)})
		return nil, nil, true
	}
	for _, d := range res.findings {
		file := inModule(m.root, filepath.FromSlash(d.Location.File))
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
	logEvent(ctx, rec)
	return found, nil, false
}

// logSkip logs why a module was not checked: no tool (no_tool), a staticcheck too old for the Go
// toolchain (too_old), the module's toolchain not installed, or a failed run.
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
	case errors.Is(err, errToolchain):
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
// ending near the deadline still has them. A lookup that fails counts as no change (logged); ok is
// false when a lookup timed out, and the module is then unchecked.
func (h hook) lookups(ctx context.Context, m module) (lines map[string]lineSet, ok bool) {
	lines = make(map[string]lineSet, len(m.files))
	for _, file := range m.files {
		timeout := lookupCap
		if dl, has := ctx.Deadline(); has {
			timeout = max(0, min(timeout, dl.Sub(h.now())))
		}
		got, all, err := changes.LinesSinceHead(ctx, m.root, file, timeout)
		if err != nil {
			if errors.Is(err, changes.ErrTimeout) {
				return nil, false
			}
			logEvent(ctx, map[string]any{"file": relTo(m.root, file), "outcome": "error", "step": "changed lines", "error": string(errkind.Of(err))})
		}
		lines[file] = lineSet{lines: got, all: all && err == nil}
	}
	return lines, true
}

// inModule is a path staticcheck printed as a path below mod, when it names mod with its symbolic
// links resolved.
func inModule(mod, file string) string {
	if !filepath.IsAbs(file) {
		return filepath.Join(mod, file)
	}
	if real, err := filepath.EvalSymlinks(mod); err == nil && real != mod {
		if rel := relTo(real, file); rel != file {
			return filepath.Join(mod, rel)
		}
	}
	return file
}

// relTo is path relative to base when it is inside it, else path.
func relTo(base, path string) string {
	if base == "" {
		return path
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	return rel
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

// fit is how many of fresh the message shows: at most maxFindings, and as many as fit in the
// room env left for it after the notices, the header, the line of unchecked packages and the line
// counting the rest.
func fit(env model.HookEnv, notices, fresh []reported.Key, notChecked []string, base, cwd string) int {
	n := min(len(fresh), maxFindings)
	b := env.Budget
	fixed := b.Len(render(notices, nil, 0, notChecked, base, cwd))
	if len(notChecked) == 0 && len(fresh) > 0 { // render prints the header only when it has something under it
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

// render is the message: one line per notice (modules missing from the module cache, the module
// relative to the project root base), then, when there are findings or unchecked packages, the
// header, the first shown findings with paths relative to the session's folder cwd, how many
// more were left out, and the packages the budget left unchecked.
func render(notices, fresh []reported.Key, shown int, notChecked []string, base, cwd string) string {
	var b strings.Builder
	for i, k := range notices {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(modcache.Notice(relTo(modcache.Resolve(base), k.File)))
	}
	if len(fresh) == 0 && len(notChecked) == 0 {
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
	if len(notChecked) > 0 {
		fmt.Fprintf(&b, "\nNot checked (time): %s", strings.Join(notChecked, ", "))
	}
	return b.String()
}

// findingLine is one finding of the message, with its line break, the path relative to cwd.
func findingLine(k reported.Key, cwd string) string {
	return fmt.Sprintf("\n%s:%d: %s", relTo(cwd, k.File), k.Line, k.Message)
}
