// Package credochanged is the PostToolUse hook (post_edit and post_shell) that runs Credo on the
// edited Elixir files and `.heex` templates and reports only the issues on the lines this tool call
// changed.
//
// The hook returns advisory context and blocking feedback (only the near-certain checks in
// blocking); the adapter owns exit codes and JSON. It fails open on any error or the time budget,
// and never runs for anything but .ex, .exs and .heex files. One run at a time per Mix project: a file
// whose lock stays busy is queued (`_build/.credo-hook.pending`) and the run that holds the lock
// checks it before it releases. With a plugin data folder and a session id, a finding is reported
// once per session (core/go/reported). A git call that times out while
// the changed lines are looked up skips that file (logged); a file that is untracked, without a
// HEAD commit or with a failing `git diff` is checked whole. A file that Credo leaves out (a syntax
// error, or longer than its parse_timeout) is told as "Not checked", never taken as clean.
// The other ways a file goes unchecked (see notCheckedReason) are told the same way, once per
// agent of a session per project and reason, after the findings; a file that waits in the queue
// is not told.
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
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrun"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/setupcheck"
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
	// killWait is how long a killed run is waited for before its pipes are closed (unit: time.Duration).
	killWait = 5 * time.Second
	// putBackWait bounds queueing a file once the run's ctx may be done (unit: time.Duration). The
	// queue guard's holders only read or write one small file, so this is ten guard attempts, and a
	// put-back after a cancel or signal still ends within a few seconds. It also bounds queueing
	// behind a busy lock while ctx is live (a guard still busy then is logged as a timeout). It is
	// one bound per call (projlock.PutBack): after the first put-back that times out, the later
	// ones are skipped and logged as a timeout.
	putBackWait = 2 * time.Second
)

// blocking are the checks whose issues block an edit.
var blocking = map[string]bool{"NoSystemClock": true, "NoRawErrorInLogger": true, "CatchAllElse": true}

// skipParts are path parts of generated or vendored code.
var skipParts = []string{"/deps/", "/_build/", "/node_modules/", "/.elixir_ls/", "/priv/static/"}

// totalBudget is the time for all files of one call (a Codex patch can name many); margin is the
// time kept free at the end of the deadline for killing a run and reaping it: every wait before
// Credo (lock, change lookup, Mise) and the Credo budget stop margin before the deadline.
const (
	totalBudget = projlock.StaleAfter // the lock file of a hook older than its deadline is stale
	margin      = 15 * time.Second
)

// hook is the clock, the Credo runner and the time budget of one hook run. The zero hook is the
// binary's; the unit tests set fields (a fake clock, a stub run, a shrunk budget).
type hook struct {
	clock    func() time.Time // nil = time.Now
	runCredo credoRunner      // nil = runCredo
	lookup   lineLookup       // nil = ChangedLines of one changes.Lookup per run
	total    time.Duration    // the time for all files; 0 = totalBudget
	margin   time.Duration    // the time kept free at the end; 0 = margin
	acquire  lockAcquirer     // nil = projlock.Acquire
}

// lockAcquirer takes the project lock (projlock.Acquire in the binary).
type lockAcquirer func(ctx context.Context, path string) (release func(), got bool, err error)

func (h hook) acquireLock(ctx context.Context, path string) (func(), bool, error) {
	if h.acquire != nil {
		return h.acquire(ctx, path)
	}
	return projlock.Acquire(ctx, path)
}

// now is the one clock read of this package.
func (h hook) now() time.Time {
	if h.clock != nil {
		return h.clock()
	}
	return time.Now() // TIME-01: deadlines and elapsed times of a process run are wall-clock durations, not session time
}

// lineLookup finds the changed lines of one file.
type lineLookup func(ctx context.Context, root string, f model.EditedFile, timeout time.Duration) (map[int]bool, bool, error)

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
	text      string
	blocking  bool
	unchecked bool           // text says that Credo did not read the file; it names no issue
	told      []reported.Key // the issues text names; recorded once the decision is final
}

// callShared is what every file of one hook call shares: the Credo budget per file, the call's
// deadline and the session's reported set.
type callShared struct {
	budget   time.Duration
	deadline time.Time
	set      *reported.Set
	putBack  *projlock.PutBack // the one put-back bound of the call
	out      model.Budget      // the harness output budget of the call
	room     *roomLeft         // what is left of it for the texts of the call's files
	missed   *missed           // the files the call did not check, named after the findings
	retry    retries           // the drained files to queue again when the call ends
}

