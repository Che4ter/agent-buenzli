// Package checkrun is the one run of the hooks that check with a tool what the agent changed. It
// finds the changed files and lines, holds the deadline, keeps the findings on changed lines and
// tells them and what was not checked. A stack describes its tool in a Check.
//
// A run is advisory (context, never a block) and fails open. Every finding and every reason for
// something unchecked is told once per agent of a session, what ran out of time at every run. What
// a tool leaves without an answer is told as not checked, never taken as clean.
//
// The same run explains itself for `buenzli explain`: it takes every step up to the tool, starts
// none, and writes no log and no state.
package checkrun

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitcmd"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
)

const (
	// lookupCap caps the changed-lines lookup of one file (unit: time.Duration; not measured).
	lookupCap = 5 * time.Second
	// lookupGrace is the time for all lookups that a tool which used up the budget leaves, so that what
	// it found is told (unit: time.Duration; policy: a hook's timeout in stack.toml is at least 10 s
	// above its budget).
	lookupGrace = 5 * time.Second
)

// A Check is what a stack brings to a run: which files it wants, and its tool. What says so or has a
// default may stay unset.
type Check struct {
	Hook        string   // the hook field of its log lines
	LogVariable string   // the environment variable that names its log file
	Language    string   // whose hooks `stacks = []` switches off: "Go"
	Kind        string   // what a message calls one of the files: "Go file"
	Tool        string   // what the messages call the tool
	Header      string   // the line above the findings
	Place       string   // what a unit is, for explain: "module"
	Files       []string // for Commit: the Git pathspecs of the files
	Suffixes    []string // for Edits: how the names of the files end: ".go"
	Budget      int      // the deadline of a run when the option budget_ms is not set (unit: milliseconds)

	// Whole is for a tool that judges a unit and not its lines: each of its findings is told, wherever it
	// is, and a file that is a symbolic link counts as any other.
	Whole bool

	// SinceHead is for a tool whose finding may stand on another line than the edit that caused it: after
	// an edit it judges the lines that differ from HEAD, not only those of the edit.
	SinceHead bool

	// BlockHeader is the Header of a message that holds a finding with Block.
	BlockHeader string

	// Lock is where the lock and the queue of a unit lie, for a tool that must not run twice at a time
	// there; "" for no folder, and then it runs without. The run makes the folder, for this user alone;
	// Lock makes one that others may read. Only Edits uses it; nil = no lock.
	Lock func(dataDir, root string) (lock, queue string)
	// LockWait is how long a busy lock is waited for; 0 = 10 s.
	LockWait time.Duration

	// Group puts the changed files, some of them gone, of the worktree top into the units that the
	// tool runs in; PerFile makes one from a function for one file. It starts no tool.
	Group func(ctx context.Context, job Job, top string, files []string) Groups
	// Run runs the tool on the units until ctx ends and answers with an Outcome for each, in their
	// order. It is not called without a unit.
	Run func(ctx context.Context, job Job, units []Unit) []Outcome
	// Plan is what Run would do with the unit, one line for each step, or why it would do nothing. It
	// starts no tool.
	Plan func(ctx context.Context, u Unit) (steps []string, skip string)

	// StillOpen is the line for n findings that the agent was told before; nil = notchecked.StillOpen.
	StillOpen func(n int) string

	Clock func() time.Time // nil = time.Now

	lookup time.Duration // the cap for the lookup of one file; 0 = lookupCap
}

// A Unit is the changed files of one folder that a tool runs in.
type Unit struct {
	Top   string // the root of the Git worktree; the run sets it
	Root  string
	Files []string // absolute paths, sorted; some may be gone (changes.Gone)
}

// Groups is where the changed files of a worktree belong. A file may be in several units. One that is
// in none, neither left out nor in a gap, is not seen by anybody.
type Groups struct {
	Units []Unit
	Left  []Left
	Gaps  []Gap
}

// Left is a file that is not one to check, and why, in a word or two for the log and explain.
type Left struct{ File, Why string }

