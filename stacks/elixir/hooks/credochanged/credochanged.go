// Package credochanged is the PostToolUse hook (post_edit and post_shell) that runs Credo on the
// edited Elixir files and reports only the issues on the lines this tool call changed.
//
// The hook returns advisory context and blocking feedback (only the near-certain checks in
// blocking); the adapter owns exit codes and JSON. It fails open on any error, a busy lock or the
// time budget, and never runs for anything but .ex and .exs files. A git call that times out while
// the changed lines are looked up skips that file (logged); a file that is untracked, without a
// HEAD commit or with a failing `git diff` is checked whole.
//
// Env: BUENZLI_CREDO_BUDGET (seconds per file, default 60), BUENZLI_CREDO_LOG (append check
// outcomes, the runner and timings as JSON lines), BUENZLI_CREDO_LOG_STDERR=1 (also log the last
// 500 characters of a failed run's stderr; off by default because it holds compiler output).
//
// The Credo run and every probe capture the child's stdout and stderr: nothing a child prints
// reaches the hook's own stdout, which carries only the response.
package credochanged

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// Limits, kept as in 0.4.0.
const (
	// maxIssues is how many issues one file's text lists (count of issues).
	maxIssues = 12
	// stderrTail is how many characters of a failed run's stderr the opt-in log keeps (unit: characters).
	stderrTail = 500
	// defaultBudget is the Credo run's cap per file when BUENZLI_CREDO_BUDGET is unset (unit: seconds).
	defaultBudget = 60
	// lookupCap caps the changed-lines lookup of one file (unit: time.Duration).
	lookupCap = 5 * time.Second
	// lockWait is how long a busy per-project lock is waited for (unit: time.Duration).
	lockWait = 10 * time.Second
	// probeTimeout is the cap of each Mise probe (unit: time.Duration).
	probeTimeout = 2 * time.Second
	// probeWaitDelay is how long a timed-out probe waits for pipes a grandchild still holds (unit: time.Duration).
	probeWaitDelay = 500 * time.Millisecond
	// killWait is how long a killed run is waited for before its pipes are closed (unit: time.Duration).
	killWait = 5 * time.Second
)

// blocking are the checks whose issues block an edit.
var blocking = map[string]bool{"NoSystemClock": true, "UnboundedIdParse": true, "NoRawErrorInLogger": true,
	"NoCatchAllWithElse": true, "CatchAllElse": true}

// skipParts are path parts of generated or vendored code.
var skipParts = []string{"/deps/", "/_build/", "/node_modules/", "/.elixir_ls/", "/priv/static/"}

// totalBudget is the time for all files of one call (a Codex patch can name many); margin is the
// time kept free at the end of the deadline for killing a run and reaping it: every wait before
// Credo (lock, change lookup, Mise) and the Credo budget stop margin before the deadline.
const (
	totalBudget = 75 * time.Second
	margin      = 15 * time.Second
)

// lockPause is the wait between two attempts on a busy lock (unit: time.Duration).
const lockPause = 200 * time.Millisecond

// hook is the clock, the Credo runner and the time budget of one hook run. The zero hook is the
// binary's; the unit tests set fields (a fake clock, a stub run, a shrunk budget).
type hook struct {
	clock    func() time.Time // nil = time.Now
	runCredo credoRunner      // nil = runCredo
	total    time.Duration    // the time for all files; 0 = totalBudget
	margin   time.Duration    // the time kept free at the end; 0 = margin
}

// now is the one clock read of this package.
func (h hook) now() time.Time {
	if h.clock != nil {
		return h.clock()
	}
	return time.Now() // TIME-01: deadlines and elapsed times of a process run are wall-clock durations, not session time
}

func (h hook) credo() credoRunner {
	if h.runCredo != nil {
		return h.runCredo
	}
	return runCredo
}

func (h hook) budgets() (total, free time.Duration) {
	total, free = totalBudget, margin
	if h.total > 0 {
		total = h.total
	}
	if h.margin > 0 {
		free = h.margin
	}
	return total, free
}

func logEvent(ctx context.Context, rec map[string]any) { hooklog.Event(ctx, rec, "buenzli_hooks") }

// findRoot is the nearest folder above path with a mix.exs and a lib folder (the Credo run's root;
// the setup check reads the outermost umbrella root instead, on purpose), or "".
func findRoot(path string) string {
	d := filepath.Dir(path)
	for {
		parent := filepath.Dir(d)
		if parent == d { // the filesystem root is never a Mix root
			return ""
		}
		if fileio.IsFile(filepath.Join(d, "mix.exs")) && fileio.IsDir(filepath.Join(d, "lib")) {
			return d
		}
		d = parent
	}
}