// pieceSeparator is what the dispatcher and the adapter put between the texts of one output.
const pieceSeparator = "\n\n"

// roomLeft is the room of one hook call, shared by its files: each file's text uses some of it.
// The zero value has none; with an out budget of Max 0 its value is ignored.
type roomLeft struct {
	n    int
	used bool // a text is already there: the next one costs the separator between them
}

// spend takes the length of a file's text, and the separator before it when it is not the first,
// from the room.
func (r *roomLeft) spend(b model.Budget, text string) {
	if r.used {
		r.n -= b.Len(pieceSeparator)
	}
	r.n -= b.Len(text)
	r.used = true
}

// left is the room for the next file's text (the separator before it taken off).
func (r *roomLeft) left(b model.Budget) int {
	if r.used {
		return r.n - b.Len(pieceSeparator)
	}
	return r.n
}

// projectRun is what the checks of one Mix project share while this run holds its lock: the
// call's shared part, the project root, the time to stop (margin before the deadline) and the
// resolved mix command.
type projectRun struct {
	callShared
	root string
	stop time.Time
	mix  mixrun.Command
}

// fileRun is one file of a projectRun: its path (rel to the root), its changed lines (or all of
// them) and when its check started (for the log).
type fileRun struct {
	rel, path string
	lines     map[int]bool
	all       bool
	t0        time.Time
}

// checkFile is what one edited Elixir file adds to the decision, with the files queued for its Mix
// project: nothing when there is nothing to report or the file was skipped, queued or failed open
// (the reason is in the log, and in c.missed unless the file waits in the queue). c.budget caps each Credo run; c.deadline bounds the whole file: the
// change lookup, the lock wait, the Mise lookups, the runs and the drain all stop margin before
// it. A busy lock queues the file for the run that holds it; the holder checks the queued files
// (drainQueue) before it releases. Issues reported before in this session (c.set) are left out;
// skip are the files later in this call. The error is a Credo issue that is no JSON object, or a reported issue whose check is no JSON
// string; Handle returns it and the dispatch logs it. ctx is the parent of every child (git, Mise,
// Credo); the budget arithmetic stays on now and deadline. A lock wait, Mise lookup or Credo run
// that ctx's cancel ended is logged as a timeout.
func (h hook) checkFile(ctx context.Context, c callShared, root string, edited model.EditedFile, skip []string) ([]fileResult, error) {
	t0 := h.now()
	_, free := h.budgets()
	stop := c.deadline.Add(-free)
	rel := relTo(root, edited.Path)
	if !fileio.IsFile(edited.Path) {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "error", "error": string(errkind.NotFound)})
		return nil, nil
	}
	lines, all, status := h.changedLines(ctx, root, rel, edited, stop)
	switch status {
	case lookupFailed:
		c.missed.add(root, whyLookup, rel)
	case lookupGitFailed:
		c.missed.add(root, whyGit, rel)
	}
	if status != lookupFound {
		return nil, nil
	}
	release, self, ok := h.lock(ctx, c, root, rel, edited.Path, stop, t0)
	if !ok {
		return nil, nil
	}
	defer release()
	if self { // the queue holds this file too: this run checks it with its own lines
		skip = append(slices.Clone(skip), edited.Path)
	}
	mix, err := mixrun.Resolve(ctx, root, nil, max(100*time.Millisecond, min(probeTimeout, stop.Sub(h.now()))))
	if err != nil && ctx.Err() != nil { // cancelled during the Mise lookup: the timeout branch (no runner chosen yet)
		logEvent(ctx, map[string]any{"file": rel, "outcome": "timeout", "seconds": h.seconds(t0)})
		if !self {
			c.missed.add(root, whyTime, rel)
		}
		return nil, nil
	}
	if err != nil { // the queue stays for a run that can resolve mix
		if !self {
			c.missed.add(root, whyNoMix, rel)
		}
		logEvent(ctx, map[string]any{"file": rel, "outcome": "skipped", "reason": "mise cannot resolve mix", "error": err.Error()})
		return nil, nil
	}
	p := projectRun{callShared: c, root: root, stop: stop, mix: mix}
	first := p // the run of the edited file
	var own missed
	if self { // the queue holds the file: it is named only if the drain takes it from there
		first.missed = &own
	}
	var out []fileResult
	if b := h.runBudget(c.budget, stop); b < time.Second {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "skipped", "reason": "hook time budget"})
		if !self {
			c.missed.add(root, whyBudget, rel)
		}
	} else {
		res, err := h.run(ctx, first, fileRun{rel: rel, path: edited.Path, lines: lines, all: all, t0: t0}, b)
		if err != nil {
			return nil, err
		}
		if res != nil {
			out = append(out, *res)
		}
	}
	more, took, err := h.drainQueue(ctx, p, skip)
	if took {
		c.missed.merge(own)
	}
	return append(out, more...), err
}

