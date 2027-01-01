package checkrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
)

const (
	// lockWait is how long a busy lock is waited for (unit: time.Duration; not measured).
	lockWait = 10 * time.Second
	// putBackWait bounds the writes to the queue that outlive the budget, all of a run together once
	// one of them took it up (unit: time.Duration; ten attempts on the queue's guard, whose holders
	// only read or write one small file).
	putBackWait = 2 * time.Second
	// maxMargin is the time before the end of the budget in which no further round starts; a short
	// budget keeps a sixth of itself (unit: time.Duration; not measured).
	maxMargin = 5 * time.Second
)

// whyBusy is the reason of files that the run of the lock's holder checks.
const whyBusy = "another check of this project was running; what it finds there is told to its agent"

// ownerMark is what owner puts before a path in the queue.
var ownerMark = regexp.MustCompile(`^[0-9a-f]{16} `)

// owner marks a path in the queue as left by the agent of ev: 16 hex digits and a blank; "" for an
// event without a session.
func owner(ev model.Event) string {
	if ev.SessionID == "" {
		return ""
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%q", []string{ev.SessionID, ev.AgentID}))
	return hex.EncodeToString(sum[:8]) + " "
}

// owned is the path of an entry of the queue and the mark of who left it, "" for an entry without one.
func owned(entry string) (path, by string) {
	by = ownerMark.FindString(entry)
	return entry[len(by):], by
}

// Edits is c as the hook of the post_edit and post_shell events: it checks the files that the tool
// call changed, those below the project root, on the lines it changed.
//
// With a Lock, one run at a time checks a unit. A run that finds it busy leaves its files in the
// unit's queue, and the run that holds it checks those too before it ends, by what differs from HEAD.
// What it finds in a file that another agent left there is told as such and blocks nobody.
func (c Check) Edits() model.Handler {
	return func(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
		if ev.Kind != model.PostEdit && ev.Kind != model.PostShell {
			return model.Decision{}, nil
		}
		r := c.newRun(ev, env)
		r.edits, r.others = map[string]model.EditedFile{}, map[string]string{}
		files := r.edited(ctx)
		if len(files) == 0 {
			return model.Decision{}, nil
		}
		bounded, cancel := r.start(ctx)
		defer cancel()
		r.add(bounded, ev.Root, files)
		if env.Explain.Enabled() {
			r.explainUnits(bounded)
			return model.Decision{}, nil
		}
		var pb projlock.PutBack // one bound for the whole run
		for _, u := range r.units {
			r.serve(bounded, u, &pb)
		}
		return r.tell(ctx), nil
	}
}

// edited is the files of the event that the check wants, each once with the new texts of all its
// edits.
func (r *run) edited(ctx context.Context) (files []string) {
	for _, e := range r.ev.Edits {
		why := ""
		switch {
		case !r.wants(e.Path):
			r.explain("file: %s: skipped, not a %s", r.job.Name(e.Path), r.Kind)
			continue
		case r.ev.Root != "" && !project.Inside(r.ev.Root, e.Path):
			why = "outside the project root"
		case !fileio.IsFile(e.Path):
			why = "not there"
		}
		if why != "" {
			r.explain("file: %s: skipped, %s", r.job.Name(e.Path), why)
			r.log(ctx, map[string]any{"file": e.Path, "outcome": "skipped", "reason": why})
			continue
		}
		real := fileio.Real(e.Path)
		if known, again := r.edits[real]; again {
			known.ByDiff = known.ByDiff || e.ByDiff
			known.NewTexts = slices.Concat(known.NewTexts, e.NewTexts)
			r.edits[real] = known
			continue
		}
		r.edits[real] = e
		files = append(files, e.Path)
	}
	return files
}

// wants reports whether the file at path has one of the suffixes of the check.
func (r *run) wants(path string) bool {
	return slices.ContainsFunc(r.Suffixes, func(s string) bool { return strings.HasSuffix(filepath.Base(path), s) })
}

// serve checks the files of the unit u, and with a Lock what waits in its queue.
func (r *run) serve(ctx context.Context, u Unit, pb *projlock.PutBack) {
	lock, queue := "", ""
	if r.Lock != nil {
		if lock, queue = r.Lock(r.env.DataDir, u.Root); lock == "" {
			r.log(ctx, map[string]any{"unit": u.Root, "outcome": "unlocked", "reason": "no folder for the lock"})
		}
	}
	if lock == "" {
		late, _ := r.round(ctx, u, u.Files)
		r.gaps = append(r.gaps, r.job.lateFiles(late)...)
		return
	}
	release, ok := r.take(ctx, u, lock, queue, pb)
	if !ok {
		return
	}
	defer release()
	batch := u.Files
	var waiting []string // for the next run: files of the queue that this one did not come to
	why := "time"
	for {
		batch = append(slices.Clone(batch), r.drain(ctx, u, queue, batch)...)
		if len(batch) == 0 {
			break
		}
		late, unable := r.round(ctx, u, batch)
		if unable {
			why, late = "the tool cannot run", slices.DeleteFunc(slices.Clone(batch), func(f string) bool {
				return slices.Contains(u.Files, f) && !slices.Contains(late, f)
			})
		}
		for _, f := range late {
			if slices.Contains(u.Files, f) {
				r.gaps = append(r.gaps, r.job.lateFiles([]string{f})...)
			} else if !slices.Contains(waiting, f) {
				waiting = append(waiting, f)
			}
		}
		if unable || ctx.Err() != nil || r.end.Sub(r.job.Now()) < min(maxMargin, r.budget/6) {
			break
		}
		batch = nil
	}
	r.enqueue(ctx, u, queue, waiting, why, pb)
}

// take takes the lock of the unit u. When it stays busy, the files of u wait in the queue for the run
// that holds it. ok is false when this run does not check them.
func (r *run) take(ctx context.Context, u Unit, lock, queue string, pb *projlock.PutBack) (release func(), ok bool) {
	unusable := func(err error) (func(), bool) {
		r.logError(ctx, "lock", err, map[string]any{"unit": u.Root})
		r.unchecked(u, "lock unusable", u.Files)
		return nil, false
	}
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		return unusable(err)
	}
	wait := lockWait
	if r.LockWait > 0 {
		wait = r.LockWait
	}
	waiting, cancel := context.WithTimeout(ctx, max(0, min(wait, r.end.Sub(r.job.Now()))))
	defer cancel()
	release, got, err := projlock.Acquire(waiting, lock)
	if err != nil {
		return unusable(err)
	}
	if got {
		return release, true
	}
	if !r.enqueue(ctx, u, queue, u.Files, "lock busy", pb) || ctx.Err() != nil {
		return nil, false
	}
	// The holder may have looked into the queue for the last time before the files were in it.
	once, cancelOnce := context.WithTimeout(ctx, 0) // one attempt, no wait
	defer cancelOnce()
	release, got, err = projlock.Acquire(once, lock)
	if err != nil || !got {
		// Each file on its own: silence about the second one would read as clean.
		for _, f := range u.Files {
			r.gaps = append(r.gaps, r.job.Once(f, whyBusy, r.job.Name(f)))
		}
		return nil, false
	}
	return release, true
}