// PerFile is a Check's Group that asks unit for each file: the folder that the tool runs in, or why
// the file is not one to check.
func PerFile(unit func(top, file string) (root, skip string)) func(context.Context, Job, string, []string) Groups {
	return func(_ context.Context, _ Job, top string, files []string) (g Groups) {
		for _, file := range files {
			root, skip := unit(top, file)
			if skip != "" {
				g.Left = append(g.Left, Left{File: file, Why: skip})
				continue
			}
			at := slices.IndexFunc(g.Units, func(u Unit) bool { return u.Root == root })
			if at < 0 {
				at, g.Units = len(g.Units), append(g.Units, Unit{Root: root})
			}
			g.Units[at].Files = append(g.Units[at].Files, file)
		}
		return g
	}
}

// An Outcome is what a tool told about a unit. One that says neither Checked nor Silent and has
// neither a Gap nor a Late file is told as not checked.
type Outcome struct {
	Checked  bool   // the tool looked at the unit; Gaps names what of it it did not
	Silent   string // why it did not and the agent is not told: something else tells it
	Findings []Finding
	Gaps     []Gap
	// Late is the files of the unit there was no time for, for a Check that runs on Edits. A file from the
	// queue goes back there, any other is told.
	Late []string
	// Unable says that the tool cannot run at all for now: files from the queue go back there too.
	Unable bool
	// Scopes is what the tool looked at one by one, where that is less than the unit.
	Scopes []Scope
	Log    map[string]any // a log line of the unit; the run adds how many issues it kept and dropped
}

// A Scope is a file or a folder that a tool looked at by itself.
type Scope struct {
	Path     string
	Answered bool           // with a whole answer: what an earlier round of the same run found there is outdated
	Log      map[string]any // a log line of the scope, with how many of its issues the run kept and dropped
}

// A Finding is one message of a tool. It is told at the first of its places that touches a changed
// line, and dropped without one; that of a Whole check needs no place.
type Finding struct {
	Places  []Place
	Message string
	Code    string // of the rule, in brackets behind the message, which is cut before it; "" = none

	// Key and Text replace what is made of the place and the message: under which key it is told once,
	// and its line below the header, without the "- ". A Whole check sets both.
	Key  reported.Key
	Text string
	// Say is Text for the Places that touch a changed line; nil = Text.
	Say func(touched []Place) string
	// Reach is how many lines before and after a place count as the place itself, for a tool that names
	// the lines beside the one that is the cause.
	Reach int

	Block bool   // the agent has to repair it before it goes on
	Scope string // the Path of the Scope that it is from
}

// A Place is lines of a file, both included.
type Place struct {
	File        string // an absolute path
	First, Last int
}

// A Gap is something that was not checked. It is told once per Key, or at every run with the zero
// Key.
type Gap struct {
	Key  reported.Key
	Late bool   // it ran out of time: told before anything else when room is short
	Head string // the start of a line that all gaps with this Head share, without its colon; "" = Text is a line of its own
	Text string
	// Short is what a line of its own says when Text has no room; "" = nothing.
	Short string
}

// Each is a Check's Run that checks one unit after the other with run.
func Each(run func(context.Context, Job, Unit) Outcome) func(context.Context, Job, []Unit) []Outcome {
	return func(ctx context.Context, job Job, units []Unit) []Outcome {
		out := make([]Outcome, len(units))
		for i, u := range units {
			out[i] = run(ctx, job, u)
		}
		return out
	}
}

// A Job is what a tool's run knows of the hook run around it.
type Job struct {
	hook, tool, kind string
	cwd, base        string // where the names of files and of folders are seen from
	log              func(context.Context, map[string]any)
	now              func() time.Time
	budget           time.Duration
}

// Budget is the time that the whole run has.
func (j Job) Budget() time.Duration { return j.budget }

// Name is path as a message names it: seen from the working folder.
func (j Job) Name(path string) string {
	if rel, ok := project.Rel(j.cwd, path); ok {
		path = rel
	}
	return notchecked.OneLine(path, maxName)
}

