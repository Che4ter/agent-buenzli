package credochanged

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
)

// statePaths are the lock and the pending queue of the Mix project at root (on Windows the lock is
// a file created and removed per run, at the same path).
func statePaths(root string) (lock, queue string) {
	build := filepath.Join(root, "_build")
	return filepath.Join(build, ".credo-hook.lock"), filepath.Join(build, ".credo-hook.pending")
}

// lock takes the project's lock for the file at path, waiting at most until stop (and lockWait).
// ok is false when the run of this file ends here: the lock stayed busy or ctx ended the wait (the
// file is queued for the lock holder through pb, the call's one put-back bound, logged as queued
// or timeout), or the queue could not be written (logged). self is true when the file was queued
// and the lock was then free after all: the queue holds the file, which this run checks itself.
// err is a _build folder or lock file that cannot be made or opened.
func (h hook) lock(ctx context.Context, pb *projlock.PutBack, root, rel, path string, stop, t0 time.Time) (release func(), self, ok bool, err error) {
	lockPath, queue := statePaths(root)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o777); err != nil {
		return nil, false, false, err
	}
	lctx, cancel := context.WithTimeout(ctx, min(lockWait, stop.Sub(h.now())))
	defer cancel()
	release, got, err := projlock.Acquire(lctx, lockPath)
	if err != nil || got {
		return release, false, got, err
	}
	put := func(qctx context.Context) error { return projlock.Enqueue(qctx, queue, path) }
	if err := pb.Run(ctx, putBackWait, put); err != nil { // ctx may have ended the wait
		logEvent(ctx, map[string]any{"file": rel, "outcome": "error", "step": "queue", "error": string(errkind.Of(err))})
		return nil, false, false, nil
	}
	if ctx.Err() != nil { // cancelled while waiting: the timeout branch of a Credo run (no runner chosen yet)
		logEvent(ctx, map[string]any{"file": rel, "outcome": "timeout", "seconds": h.seconds(t0)})
		return nil, false, false, nil
	}
	// the holder may have drained for the last time and released between the wait and the enqueue
	once, cancelOnce := context.WithTimeout(ctx, 0) // one attempt, no wait
	defer cancelOnce()
	if release, got, err := projlock.Acquire(once, lockPath); err == nil && got {
		return release, true, true, nil
	}
	logEvent(ctx, map[string]any{"file": rel, "outcome": "queued", "reason": "lock busy"})
	return nil, false, false, nil
}

// drainQueue checks the files queued for the project p.root while this run holds its lock: it
// drains the queue and checks each file on its lines changed since HEAD, then drains again, until
// the queue is empty or less than a second is left before p.stop. A file named in skip (checked by
// this call anyway), of another Mix root or no .ex or .exs file is dropped. Drained files that the
// deadline or a cancel leaves unchecked are queued again. err is as checkFile's; the files not yet
// checked are queued again first.
func (h hook) drainQueue(ctx context.Context, p projectRun, skip []string) ([]fileResult, error) {
	root, stop := p.root, p.stop
	_, queue := statePaths(root)
	var out []fileResult
	var failed []string // drained files whose change lookup failed: queued again when the drain ends
	defer func() { requeue(ctx, p.putBack, root, queue, failed, "change lookup failed") }()
	for stop.Sub(h.now()) >= time.Second && ctx.Err() == nil {
		paths := drain(ctx, root, queue, append(slices.Clone(skip), failed...))
		if len(paths) == 0 {
			return out, nil
		}
		for i, path := range paths {
			if stop.Sub(h.now()) < time.Second || ctx.Err() != nil {
				requeue(ctx, p.putBack, root, queue, paths[i:], budgetReason)
				return out, nil
			}
			res, retry, err := h.checkQueued(ctx, p, path)
			if err != nil {
				requeue(ctx, p.putBack, root, queue, paths[i+1:], budgetReason)
				return out, err
			}
			if retry {
				failed = append(failed, path)
			}
			if res != nil {
				out = append(out, *res)
			}
		}
	}
	return out, nil
}