// enqueue leaves files in the queue of the unit u for the next run, for the reason why in the log;
// what cannot be left there is told as not checked, and ok is false. It works after the budget too.
func (r *run) enqueue(ctx context.Context, u Unit, queue string, files []string, why string, pb *projlock.PutBack) (ok bool) {
	if len(files) == 0 {
		return true
	}
	var failed []string
	err := pb.Run(ctx, putBackWait, func(qctx context.Context) error {
		var errs []error
		for _, f := range files {
			by, left := r.others[fileio.Real(f)]
			if !left {
				by = owner(r.ev)
			}
			if err := projlock.Enqueue(qctx, queue, by+f); err != nil {
				failed, errs = append(failed, f), append(errs, err)
			}
		}
		return errors.Join(errs...)
	})
	if errors.Is(err, projlock.ErrPutBackSkipped) {
		failed = files
	}
	if n := len(files) - len(failed); n > 0 {
		r.log(ctx, map[string]any{"unit": u.Root, "outcome": "queued", "reason": why, "files": n})
	}
	if err == nil {
		return true
	}
	r.logError(ctx, "queue", err, map[string]any{"unit": u.Root, "files": len(failed)})
	r.unchecked(u, "queue not writable", failed)
	return false
}

// drain empties the queue of the unit u and returns its files that belong to u, without those of
// known. Each of its files, also one of known, is judged by what differs from HEAD, since another run
// left it there. A queue that cannot be read counts as empty and keeps its files.
func (r *run) drain(ctx context.Context, u Unit, queue string, known []string) (files []string) {
	if ctx.Err() != nil {
		return nil
	}
	queued, err := projlock.Drain(ctx, queue)
	if err != nil {
		r.logError(ctx, "drain", err, map[string]any{"unit": u.Root})
	}
	for _, entry := range queued {
		path, by := owned(entry)
		if rel, ok := project.Rel(u.Root, path); ok { // left there under another name of the folder
			path = filepath.Join(u.Root, filepath.FromSlash(rel))
		}
		real := fileio.Real(path)
		e, edited := r.edits[real]
		switch {
		case by == owner(r.ev) || edited || slices.Contains(known, path):
			delete(r.others, real)
		case !slices.Contains(files, path):
			r.others[real] = by
		}
		if edited {
			e.ByDiff = true
			r.edits[real] = e
		}
		if slices.Contains(known, path) || slices.Contains(files, path) || !r.wants(path) || !fileio.IsFile(path) {
			continue
		}
		mine := slices.ContainsFunc(r.Group(ctx, r.job, u.Top, []string{path}).Units, func(other Unit) bool { return other.Root == u.Root })
		if !mine {
			continue
		}
		files = append(files, path)
		if r.files[real] == (changed{}) {
			r.files[real] = changed{top: r.gitFolder(u.Root, path), path: path}
		}
	}
	return files
}

