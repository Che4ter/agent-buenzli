// Package clippycommit is the PreToolUse hook `rust.clippy_commit` (pre_shell): before a shell
// command that runs `git commit`, Clippy on the packages holding Rust files changed against HEAD,
// reporting only the findings on the changed lines, each once per session and agent.
//
// The changed files are the staged, unstaged and untracked-not-ignored .rs files of the Git
// worktree of each `git commit` invocation (its folder as gitcmd tells it; a commit whose folder is
// not known is left out), without those of crates that `cargo vendor` copied: a superset of what
// the commit takes of the project's own files. Clippy runs once per workspace, in
// the workspace's folder, offline and with the lock file as it is, so it downloads and changes
// nothing but the build folder. In the time that is left it runs once more on the whole workspace
// (workspace.go), to tell the packages that no longer compile with what the commit changes.
//
// The hook is advisory (context, never a block) and fails open. A package that was not checked (no
// Clippy, a git that fails, a lock file that does not match, a compile error, a denied lint that stopped its other
// targets, output that could not be read, ...) is told once per agent of a session, under the keys
// that rust.fmt_changed uses too. Running out of the budget (option budget_ms, default 30000) is
// told at every commit for the changed packages and once for those that use them, with the command
// that builds what is missing: cargo keeps what it built, so the next commit goes on from there.
//
// Env: BUENZLI_RUST_LOG (append the outcome, workspace, timing and counts of each run as JSON
// lines).
package clippycommit

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitcmd"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	// defaultBudget is the deadline of one hook run (option budget_ms; unit: milliseconds).
	defaultBudget = 30_000
	// lookupCap caps the changed-lines lookup of one file (unit: time.Duration).
	lookupCap = 5 * time.Second
	// hookName is the hook field of its log lines.
	hookName = "rust.clippy_commit"
	// outputUnread is the reason for a package of a run whose output was not read whole.
	outputUnread cargoproj.Reason = "output_unread"
	// targetNotBuilt is the reason for a changed file of a target that the command leaves out.
	targetNotBuilt cargoproj.Reason = "target_not_built"
	// brokenTogether is the reason for a changed package, or one that uses such a one, that does
	// not compile when the whole workspace is built.
	brokenTogether cargoproj.Reason = "does_not_compile_together"
	// usersNotBuilt is the reason for the packages that use a changed one and were not built,
	// usersLate the one when time ran out.
	usersNotBuilt cargoproj.Reason = "users_not_built"
	usersLate     cargoproj.Reason = "users_time"
)

// hook is the seams of one run. The zero hook is the binary's.
type hook struct {
	cargoproj.Seams
}

// Handler is the hook: on a pre_shell event whose command runs `git commit`, Clippy's findings on
// the changed Rust lines and what was not checked, as advisory context.
func Handler() model.Handler { return hook{}.handle }

// changedFile is a file of the commit and its changed lines.
type changedFile struct {
	path  string
	lines cargoproj.Lines
}

// run is the state of one hook run: what it found and what it did not check.
type run struct {
	hook
	ev      model.Event
	env     model.HookEnv
	base    string // what a message names folders from
	changed map[string]changedFile
	lookup  changes.Lookup

	units    []unit
	findings []item
	skipped  []item                      // nothing of a workspace or package was checked: whole lines
	packages map[cargoproj.Reason][]item // the packages of the lines in packageLines
	late     []lateLine
	vendored int // changed files of crates that cargo vendor copied
}

// item is a piece of the message that is told once.
type item struct {
	key  reported.Key
	text string
}

func (h hook) handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	if ev.Kind != model.PreShell {
		return model.Decision{}, nil
	}
	dirs := gitcmd.CommitDirs(ev.Command, ev.Cwd)
	budget := time.Duration(max(1, env.Options.Int("budget_ms", defaultBudget))) * time.Millisecond
	if env.Explain.Enabled() {
		explainRun(ctx, env, ev, dirs, budget)
		return model.Decision{}, nil
	}
	if len(dirs) == 0 {
		return model.Decision{}, nil
	}
	r := h.examine(ctx, ev, env, dirs, budget)
	return r.decision(ctx, env), nil // the budget does not end the record of what was told
}