// checkQueued checks one drained file on its lines changed since HEAD; a file that has less than
// a second of Credo budget left once its lines are known is queued again. retry reports
// that the change lookup failed: the caller queues the file again (a file with no changed lines
// is dropped).
func (h hook) checkQueued(ctx context.Context, p projectRun, path string) (res *fileResult, retry bool, err error) {
	t0 := h.now()
	edited := model.EditedFile{Path: path, ByDiff: true}
	rel := relTo(p.root, path)
	lines, all, status := h.changedLines(ctx, p.root, rel, edited, p.stop)
	switch status {
	case lookupFailed:
		return nil, true, nil
	case lookupNoChange:
		return nil, false, nil
	}
	budget := h.runBudget(p.budget, p.stop)
	if budget < time.Second { // the lookup used the time left: the file waits for the next run
		_, queue := statePaths(p.root)
		requeue(ctx, p.putBack, p.root, queue, []string{path}, budgetReason)
		return nil, false, nil
	}
	res, err = h.run(ctx, p, fileRun{rel: rel, path: path, lines: lines, all: all, t0: t0}, budget)
	return res, false, err
}

// drain empties the queue and returns its files that this run checks, each once; a queue that
// cannot be read is logged and counts as empty.
func drain(ctx context.Context, root, queue string, skip []string) []string {
	paths, err := projlock.Drain(ctx, queue)
	if err != nil {
		logEvent(ctx, map[string]any{"outcome": "error", "step": "drain", "error": string(errkind.Of(err))})
	}
	var out []string
	for _, p := range paths {
		if s := pySuffix(p); (s == ".ex" || s == ".exs") && !slices.Contains(skip, p) && findRoot(p) == root {
			out = append(out, p)
		}
	}
	return out
}

// budgetReason is the log reason of a file queued again for want of time.
const budgetReason = "hook time budget"

// requeue puts drained files the run could not check back into the queue, each logged as queued
// with reason, or as a queue error (a put-back skipped by pb as a timeout). It runs after the
// deadline or a cancel too, so the queue write goes through pb, the run's one put-back bound.
func requeue(ctx context.Context, pb *projlock.PutBack, root, queue string, paths []string, reason string) {
	if len(paths) == 0 {
		return
	}
	queueError := func(p string, err error) {
		logEvent(ctx, map[string]any{"file": relTo(root, p), "outcome": "error", "step": "queue", "error": string(errkind.Of(err))})
	}
	err := pb.Run(ctx, putBackWait, func(qctx context.Context) error {
		var errs []error
		for _, p := range paths {
			if err := projlock.Enqueue(qctx, queue, p); err != nil {
				queueError(p, err)
				errs = append(errs, err)
				continue
			}
			logEvent(ctx, map[string]any{"file": relTo(root, p), "outcome": "queued", "reason": reason})
		}
		return errors.Join(errs...)
	})
	if errors.Is(err, projlock.ErrPutBackSkipped) {
		for _, p := range paths {
			queueError(p, err)
		}
	}
}

// keyOf is the reported-set key of an issue of the file at path.
func keyOf(path string, i credoIssue) reported.Key {
	line, _ := lineOf(i) // an issue without a line number counts as line 0
	return reported.Key{File: path, Line: line, Message: string(i.Check) + " " + string(i.Message)}
}

// fresh is the issues of the file at path that the session was not told before, in their order (an
// issue Credo lists twice in this run stays twice, as without a set). It records nothing.
func fresh(ctx context.Context, set *reported.Set, path string, issues []credoIssue) []credoIssue {
	if len(issues) == 0 {
		return nil
	}
	keys := make([]reported.Key, len(issues))
	for n, i := range issues {
		keys[n] = keyOf(path, i)
	}
	newKeys := set.Unseen(ctx, keys)
	var out []credoIssue
	for n, i := range issues {
		if slices.Contains(newKeys, keys[n]) {
			out = append(out, i)
		}
	}
	return out
}

// relTo is path relative to root, or path when it has none.
func relTo(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return rel
}