// fileResult is what one checked file adds to the decision.
type fileResult struct {
	text     string
	blocking bool
}

// checkFile is the result for one edited Elixir file, or nil (nothing to report, skipped or failed
// open; the reason is in the log). budget caps the Credo run; deadline bounds the whole file: the
// change lookup, the lock wait, the Mise lookups and the run all stop margin before it. The error
// is a _build folder or lock file that cannot be made or opened, a Credo issue that is no JSON
// object, or a reported issue whose check is no JSON string; Handle returns it and the dispatch
// logs it. ctx is the parent of every child (git, Mise, Credo); the budget arithmetic stays on now
// and deadline. A lock wait, Mise lookup or Credo run that ctx's cancel ended is logged as a
// timeout.
func (h hook) checkFile(ctx context.Context, root string, edited model.EditedFile, budget time.Duration, deadline time.Time) (*fileResult, error) {
	t0 := h.now()
	_, free := h.budgets()
	stop := deadline.Add(-free)
	rel, err := filepath.Rel(root, edited.Path)
	if err != nil {
		rel = edited.Path
	}
	if !fileio.IsFile(edited.Path) {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "error", "error": string(errkind.NotFound)})
		return nil, nil
	}
	lines, all, found := h.changedLines(ctx, root, rel, edited, stop)
	if !found {
		return nil, nil
	}

	if err := os.MkdirAll(filepath.Join(root, "_build"), 0o777); err != nil {
		return nil, err
	}
	lockUntil := h.now().Add(lockWait)
	if stop.Before(lockUntil) {
		lockUntil = stop
	}
	release, ok, err := h.acquire(ctx, filepath.Join(root, "_build", ".credo-hook.lock"), lockUntil)
	if err != nil {
		return nil, err
	}
	if !ok && ctx.Err() != nil { // cancelled while waiting: the timeout branch of a Credo run (no runner chosen yet)
		logEvent(ctx, map[string]any{"file": rel, "outcome": "timeout", "seconds": h.seconds(t0)})
		return nil, nil
	}
	if !ok {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "skipped", "reason": "lock busy"})
		return nil, nil
	}
	defer release()
	mix, err := mixRunner(ctx, root, max(100*time.Millisecond, min(probeTimeout, stop.Sub(h.now()))))
	if err != nil && ctx.Err() != nil { // cancelled during the Mise lookup: the timeout branch (no runner chosen yet)
		logEvent(ctx, map[string]any{"file": rel, "outcome": "timeout", "seconds": h.seconds(t0)})
		return nil, nil
	}
	if err != nil {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "skipped", "reason": "mise cannot resolve mix", "error": err.Error()})
		return nil, nil
	}
	budget = min(budget, time.Duration(int64(stop.Sub(h.now()).Seconds()))*time.Second)
	if budget < time.Second {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "skipped", "reason": "hook time budget"})
		return nil, nil
	}
	runner := mix.runner
	issues, ok, err := h.credo()(ctx, root, rel, budget, mix)
	if errors.Is(err, errTimeout) {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "timeout", "runner": runner, "seconds": h.seconds(t0)})
		return nil, nil
	}
	if errors.Is(err, errIssueNotObject) {
		return nil, err
	}
	if err != nil {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "error", "runner": runner, "error": string(errkind.Of(err))})
		return nil, nil
	}
	if !ok {
		return nil, nil
	}
	mine := onChangedLines(issues, lines, all)
	logEvent(ctx, map[string]any{"file": rel, "outcome": "checked", "runner": runner,
		"seconds": h.seconds(t0), "issues": len(mine)})
	if len(mine) == 0 {
		return nil, nil
	}
	text, isBlocking, err := render(mine, rel)
	if err != nil {
		return nil, err
	}
	return &fileResult{text, isBlocking}, nil
}