// examine checks the commits of ev in the folders dirs within the budget.
func (h hook) examine(ctx context.Context, ev model.Event, env model.HookEnv, dirs []string, budget time.Duration) *run {
	ctx, cancel := context.WithDeadline(ctx, h.Now().Add(budget))
	defer cancel()
	r := &run{hook: h, ev: ev, env: env, base: cmp.Or(ev.Root, ev.Cwd), changed: map[string]changedFile{}, packages: map[cargoproj.Reason][]item{}}
	var tops []string // several commits in one worktree are one check
	for _, dir := range dirs {
		if top := r.lookUp(ctx, dir, tops); top != "" {
			tops = append(tops, top)
		}
	}
	if r.vendored > 0 {
		cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "skipped", "reason": "vendored", "files": r.vendored})
	}
	// The changed packages of every workspace come before the packages that use them.
	alone := make([]answer, len(r.units))
	for i, u := range r.units {
		alone[i] = r.clippy(ctx, u, args(u.pkgs))
	}
	for i, u := range r.units {
		r.tell(ctx, u, alone[i], r.withWorkspace(ctx, u, alone[i]))
	}
	return r
}

// lookUp finds the changed files, lines and packages of the worktree of dir, unless it is one of
// done, and returns its root ("" without one).
func (r *run) lookUp(ctx context.Context, dir string, done []string) (top string) {
	top, files, err := cargoproj.ChangedFiles(ctx, dir)
	files, off := r.env.SwitchedOn(files, top)
	switch {
	case err != nil && r.env.OffIn(dir, top):
		cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "skipped", "reason": "switched off"})
		return top
	case err != nil && ctx.Err() != nil:
		cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "timeout", "step": "changed files"})
		r.late = append(r.late, lateLine{short: lateList(r.where(cmp.Or(top, dir)))})
		return top
	case err != nil:
		cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "error", "step": "changed files", "detail": err.Error(), "error": string(errkind.Of(err))})
		r.gitFailed(cmp.Or(top, dir), "the changed Rust files in "+r.where(cmp.Or(top, dir))+".")
		return top
	case top == "":
		cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "skipped", "reason": "not in a Git worktree"})
		return ""
	case slices.Contains(done, top):
		return ""
	case len(off) > 0:
		cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "skipped", "reason": "switched off", "files": len(off)})
	case len(files) == 0:
		cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "skipped", "reason": "no changed Rust files"})
	}
	if len(files) == 0 {
		return top
	}
	all := len(files)
	files = slices.DeleteFunc(files, func(f string) bool { return cargoproj.Vendored(f, top) })
	r.vendored += all - len(files)
	files, unread := r.lookUpLines(ctx, top, files)
	found, misses, unknown := units(ctx, r.Runner(), top, files)
	if len(unknown) > 0 {
		cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "timeout", "step": "metadata", "files": len(unknown)})
	}
	if n := unread + len(unknown); n > 0 {
		r.late = append(r.late, lateLine{short: lateFiles(n, r.where(top))})
	}
	for _, m := range misses {
		reason, detail := cargoproj.Failure(m.out, m.err, m.root, m.manifest)
		r.skip(ctx, m.root, reason, detail)
	}
	r.units = append(r.units, found...)
	return top
}

// lookUpLines looks up the changed lines of the files and returns those that could be read. One that
// is gone or only lost lines has none, but what used them may no longer compile. When a
// lookup runs out of time the files from it on are not looked at: unread is their number.
func (r *run) lookUpLines(ctx context.Context, top string, files []string) (kept []string, unread int) {
	var failed []string
	defer func() {
		if len(failed) > 0 {
			r.gitFailed(top, r.fileList(failed))
		}
	}()
	for i, file := range files {
		if isLink(file) {
			// What git compares of it is the name it links to; the lines are those of that file.
			cargoproj.LogEvent(ctx, hookName, map[string]any{"file": file, "outcome": "skipped", "reason": "symbolic link"})
			continue
		}
		if cargoproj.Gone(file) {
			r.changed[realPath(file)] = changedFile{path: file}
			kept = append(kept, file)
			continue
		}
		timeout := lookupCap
		if dl, has := ctx.Deadline(); has {
			timeout = max(0, min(timeout, dl.Sub(r.Now())))
		}
		set, all, err := r.lookup.LinesSinceHead(ctx, top, file, timeout)
		switch {
		case errors.Is(err, changes.ErrTimeout):
			cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "timeout", "step": "changed lines", "files": len(files) - i})
			return kept, len(files) - i
		case err != nil:
			cargoproj.LogEvent(ctx, hookName, map[string]any{"file": file, "outcome": "error", "step": "changed lines", "error": string(errkind.Of(err))})
			failed = append(failed, file)
			continue
		}
		r.changed[realPath(file)] = changedFile{path: file, lines: cargoproj.Lines{Set: set, All: all}}
		kept = append(kept, file)
	}
	return kept, 0
}