// runBudget is the Credo budget of a run that starts now: budget, cut to the whole seconds left
// before stop. Below a second the run does not start.
func (h hook) runBudget(budget time.Duration, stop time.Time) time.Duration {
	return min(budget, time.Duration(int64(stop.Sub(h.now()).Seconds()))*time.Second)
}

// run is the Credo run on the file f of the project p under the project lock, with budget
// (runBudget, at least a second), and its result: the issues on f's changed lines that the
// session was not told before, or the line that Credo did not read f (told on every edit).
// Nothing is recorded in p.set here: the result's told keys are recorded by handle once the
// decision is final. A run that checked nothing is added to p.missed.
func (h hook) run(ctx context.Context, p projectRun, f fileRun, budget time.Duration) (*fileResult, error) {
	rel, t0 := f.rel, f.t0
	runner := p.mix.Runner
	issues, err := h.credo()(ctx, p.root, rel, budget, p.mix)
	if errors.Is(err, errTimeout) {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "timeout", "runner": runner, "seconds": h.seconds(t0)})
		p.missed.add(p.root, whyTime, rel)
		return nil, nil
	}
	if errors.Is(err, errIssueNotObject) {
		return nil, err
	}
	var left *unreadError
	if errors.As(err, &left) {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "unread", "runner": runner, "seconds": h.seconds(t0), "reason": left.reason})
		res := &fileResult{unchecked: true, text: notchecked.Line(string(left.reason), rel)}
		if p.out.Fit([]string{res.message()}, "", p.room.left(p.out)) == 0 {
			return nil, nil // no room for the line
		}
		p.room.spend(p.out, res.message())
		return res, nil
	}
	if why, logged := runReason(err); logged {
		p.missed.add(p.root, why, rel)
		return nil, nil
	}
	if err != nil {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "error", "runner": runner, "error": string(errkind.Of(err))})
		p.missed.add(p.root, whyFailed, rel)
		return nil, nil
	}
	rec := map[string]any{"file": rel, "runner": runner, "seconds": h.seconds(t0)}
	if isTemplate(rel) {
		all := len(issues)
		issues = slices.DeleteFunc(issues, credoIssue.fromCredo)
		if n := all - len(issues); n > 0 {
			rec["dropped"] = n
		}
		if len(issues) == 0 && olderThanTemplates(ctx, p.root) { // the setup check tells the user about such a package
			rec["outcome"], rec["reason"] = "unread", "the package before 0.9.0 reads no .heex file"
			logEvent(ctx, rec)
			return nil, nil
		}
	}
	mine := onChangedLines(issues, f.lines, f.all)
	news := fresh(ctx, p.set, f.path, mine)
	rec["outcome"], rec["issues"] = "checked", len(mine)
	if len(news) < len(mine) {
		rec["repeats"] = len(mine) - len(news)
	}
	logEvent(ctx, rec)
	if len(news) == 0 {
		return nil, nil
	}
	text, isBlocking, shown, err := render(news, rel, p.out, p.room.left(p.out))
	if err != nil {
		return nil, err
	}
	if len(shown) == 0 {
		return nil, nil // no room for an issue: they come with a later call
	}
	told := make([]reported.Key, len(shown))
	for n, i := range shown {
		told[n] = keyOf(f.path, i)
	}
	res := &fileResult{text: text, blocking: isBlocking, told: told}
	p.room.spend(p.out, res.message())
	return res, nil
}

// lookupStatus is how a change lookup ended.
type lookupStatus int

const (
	lookupFound     lookupStatus = iota // changed lines (or the whole file) to check
	lookupNoChange                      // nothing changed since HEAD
	lookupFailed                        // the lookup failed (a git timeout); the file was not looked at
	lookupGitFailed                     // git failed, which a later run does not change by itself
)