// changedLines is the changed lines of the edited file (all: the whole file counts), looked up
// with what is left before stop (at most lookupCap). found is false, and the reason logged, when
// the lookup failed or nothing changed.
func (h hook) changedLines(ctx context.Context, root, rel string, edited model.EditedFile, stop time.Time) (lines map[int]bool, all, found bool) {
	lookup := min(lookupCap, stop.Sub(h.now()))
	lines, all, err := changes.ChangedLines(ctx, root, edited, max(0, lookup))
	if err != nil {
		var le *changes.LookupError
		detail := err.Error()
		if errors.As(err, &le) {
			detail = le.Detail
		}
		logEvent(ctx, map[string]any{"file": rel, "outcome": "error", "error": string(errkind.Of(err)), "detail": detail})
		return nil, false, false
	}
	if !all && len(lines) == 0 {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "skipped", "reason": "no changed lines"})
		return nil, false, false
	}
	return lines, all, true
}

// seconds is the time since t0 in seconds, rounded to two places.
func (h hook) seconds(t0 time.Time) float64 {
	return math.Round(h.now().Sub(t0).Seconds()*100) / 100
}

// acquire waits for the per-project lock until `until` or until ctx is cancelled (a signal to the
// binary): one attempt is always made, then one every lockPause until the time is past. ok false
// means the lock stayed busy or the wait was cancelled (ctx.Err tells them apart); the error is a
// lock file that cannot be opened.
func (h hook) acquire(ctx context.Context, path string, until time.Time) (release func(), ok bool, err error) {
	tick := time.NewTicker(lockPause) // lock polling inside one hook run, not a LiveView-style poll
	defer tick.Stop()
	for {
		release, got, err := tryLock(path)
		if err != nil {
			return nil, false, err
		}
		if got {
			return release, true, nil
		}
		if h.now().After(until) {
			return nil, false, nil
		}
		select {
		case <-ctx.Done():
			return nil, false, nil
		case <-tick.C:
		}
	}
}

// pySuffix is the suffix of a file name: from its last dot; "" for a name with no dot, a leading dot only or a trailing dot.
func pySuffix(path string) string {
	name := filepath.Base(path)
	i := strings.LastIndex(name, ".")
	if i <= 0 || i == len(name)-1 {
		return ""
	}
	return name[i:]
}

// Handle is the hook: Credo on every Elixir file the event edited, below the project root, scoped
// to the changed lines. Blocking issues come back as Block, the rest as Context.
func Handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	return hook{}.handle(ctx, ev, env)
}

func (h hook) handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	if ev.Kind != model.PostEdit && ev.Kind != model.PostShell {
		return model.Decision{}, nil
	}
	rep := env.Explain
	var d model.Decision
	total, free := h.budgets()
	deadline := h.now().Add(total)
	for _, edited := range ev.Edits {
		path := edited.Path
		if s := pySuffix(path); s != ".ex" && s != ".exs" {
			rep.Line(2, "file: %s: skipped, not an .ex or .exs file", path)
			continue
		}
		slash := filepath.ToSlash(path)
		skip := false
		for _, p := range skipParts {
			skip = skip || strings.Contains(slash, p)
		}
		if skip {
			rep.Line(2, "file: %s: skipped, generated or vendored code", path)
			continue
		}
		if ev.Root != "" && !project.Inside(ev.Root, path) {
			rep.Line(2, "file: %s: skipped, outside the project root %s", path, ev.Root)
			if rep.Enabled() {
				continue
			}
			logEvent(ctx, map[string]any{"file": path, "outcome": "skipped", "root": ev.Root,
				"reason": "outside the project root"})
			continue
		}
		root := findRoot(path)
		if rep.Enabled() {
			if root == "" {
				rep.Line(2, "file: %s: skipped, no folder with mix.exs and lib above it", path)
			} else {
				explainFile(ctx, rep, root, edited)
			}
			continue
		}
		if root == "" {
			logEvent(ctx, map[string]any{"file": filepath.Base(path), "outcome": "skipped", "reason": "no Mix root"})
			continue
		}
		if deadline.Add(-free).Sub(h.now()) < time.Second {
			logEvent(ctx, map[string]any{"file": path, "outcome": "skipped", "reason": "hook time budget"})
			break
		}
		budget, err := envBudget()
		if err != nil {
			return model.Decision{}, err
		}
		res, err := h.checkFile(ctx, root, edited, budget, deadline)
		if err != nil {
			return model.Decision{}, err
		}
		if res == nil {
			continue
		}
		if res.blocking {
			d.Block = append(d.Block, "Credo (blocking checks) on the lines you just changed; fix before "+
				"continuing:\n"+res.text)
		} else {
			d.Context = append(d.Context, "Credo on the lines you just changed (advisory; `mix credo --strict` "+
				"is the gate, see .claude/rules/digest.md):\n"+res.text)
		}
	}
	return d, nil
}