// Where is the folder root as a message names it: seen from the project root.
func (j Job) Where(root string) string { return notchecked.Where(j.base, root) }

// NotChecked is the Head of the gaps that share a reason: it names the tool.
func (j Job) NotChecked(reason string) string {
	return "Not checked by " + j.tool + " (" + reason + ")"
}

// For is j for a part of the check that a message calls tool.
func (j Job) For(tool string) Job {
	j.tool = tool
	return j
}

// Late is the gaps of the named things that ran out of time.
func (j Job) Late(names ...string) []Gap {
	out := make([]Gap, len(names))
	for i, name := range names {
		out[i] = Gap{Late: true, Head: j.NotChecked("time"), Text: name}
	}
	return out
}

// GitFailed is the gap of what, told once for the file or folder at path that git failed on.
func (j Job) GitFailed(path, what string) Gap {
	return j.Once(path, "git failed", what)
}

// Once is the gap that what was not checked for reason, told once for the file or folder at path.
func (j Job) Once(path, reason, what string) Gap {
	return Gap{
		Key:  reported.Key{File: fileio.Real(path), Message: j.hook + ": not checked: " + reason},
		Head: j.NotChecked(reason), Text: what,
	}
}

// Files is n changed files of the folder root as a message names them when it cannot name each.
func (j Job) Files(n int, root string) string {
	return count(n, "changed "+j.kind) + " in " + j.Where(root)
}

// Log writes a line to the hook's log.
func (j Job) Log(ctx context.Context, rec map[string]any) { j.log(ctx, rec) }

// Now is the time of the run's clock.
func (j Job) Now() time.Time { return j.now() }

// Commit is c as the hook of a pre_shell event: on a command that runs `git commit`, it checks what
// differs from HEAD in the worktree of each commit, a superset of what the commit takes. A commit
// whose folder is not known is left out (see gitcmd).
func (c Check) Commit() model.Handler {
	return func(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
		if ev.Kind != model.PreShell {
			return model.Decision{}, nil
		}
		return c.commit(ctx, ev, env), nil
	}
}

func (c Check) commit(ctx context.Context, ev model.Event, env model.HookEnv) model.Decision {
	r := c.newRun(ev, env)
	dirs := gitcmd.CommitDirs(ev.Command, ev.Cwd)
	if len(dirs) == 0 {
		r.explain("decision: skip, the command runs no git commit in a folder the hook can tell")
		return model.Decision{}
	}
	r.examine(ctx, dirs)
	if env.Explain.Enabled() {
		return model.Decision{}
	}
	return r.tell(ctx) // the budget does not end the record of what was told
}

func (c Check) newRun(ev model.Event, env model.HookEnv) *run {
	r := &run{Check: c, ev: ev, env: env, files: map[string]changed{}, looked: map[string]looked{}}
	r.job = Job{hook: c.Hook, tool: c.Tool, kind: c.Kind, cwd: ev.Cwd, base: cmp.Or(ev.Root, ev.Cwd), log: r.log, now: c.Clock}
	if c.Clock == nil {
		r.job.now = time.Now // TIME-01: deadlines and elapsed times of a process run are wall-clock durations
	}
	return r
}

// run is the state of one hook run.
type run struct {
	Check
	ev  model.Event
	env model.HookEnv
	job Job

	tops   []string                    // the worktrees looked at: several commits in one are one check
	files  map[string]changed          // the changed files, by their real path
	edits  map[string]model.EditedFile // the files of an edit, by their real path; nil for a commit
	others map[string]string           // the files that this agent did not change: who left each in the queue ("" = not known), by its real path
	units  []Unit
	lookup changes.Lookup
	looked map[string]looked // by the real path of the file
	budget time.Duration
	end    time.Time // of the budget
	until  time.Time // the end of the lookups
	found  []found
	gaps   []Gap
}

// found is a finding on a changed line.
type found struct {
	key    reported.Key
	text   string
	block  bool
	scope  string
	others bool // in a file that another agent changed
}