// changedLines is the changed lines of the edited file (all: the whole file counts), looked up
// with what is left before stop (at most lookupCap). A status other than lookupFound is logged.
func (h hook) changedLines(ctx context.Context, root, rel string, edited model.EditedFile, stop time.Time) (lines map[int]bool, all bool, status lookupStatus) {
	lookup := min(lookupCap, stop.Sub(h.now()))
	lines, all, err := h.lookup(ctx, root, edited, max(0, lookup))
	if err != nil {
		var le *changes.LookupError
		detail := err.Error()
		if errors.As(err, &le) {
			detail = le.Detail
		}
		logEvent(ctx, map[string]any{"file": rel, "outcome": "error", "error": string(errkind.Of(err)), "detail": detail})
		if errors.Is(err, changes.ErrGit) {
			return nil, false, lookupGitFailed
		}
		return nil, false, lookupFailed
	}
	if !all && len(lines) == 0 {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "skipped", "reason": "no changed lines"})
		return nil, false, lookupNoChange
	}
	return lines, all, lookupFound
}

// seconds is the time since t0 in seconds, rounded to two places.
func (h hook) seconds(t0 time.Time) float64 {
	return math.Round(h.now().Sub(t0).Seconds()*100) / 100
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

// isTemplate reports whether path is a HEEx template. Credo parses every file as Elixir and names a
// template as one it cannot parse; the package's checks (from 0.9.0) read it themselves. A template
// that is Elixir too, such as {@inner_content}, does parse: what Credo's own checks say about it is
// dropped.
func isTemplate(path string) bool { return pySuffix(path) == ".heex" }

// olderThanTemplates reports whether the project at root pins a version of the package whose checks
// read no template (see isTemplate); false for a pin that names no version or cannot be read. An app
// of an umbrella is pinned at the umbrella's root.
func olderThanTemplates(ctx context.Context, root string) bool {
	if outer, err := setupcheck.MixRoot(ctx, root, ""); err == nil && outer != "" {
		root = outer
	}
	pin, err := setupcheck.PinnedVersion(root)
	if err != nil {
		return false
	}
	_, err = versions.Parse(pin)
	return err == nil && !versions.AtLeastMinor(pin, 0, 9)
}

// isChecked reports whether the hook runs Credo on path.
func isChecked(path string) bool {
	s := pySuffix(path)
	return s == ".ex" || s == ".exs" || isTemplate(path)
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
	if h.lookup == nil {
		h.lookup = new(changes.Lookup).ChangedLines
	}
	rep := env.Explain
	var d model.Decision
	total, free := h.budgets()
	deadline := h.now().Add(total)
	set := reported.Open(env.DataDir, ev.SessionID, ev.AgentID)
	var putBack projlock.PutBack // one put-back bound for the whole call
	room := roomLeft{n: env.Room}
	var missing missed
	c := callShared{deadline: deadline, set: set, putBack: &putBack, out: env.Budget, room: &room, missed: &missing, retry: retries{}}
	defer c.retry.flush(ctx, c) // also when an error drops the decision
	spent := false              // the time budget is used up: the files left are only named
	var told []reported.Key
	for n, edited := range ev.Edits {
		path := edited.Path
		if !isChecked(path) {
			rep.Line(2, "file: %s: skipped, not an .ex, .exs or .heex file", path)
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
		if spent || deadline.Add(-free).Sub(h.now()) < time.Second {
			if !spent {
				logEvent(ctx, map[string]any{"file": path, "outcome": "skipped", "reason": "hook time budget"})
			}
			spent = true
			missing.add(root, whyBudget, relTo(root, path))
			continue
		}
		budget, err := envBudget()
		if err != nil {
			return model.Decision{}, err
		}
		var later []string // checked by this call anyway: not taken from the queue
		for _, e := range ev.Edits[n+1:] {
			later = append(later, e.Path)
		}
		c.budget = budget
		results, err := h.checkFile(ctx, c, root, edited, later)
		if err != nil {
			return model.Decision{}, err
		}
		for _, res := range results {
			d = add(d, res)
			told = append(told, res.told...)
		}
	}
	c.retry.flush(ctx, c) // a file that cannot be queued again is named below
	notices := missing.append(ctx, env, set, &room, &d)
	if ctx.Err() == nil { // after a signal the harness may drop the output
		told = append(told, notices...)
	}
	set.Record(ctx, told) // only now: an error above drops the decision, and nothing counts as told
	return d, nil
}

// message is the text a file's result sends: its first line and the issues, or the one line of a
// file that was not checked.
func (r fileResult) message() string {
	if r.unchecked {
		return r.text
	}
	if r.blocking {
		return blockingPrefix + r.text
	}
	return advisoryPrefix + r.text
}

// add is d with one file's result: a block when it holds a blocking issue, else context.
func add(d model.Decision, res fileResult) model.Decision {
	if res.blocking {
		d.Block = append(d.Block, res.message())
	} else {
		d.Context = append(d.Context, res.message())
	}
	return d
}