// round runs the tool on those of files, in the unit u, that have changed lines, and returns the ones
// there was no time for; unable is that of the Outcome. What it finds or cannot check replaces what
// an earlier round of the run said there.
func (r *run) round(ctx context.Context, u Unit, files []string) (late []string, unable bool) {
	r.lookup.Forget() // a file may have moved since the last round or unit
	for _, f := range files {
		delete(r.looked, fileio.Real(f))
	}
	u.Files = files
	u.Files = r.changed(ctx, u)
	for _, f := range files {
		switch _, err := r.lines(ctx, fileio.Real(f)); {
		case errors.Is(err, changes.ErrTimeout):
			late = append(late, f)
		case err == nil && !slices.Contains(u.Files, f):
			r.found = slices.DeleteFunc(r.found, func(old found) bool { return old.key.File == f })
			r.gaps = slices.DeleteFunc(r.gaps, func(old Gap) bool { return old.Key.File == fileio.Real(f) })
		}
	}
	if len(u.Files) == 0 {
		return late, false
	}
	if ctx.Err() != nil {
		r.log(ctx, map[string]any{"unit": u.Root, "outcome": "timeout", "step": "start", "files": len(u.Files)})
		return append(late, u.Files...), false
	}
	outcomes := r.Run(ctx, r.job, []Unit{u})
	r.graceForLookups()
	var o Outcome
	if len(outcomes) > 0 {
		o = outcomes[0]
	}
	for _, s := range o.Scopes {
		if s.Answered {
			r.found = slices.DeleteFunc(r.found, func(old found) bool { return old.scope == s.Path })
			r.gaps = slices.DeleteFunc(r.gaps, func(old Gap) bool { return old.Key.File == fileio.Real(s.Path) })
		}
	}
	r.judge(context.WithoutCancel(ctx), u, o)
	return append(late, o.Late...), o.Unable
}

// changed is the files of the unit u with changed lines. One whose lines cannot be read is told as not
// checked, one whose lookup ran out of time is the caller's to tell.
func (r *run) changed(ctx context.Context, u Unit) (files []string) {
	for _, f := range u.Files {
		lines, err := r.lines(ctx, fileio.Real(f))
		switch {
		case errors.Is(err, changes.ErrTimeout):
			r.log(ctx, map[string]any{"file": f, "outcome": "timeout", "step": "changed lines"})
		case err != nil:
			r.notLookedUp(ctx, f, err)
		case !lines.All && len(lines.Set) == 0:
			r.log(ctx, map[string]any{"file": f, "outcome": "skipped", "reason": "no changed lines"})
		default:
			files = append(files, f)
		}
	}
	return files
}

// unchecked notes that files of the unit u were not checked for reason, told once per unit.
func (r *run) unchecked(u Unit, reason string, files []string) {
	for _, f := range files {
		r.gaps = append(r.gaps, r.job.Once(u.Root, reason, r.job.Name(f)))
	}
}

// lateFiles is the gaps of files that there was no time for.
func (j Job) lateFiles(files []string) []Gap {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = j.Name(f)
	}
	return j.Late(names...)
}