// gitFailed notes that what, files of the worktree top, was not checked because git failed.
func (r *run) gitFailed(top, what string) {
	r.skipped = append(r.skipped, item{key: cargoproj.NoticeKey(top, cargoproj.GitFailed, hookName), text: notchecked.Line("git failed", what)})
}

// realPath is path with its symbolic links resolved, to compare what git and cargo call a file: a
// member of a workspace may be a link to its folder, and a module a link to its file.
func realPath(path string) string {
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	if dir := filepath.Dir(path); dir != path {
		return filepath.Join(realPath(dir), filepath.Base(path)) // the file is gone
	}
	return path
}

// isLink reports whether the file itself is a symbolic link.
func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&fs.ModeSymlink != 0
}

func (r *run) where(root string) string { return cargoproj.Where(r.base, root) }

// skip notes that nothing in the workspace folder root, or of a package in it, was checked.
func (r *run) skip(ctx context.Context, root string, reason cargoproj.Reason, detail string) {
	r.skipped = r.note(ctx, r.skipped, root, reason, detail, cargoproj.Notice(r.where(root), reason, detail))
}

// leave notes that the package p of the workspace u, or a part of it, was not checked.
func (r *run) leave(ctx context.Context, u unit, p cargoproj.Package, reason cargoproj.Reason, more string) {
	text := cargoproj.OneLine(p.Name, maxName)
	if more != "" {
		text += " (" + more + ")"
	}
	r.packages[reason] = r.note(ctx, r.packages[reason], u.meta.Root, reason, p.Name, text)
}

func (r *run) note(ctx context.Context, to []item, root string, reason cargoproj.Reason, detail, text string) []item {
	cargoproj.LogEvent(ctx, hookName, map[string]any{"workspace": root, "outcome": "not_checked", "reason": string(reason), "detail": detail})
	return append(to, item{key: cargoproj.NoticeKey(root, reason, detail), text: text})
}

// lockWait is what cargo prints when another cargo holds a lock.
var lockWait = regexp.MustCompile(`(?m)^ +Blocking waiting for file lock\b`)

// answer is what one Clippy run told. The zero answer is a run that was not started for want of time.
type answer struct {
	out     cargoproj.Output
	err     error
	res     result
	outcome string             // "checked", "failed" or "timeout"; "" when it was not started
	broken  map[string]finding // brokenPackages
	stopped map[string]bool    // stoppedBuilds
	seconds float64
}

// clippy runs cargo with args in the workspace of u.
func (r *run) clippy(ctx context.Context, u unit, args []string) answer {
	if ctx.Err() != nil {
		return answer{}
	}
	t0 := r.Now()
	var d decoder
	out, err := r.Runner()(ctx, cargoproj.Call{Dir: u.meta.Root, Name: "cargo", Args: args, Line: d.Line})
	a := answer{out: out, err: err, res: d.result(), outcome: "checked"}
	if !a.res.finished {
		a.outcome = "failed" // before the build, or something ended cargo
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			a.outcome = "timeout"
		}
	}
	stderr := string(out.Stderr)
	a.broken = brokenPackages(u, a.res, stderr)
	a.stopped = stoppedBuilds(stderr)
	a.seconds = math.Round(r.Now().Sub(t0).Seconds()*100) / 100
	return a
}