// changed is a changed file: its path, and the folder that git is asked in about its lines.
type changed struct{ top, path string }

// gitFolder is the folder that git is asked in about the file at path: top, the worktree of a commit,
// or for an edit the file's own folder, since a tool call may edit a file of a repository below the
// project root, which the repository of the root knows nothing of.
func (r *run) gitFolder(top, path string) string {
	if r.edits != nil {
		return filepath.Dir(path)
	}
	return top
}

// looked is the answer about the changed lines of a file.
type looked struct {
	lines changes.Lines
	err   error
}

// explain adds a line to the report of `buenzli explain`; nothing in a real run.
func (r *run) explain(format string, args ...any) { r.env.Explain.Line(2, format, args...) }

// log writes a line to the hook's log; nothing while explaining.
func (r *run) log(ctx context.Context, rec map[string]any) {
	if !r.env.Explain.Enabled() {
		hooklog.EventTo(ctx, r.LogVariable, rec, r.Hook)
	}
}

// logError logs the error of a step, with what else rec says.
func (r *run) logError(ctx context.Context, step string, err error, rec map[string]any) {
	rec["outcome"], rec["step"], rec["detail"], rec["error"] = "error", step, err.Error(), string(errkind.Of(err))
	r.log(ctx, rec)
}

// start starts the budget and returns the context that ends with it.
func (r *run) start(ctx context.Context) (context.Context, context.CancelFunc) {
	r.budget = time.Duration(max(1, r.env.Options.Int("budget_ms", r.Budget))) * time.Millisecond
	r.job.budget = r.budget
	r.explain("budget: %s for all %ss, then the rest is named as not checked", r.budget, r.Place)
	r.end = r.job.Now().Add(r.budget)
	r.until = r.end
	return context.WithDeadline(ctx, r.end)
}

// graceForLookups gives the lookups after a tool their time, whatever the tool left of the budget.
func (r *run) graceForLookups() {
	if grace := r.job.Now().Add(lookupGrace); grace.After(r.end) {
		r.until = grace
	}
}

// examine checks the commits in the folders dirs within the budget; while explaining it says so.
func (r *run) examine(ctx context.Context, dirs []string) {
	bounded, cancel := r.start(ctx)
	defer cancel()
	for _, dir := range dirs {
		r.commitIn(bounded, dir)
	}
	switch {
	case len(r.units) == 0:
	case r.env.Explain.Enabled():
		r.explainUnits(bounded)
	default:
		outcomes := r.Run(bounded, r.job, r.units)
		r.graceForLookups()
		for i, u := range r.units {
			var o Outcome
			if i < len(outcomes) {
				o = outcomes[i]
			}
			// What a tool found is told also when the run was ended meanwhile; the lookups have their own end.
			r.judge(context.WithoutCancel(ctx), u, o)
		}
	}
}

// commitIn adds the units of the commit in the folder dir.
func (r *run) commitIn(ctx context.Context, dir string) {
	r.explain("git commit in: %s", dir)
	top, files, err := changes.Files(ctx, dir, r.Files...)
	if err != nil && r.env.OffIn(dir, top) { // says nothing about the other folders of the worktree
		r.explain("decision: skip, `stacks = []` switches the %s hooks off there", r.Language)
		r.log(ctx, map[string]any{"outcome": "skipped", "reason": "switched off"})
		return
	}
	if top != "" {
		if slices.Contains(r.tops, top) {
			r.explain("decision: skip, the worktree of the commit before it")
			return
		}
		r.tops = append(r.tops, top)
	}
	files, off := r.env.SwitchedOn(files, top)
	for _, f := range off {
		r.explain("file: %s: skipped, `stacks = []` switches the %s hooks off there", r.job.Name(f), r.Language)
	}
	if len(off) > 0 {
		r.log(ctx, map[string]any{"outcome": "skipped", "reason": "switched off", "files": len(off)})
	}
	root := cmp.Or(top, dir)
	all := "the changed " + r.Kind + "s in " + r.job.Where(root)
	switch {
	case err != nil && ctx.Err() != nil:
		r.explain("decision: not checked, the time ended before the changed files were listed")
		r.log(ctx, map[string]any{"outcome": "timeout", "step": "changed files"})
		r.gaps = append(r.gaps, r.job.Late(all)...)
	case err != nil:
		r.explain("decision: not checked, the changed files cannot be listed (%s)", err.Error())
		r.logError(ctx, "changed files", err, map[string]any{})
		r.gaps = append(r.gaps, r.job.GitFailed(root, all))
	case top == "":
		r.explain("decision: skip, not in a Git worktree")
		r.log(ctx, map[string]any{"outcome": "skipped", "reason": "not in a Git worktree"})
	case len(files) > 0:
		r.add(ctx, top, files)
	case len(off) > 0:
		r.explain("decision: skip, no changed %ss against HEAD in a project that has the hooks on", r.Kind)
	default:
		r.explain("decision: skip, no changed %ss against HEAD", r.Kind)
		r.log(ctx, map[string]any{"outcome": "skipped", "reason": "no changed " + r.Kind + "s"})
	}
}