// tell notes the findings on changed lines and the packages of u that were not checked: alone is
// the answer about them, both the one about the whole workspace. A package that compiled alone was
// checked; another one is judged by the workspace, when that run finished, since a member may switch
// on the feature it lacks.
func (r *run) tell(ctx context.Context, u unit, alone, both answer) {
	if alone.outcome == "" {
		cargoproj.LogEvent(ctx, hookName, map[string]any{"workspace": u.meta.Root, "outcome": "timeout", "step": "not started", "packages": len(u.pkgs)})
		r.late = append(r.late, r.latePackages(u, u.pkgs, u.pkgs, false))
		return
	}
	if !both.res.finished {
		r.keep(u, both.res.findings)
		r.judge(ctx, u, u.pkgs, alone)
		if alone.res.finished {
			r.checkTargets(ctx, u, alone)
		}
		return
	}
	var checked, open []cargoproj.Package
	for _, p := range u.pkgs {
		if !r.settled(p, alone) {
			open = append(open, p)
			continue
		}
		checked = append(checked, p)
		if f, broken := both.broken[p.ID]; broken && !isConfig(f) {
			r.breaksTogether(ctx, u, p, f)
		}
	}
	r.judge(ctx, u, checked, alone)
	r.judge(ctx, u, open, both)
	r.checkTargets(ctx, u, alone, both)
}

// judge notes the findings of a on changed lines and which of pkgs, packages of u, it did not check.
func (r *run) judge(ctx context.Context, u unit, pkgs []cargoproj.Package, a answer) {
	out, res, outcome, broken, stopped := a.out, a.res, a.outcome, a.broken, a.stopped
	issues, dropped := r.keep(u, res.findings)
	if len(pkgs) == 0 {
		return
	}
	explained := len(broken)+len(res.denied) > 0 // why a package that depends on them was not built
	unexplained := outcome == "failed"
	checked := 0
	var late, buildable []cargoproj.Package
	for _, p := range pkgs {
		f, isBroken := broken[p.ID]
		if !isBroken {
			buildable = append(buildable, p)
		}
		missing, crashed := r.unbuilt(p, res, stopped)
		switch {
		case isBroken && isConfig(f):
			r.skip(ctx, u.meta.Root, cargoproj.Unknown, configError(u, f))
		case isBroken:
			r.leave(ctx, u, p, cargoproj.DoesNotCompile, r.compileError(u, f))
		case outcome == "failed":
		case (out.StdoutTruncated || res.cut || res.unread) && (res.finished || len(missing) == 0):
			r.leave(ctx, u, p, outputUnread, "")
		case len(missing) == 0 || res.success:
			checked++
		// Only stderr says why a build is missing.
		case out.StderrTruncated && res.finished:
			r.leave(ctx, u, p, outputUnread, "")
		case outcome == "timeout":
			late = append(late, p)
		case crashed || !explained:
			unexplained = true
		case res.denied[p.ID]:
			r.leave(ctx, u, p, cargoproj.DeniedLint, r.fileList(missing))
		default:
			r.leave(ctx, u, p, cargoproj.DependencyNotBuilt, "")
		}
	}
	if unexplained {
		reason, detail := cargoproj.Failure(out, a.err, u.meta.Root, u.pkgs[0].Manifest)
		r.skip(ctx, u.meta.Root, reason, detail)
	}
	if len(late) > 0 {
		r.late = append(r.late, r.latePackages(u, late, buildable, lockWait.Match(out.Stderr)))
	}
	if outcome == "checked" && checked == 0 {
		outcome = "failed"
	}
	cargoproj.LogEvent(ctx, hookName, map[string]any{"workspace": u.meta.Root, "outcome": outcome, "packages": len(pkgs), "checked": checked, "code": out.Code,
		"seconds": a.seconds, "issues": issues, "dropped": dropped, "late": len(late)})
}

// keep adds the findings with a place that touches a changed line, told at the first such place,
// and returns how many those are and how many not.
func (r *run) keep(u unit, found []finding) (kept, dropped int) {
	paths := map[string]string{} // the real path, by the name cargo gives the file
	for _, f := range found {
		told := false
		for _, at := range f.Places {
			path, ok := paths[at.File]
			if !ok {
				path = realPath(u.path(at.File))
				paths[at.File] = path
			}
			file, ok := r.changed[path]
			if told = ok && file.lines.Touches(at.First, at.Last); told {
				r.findings = append(r.findings, r.findingItem(file.path, at.First, f))
				break
			}
		}
		if told {
			kept++
		} else {
			dropped++
		}
	}
	return kept, dropped
}