// add groups the files of the worktree top into units.
func (r *run) add(ctx context.Context, top string, files []string) {
	g := r.Group(ctx, r.job, top, files)
	left := map[string]int{} // the files left out, by the reason
	for _, l := range g.Left {
		r.explain("file: %s: skipped, %s", r.job.Name(l.File), l.Why)
		left[l.Why]++
	}
	for why, n := range left {
		r.log(ctx, map[string]any{"outcome": "skipped", "reason": why, "files": n})
	}
	for _, gap := range g.Gaps {
		r.explain("not checked: %s", gap.Text)
		r.log(ctx, map[string]any{"outcome": "not_checked", "step": "changed files", "detail": gap.Text})
	}
	r.gaps = append(r.gaps, g.Gaps...)
	for _, u := range g.Units {
		if r.env.OffIn(u.Root, top) {
			r.explain("%s: %s: skipped, `stacks = []` switches the %s hooks off there", r.Place, u.Root, r.Language)
			r.log(ctx, map[string]any{"outcome": "skipped", "reason": "switched off", "unit": u.Root})
			continue
		}
		if !r.Whole && r.edits == nil {
			u.Files = r.withoutLinks(ctx, u.Files)
		}
		if len(u.Files) == 0 {
			continue
		}
		u.Top = top
		r.units = append(r.units, u)
		for _, path := range u.Files {
			real := fileio.Real(path)
			if _, known := r.files[real]; !known {
				r.files[real] = changed{top: r.gitFolder(cmp.Or(top, u.Root), path), path: path}
				r.explainFile(ctx, path)
			}
		}
	}
}

// withoutLinks is files without the symbolic links, which are told as not checked: git compares the
// name that a link holds, and the lines are those of the file it names.
func (r *run) withoutLinks(ctx context.Context, files []string) []string {
	return slices.DeleteFunc(slices.Clone(files), func(path string) bool {
		if !isLink(path) {
			return false
		}
		const reason = "symbolic link"
		r.explain("file: %s: not checked, %s", r.job.Name(path), reason)
		r.log(ctx, map[string]any{"outcome": "not_checked", "reason": reason, "file": path})
		gap := r.job.Once(filepath.Dir(path), reason, r.job.Name(path))
		gap.Key.Message += ": " + filepath.Base(path) // the link itself, not the file it names
		r.gaps = append(r.gaps, gap)
		return true
	})
}

// explainFile says what the run knows of a changed file; nothing in a real run, which looks up the
// lines of the files with a finding only.
func (r *run) explainFile(ctx context.Context, path string) {
	if !r.env.Explain.Enabled() {
		return
	}
	name := r.job.Name(path)
	switch {
	case changes.Gone(path):
		r.explain("file: %s, deleted", name)
		return
	case r.Whole:
		r.explain("file: %s, differs from HEAD", name)
		return
	}
	switch lines, err := r.lines(ctx, fileio.Real(path)); {
	case err != nil && r.edits != nil:
		r.explain("file: %s: its changed lines cannot be read (%s)", name, err.Error())
	case err != nil:
		r.explain("file: %s: its changed lines cannot be read (%s); a finding in it would be told as not checked", name, err.Error())
	case lines.All:
		r.explain("file: %s, every line (untracked file or no HEAD commit)", name)
	case len(lines.Set) == 0:
		r.explain("file: %s, no new line (lines were only deleted, or its mode changed)", name)
	default:
		r.explain("file: %s, %s", name, changedLines(lines.Set))
	}
}