// path is the path of a file as cargo names it: relative to the workspace folder, or as it is.
func (u unit) path(file string) string {
	if !inWorkspace(file) {
		return file
	}
	return filepath.Join(u.meta.Root, filepath.FromSlash(file))
}

// isConfig reports whether the error f is in Clippy's configuration, which stops every target that
// reads it.
func isConfig(f finding) bool {
	at, ok := f.main()
	name := path.Base(at.File)
	return ok && (name == "clippy.toml" || name == ".clippy.toml")
}

func configError(u unit, f finding) string {
	at, _ := f.main()
	return fmt.Sprintf("%s:%d: %s", cargoproj.RelativeTo(u.meta.Root, u.path(at.File)), at.First, f.Text)
}

// loggedErrors is cargo's line for a build script that exited with 0 after a cargo::error=.
const loggedErrors = "error: build script logged errors"

// brokenPackages is, by package id, the compile error of res, and for a package of u whose build
// script failed what cargo's stderr says of it: no message on stdout tells that.
func brokenPackages(u unit, res result, stderr string) map[string]finding {
	broken := map[string]finding{}
	maps.Copy(broken, res.broken)
	for _, p := range u.pkgs {
		if _, ok := broken[p.ID]; ok {
			continue
		}
		own := "" // the script's first error line
		failed, logged := false, false
		for line := range strings.Lines(stderr) {
			line = strings.TrimRight(line, "\r\n")
			if said, ok := strings.CutPrefix(line, "error: "+p.Name+"@"+p.Version+": "); ok && own == "" {
				own = said
			}
			logged = logged || line == loggedErrors
			failed = failed || strings.HasPrefix(line, "error: failed to run custom build command for `"+p.Name+" v") &&
				strings.HasSuffix(line, " ("+filepath.Dir(p.Manifest)+")`")
		}
		if failed || logged && own != "" && !res.compiled(p) {
			text := "failed to run custom build command"
			if own != "" {
				text += ": " + own
			}
			broken[p.ID] = finding{Text: cargoproj.OneLine(text, maxText)}
		}
	}
	return broken
}

// compiled reports whether a target of p other than its build script was built, which cargo does only
// after that script ended well.
func (res result) compiled(p cargoproj.Package) bool {
	return slices.ContainsFunc(p.Targets, func(t cargoproj.Target) bool {
		return !slices.Contains(t.Kinds, "custom-build") &&
			(res.seen[targetKey{p.ID, t.SrcPath, false}] || res.seen[targetKey{p.ID, t.SrcPath, true}])
	})
}

// stoppedLine is what cargo's stderr says of a build that failed: the package and the target, with
// "due to" when the compiler had told its errors and without it when something else ended it.
var stoppedLine = regexp.MustCompile("(?m)^error: could not compile (`[^`\n]+` \\([^)\n]+\\))( due to )?")

// stoppedBuilds is the builds that failed, as cargo names them, and whether the compiler got to
// tell its errors.
func stoppedBuilds(stderr string) map[string]bool {
	out := map[string]bool{}
	for _, m := range stoppedLine.FindAllStringSubmatch(stderr, -1) {
		out[m[1]] = m[2] != ""
	}
	return out
}

// builds is how cargo's stderr names the builds of the target t of the package name that the
// command's flags select: the plain one and the one with the tests; "" for one they do not. Cargo
// leaves out a selected target whose features are not on.
func builds(name string, t cargoproj.Target) (plain, test string) {
	desc, suffix := "lib", " test"
	switch {
	case slices.Contains(t.Kinds, "custom-build"):
		return "", ""
	case slices.Contains(t.Kinds, "bench"): // only with "test", and named without it
		desc, suffix = `bench "`+t.Name+`"`, ""
	case slices.Contains(t.Kinds, "test"):
		desc, suffix = `test "`+t.Name+`"`, ""
	case slices.Contains(t.Kinds, "bin"):
		desc = `bin "` + t.Name + `"`
	case slices.Contains(t.Kinds, "example"):
		desc = `example "` + t.Name + `"`
	}
	if suffix != "" {
		plain = "`" + name + "` (" + desc + ")"
	}
	if t.Test {
		test = "`" + name + "` (" + desc + suffix + ")"
	}
	return plain, test
}