// changedLines is how many lines of set are changed, and the first of them.
func changedLines(set map[int]bool) string {
	numbers := slices.Sorted(maps.Keys(set))
	names := make([]string, min(len(numbers), maxShown))
	for i := range names {
		names[i] = strconv.Itoa(numbers[i])
	}
	return count(len(numbers), "changed line") + ": " + strings.Join(names, ", ") + more(", ", len(numbers)-len(names))
}

// lines is the changed lines of the changed file with the real path real, looked up once.
func (r *run) lines(ctx context.Context, real string) (changes.Lines, error) {
	l, known := r.looked[real]
	if !known {
		timeout := min(cmp.Or(r.Check.lookup, lookupCap), r.until.Sub(r.job.Now()))
		if timeout <= 0 {
			l.err = changes.ErrTimeout
		} else {
			file := model.EditedFile{Path: r.files[real].path, ByDiff: true}
			if e, edited := r.edits[real]; edited && !r.SinceHead {
				file = e
			}
			l.lines.Set, l.lines.All, l.err = r.lookup.ChangedLines(ctx, r.files[real].top, file, timeout)
		}
		r.looked[real] = l
	}
	return l.lines, l.err
}

// explainUnits says what the tool would do with each unit.
func (r *run) explainUnits(ctx context.Context) {
	what := "the findings on the changed lines"
	if r.Whole {
		what = "the findings"
	}
	for _, u := range r.units {
		r.explain("%s: %s", r.Place, u.Root)
		if r.edits != nil {
			all := u.Files
			if u.Files = r.changed(ctx, u); len(u.Files) == 0 {
				r.explain("decision: %s", r.noStart(ctx, all))
				continue
			}
		}
		steps, skip := r.Plan(ctx, u)
		for _, line := range steps {
			r.explain("%s", line)
		}
		if skip != "" {
			r.explain("decision: skip, %s", skip)
			continue
		}
		r.explain("decision: report %s and what was not checked, each once per agent of a session; what the time does not suffice for at every run", what)
	}
}

// noStart is why an edit of files starts no tool.
func (r *run) noStart(ctx context.Context, files []string) string {
	for _, f := range files {
		if _, err := r.lines(ctx, fileio.Real(f)); err != nil {
			return "start no tool, report the files whose changed lines cannot be read as not checked"
		}
	}
	return "skip, no changed lines"
}

// judge takes what the tool told of the unit u.
func (r *run) judge(ctx context.Context, u Unit, o Outcome) {
	all, byScope := r.keep(ctx, u, o.Findings)
	if o.Log != nil {
		o.Log["issues"], o.Log["dropped"] = all.kept, all.dropped
		r.log(ctx, o.Log)
	}
	for _, s := range o.Scopes {
		if s.Log != nil {
			s.Log["issues"], s.Log["dropped"] = byScope[s.Path].kept, byScope[s.Path].dropped
			r.log(ctx, s.Log)
		}
	}
	r.gaps = append(r.gaps, o.Gaps...)
	if !o.Checked && o.Silent == "" && len(o.Gaps) == 0 && len(o.Late) == 0 {
		r.log(ctx, map[string]any{"outcome": "error", "step": "run", "unit": u.Root, "detail": "the check gave no answer"})
		r.gaps = append(r.gaps, r.job.Once(u.Root, r.Tool+" gave no answer", r.job.Name(u.Root)))
	}
}

// tally is how many findings were kept and how many dropped.
type tally struct{ kept, dropped int }

// keep takes the findings of the unit u that touch a changed line, and returns how many those are and
// how many do not, of all and by their Scope. One in a file whose changed lines are not known is neither:
// the file is told as not checked.
func (r *run) keep(ctx context.Context, u Unit, findings []Finding) (all tally, byScope map[string]tally) {
	byScope = map[string]tally{}
	count := func(f Finding, kept, dropped int) {
		of := byScope[f.Scope]
		byScope[f.Scope] = tally{of.kept + kept, of.dropped + dropped}
		all = tally{all.kept + kept, all.dropped + dropped}
	}
	real := map[string]string{} // by the path as the tool names it
	for _, f := range findings {
		if r.Whole {
			r.found = append(r.found, f.found("", nil))
			count(f, 1, 0)
			continue
		}
		var touched []Place
		name, unknown := "", false
		for _, at := range f.Places {
			path, known := real[at.File]
			if !known {
				path = fileio.Real(at.File)
				real[at.File] = path
			}
			file, listed := r.files[path]
			if !listed && r.edits == nil {
				continue // every changed file of a commit is listed
			}
			if !listed {
				file = changed{top: r.gitFolder(u.Root, at.File), path: at.File}
				r.files[path] = file
			}
			_, asked := r.looked[path]
			lines, err := r.lines(ctx, path)
			if err != nil {
				unknown = true
				if !asked {
					r.notLookedUp(ctx, file.path, err)
				}
				continue
			}
			if lines.Touches(at.First-f.Reach, at.Last+f.Reach) {
				name, touched = r.job.Name(file.path), append(touched, Place{File: file.path, First: at.First, Last: at.Last})
				if f.Say == nil {
					break
				}
			}
		}
		switch {
		case len(touched) > 0:
			r.found = append(r.found, f.found(name, touched))
			count(f, 1, 0)
		case !unknown:
			count(f, 0, 1)
		}
	}
	return all, byScope
}

// notLookedUp notes that the changed lines of the file at path are not known for err: what the tool
// found in it cannot be judged.
func (r *run) notLookedUp(ctx context.Context, path string, err error) {
	switch {
	case errors.Is(err, changes.ErrTimeout):
		r.log(ctx, map[string]any{"outcome": "timeout", "step": "changed lines", "file": path})
		r.gaps = append(r.gaps, r.job.Late(r.job.Name(path))...)
	case errors.Is(err, changes.ErrGit):
		r.logError(ctx, "changed lines", err, map[string]any{"file": path})
		r.gaps = append(r.gaps, r.job.GitFailed(path, r.job.Name(path)))
	default:
		r.logError(ctx, "changed lines", err, map[string]any{"file": path})
		r.gaps = append(r.gaps, r.job.Once(path, "the file cannot be read", r.job.Name(path)))
	}
}

// found is f as it is told at the places touched, the first of which a message calls name; those of a
// Whole check are none.
func (f Finding) found(name string, touched []Place) found {
	var at Place
	if len(touched) > 0 {
		at = touched[0]
	}
	code := ""
	if f.Code != "" {
		code = " (" + f.Code + ")"
	}
	out := found{key: f.Key, text: f.Text, block: f.Block, scope: f.Scope}
	if out.key == (reported.Key{}) {
		out.key = reported.Key{File: at.File, Line: at.First, Message: f.Message + code}
	}
	switch {
	case f.Say != nil:
		out.text = name + ": " + f.Say(touched)
	case out.text == "" && at.First == 0: // of the file
		out.text = fmt.Sprintf("%s: %s%s", name, notchecked.OneLine(f.Message, maxMessage), code)
	case out.text == "":
		out.text = fmt.Sprintf("%s:%d: %s%s", name, at.First, notchecked.OneLine(f.Message, maxMessage), code)
	}
	out.text = "- " + out.text
	return out
}

// isLink reports whether the file itself is a symbolic link.
func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&fs.ModeSymlink != 0
}

// count is "1 <thing>" or "<n> <thing>s".
func count(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return fmt.Sprintf("%d %ss", n, thing)
}