// unbuilt is the root files of the targets of p of which a build neither succeeded nor ended with
// the compiler's errors; crashed is true when one ended without them. A build of a target that
// needs features counts only when it ended so, or, in a run that did not finish, when its root file
// changed: nothing else would tell that file.
func (r *run) unbuilt(p cargoproj.Package, res result, stopped map[string]bool) (missing []string, crashed bool) {
	for _, t := range p.Targets {
		plain, test := builds(p.Name, t)
		open := false
		for _, b := range []struct {
			name string
			test bool
		}{{plain, false}, {test, true}} {
			if b.name == "" || res.seen[targetKey{p.ID, t.SrcPath, b.test}] || stopped[b.name] {
				continue
			}
			if _, ended := stopped[b.name]; ended {
				open, crashed = true, true
			} else if !t.NeedsFeatures || !res.finished && r.isChanged(t.SrcPath) {
				open = true
			}
		}
		if open {
			missing = append(missing, t.SrcPath)
		}
	}
	return missing, crashed
}

// isChanged reports whether the file is one of the commit's, with changed lines.
func (r *run) isChanged(file string) bool {
	_, ok := r.changed[realPath(file)]
	return ok
}

// checkTargets notes the changed files of u that no build of the finished runs read, as far as
// their messages and the metadata tell: the root file of a target that cargo leaves out is
// told, a file that is not below the folder of any target that was built is only logged, since a
// module may lie anywhere.
func (r *run) checkTargets(ctx context.Context, u unit, runs ...answer) {
	leftOut := map[string]bool{} // by real path: a target's root file, false when some target of it is built
	var folders []string         // the folders of the targets that are built
	for _, p := range u.pkgs {
		for _, t := range p.Targets {
			plain, test := builds(p.Name, t)
			file := realPath(t.SrcPath)
			built := slices.ContainsFunc(runs, func(a answer) bool {
				_, plainStopped := a.stopped[plain]
				_, testStopped := a.stopped[test]
				return plainStopped || testStopped || a.res.seen[targetKey{p.ID, t.SrcPath, false}] || a.res.seen[targetKey{p.ID, t.SrcPath, true}]
			})
			switch {
			case built, !t.NeedsFeatures && (plain != "" || test != ""), slices.Contains(t.Kinds, "custom-build"):
				leftOut[file] = false
				folders = append(folders, filepath.Dir(file))
			default:
				if _, known := leftOut[file]; !known {
					leftOut[file] = true
				}
			}
		}
	}
	named := map[string]bool{}
	for _, a := range runs {
		maps.Copy(named, u.named(a.res))
	}
	for _, path := range u.files {
		file := realPath(path)
		if named[file] {
			continue
		}
		if leftOut[file] {
			name := cargoproj.RelativeTo(u.meta.Root, path)
			r.packages[targetNotBuilt] = r.note(ctx, r.packages[targetNotBuilt], u.meta.Root, targetNotBuilt, name, r.fileName(path))
			continue
		}
		if !slices.ContainsFunc(folders, func(dir string) bool { return fileio.Within(dir, file) }) {
			cargoproj.LogEvent(ctx, hookName, map[string]any{"file": path, "outcome": "not_checked", "reason": string(targetNotBuilt), "detail": "below no target that was built"})
		}
	}
}

// named is the real paths of the files that a message of res points into: cargo read them.
func (u unit) named(res result) map[string]bool {
	files := map[string]bool{} // as cargo names them
	for _, f := range slices.AppendSeq(slices.Clone(res.findings), maps.Values(res.broken)) {
		for _, at := range f.Places {
			files[at.File] = true
		}
	}
	out := map[string]bool{}
	for file := range files {
		out[realPath(u.path(file))] = true
	}
	return out
}
