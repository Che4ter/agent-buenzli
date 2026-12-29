package vetchanged

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
)

// statePaths are the lock and queue files of the module at mod: in the plugin data folder, else
// the user cache folder; "" when there is neither.
func (h hook) statePaths(dataDir, mod string) (lock, queue string) {
	dir := ""
	switch {
	case dataDir != "":
		dir = filepath.Join(dataDir, "go-vet")
	default:
		cache := os.UserCacheDir
		if h.cacheDir != nil {
			cache = h.cacheDir
		}
		if c, err := cache(); err == nil && c != "" {
			dir = filepath.Join(c, "buenzli", "go-vet")
		}
	}
	if dir == "" {
		return "", ""
	}
	sum := sha256.Sum256([]byte(gonotice.Resolve(mod))) // one lock however an agent reached the module
	name := hex.EncodeToString(sum[:])[:16]
	return filepath.Join(dir, name+".lock"), filepath.Join(dir, name+".queue")
}

// lock takes the module's lock and returns its queue file ("" without a state folder: then there
// is no lock and every run checks, logged). release is nil when the run must stop: the lock stayed
// busy or the deadline ended the wait (both queue files for the next run), or a lock file that
// cannot be made. cause is why the files are then checked by no run, "" when they are queued.
func (h hook) lock(ctx context.Context, pb *projlock.PutBack, dataDir, mod string, files []string) (release func(), queue string, cause gonotice.Cause) {
	lockPath, queuePath := h.statePaths(dataDir, mod)
	if lockPath == "" {
		logEvent(ctx, map[string]any{"module": mod, "outcome": "unlocked", "reason": "no data or cache folder"})
		return func() {}, "", ""
	}
	fail := func(step string, err error) (func(), string, gonotice.Cause) {
		logEvent(ctx, map[string]any{"module": mod, "outcome": "error", "step": step, "error": string(errkind.Of(err))})
		return nil, "", gonotice.VetLockUnusable
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return fail("lock folder", err)
	}
	wait := lockWait
	if h.wait > 0 {
		wait = h.wait
	}
	if dl, has := ctx.Deadline(); has {
		wait = min(wait, dl.Sub(h.now()))
	}
	lctx, cancel := context.WithTimeout(ctx, max(0, wait))
	defer cancel()
	release, got, err := projlock.Acquire(lctx, lockPath)
	switch {
	case err != nil:
		return fail("lock", err)
	case !got:
		if !enqueue(ctx, pb, mod, queuePath, files) {
			if ctx.Err() != nil {
				return nil, "", gonotice.VetTimeout
			}
			return nil, "", gonotice.VetQueueFailed
		}
		if ctx.Err() != nil {
			logEvent(ctx, map[string]any{"module": mod, "outcome": "timeout", "step": "lock", "files": len(files)})
		} else {
			logEvent(ctx, map[string]any{"module": mod, "outcome": "skipped", "reason": "lock busy, files queued", "files": len(files)})
		}
		return nil, "", ""
	}
	return release, queuePath, ""
}

// enqueue adds files to the module's queue for the next run; false when that failed (logged, a
// skipped put-back as a timeout). It runs after the run's deadline too (files the deadline left
// unchecked), so the queue write goes through pb, the run's one put-back bound: it ignores ctx's
// end and waits at most putBackWait for the queue's guard, and once a put-back of the run has
// timed out, later ones are skipped.
func enqueue(ctx context.Context, pb *projlock.PutBack, mod, queuePath string, files []string) bool {
	err := pb.Run(ctx, putBackWait, func(qctx context.Context) error {
		for _, f := range files {
			if err := projlock.Enqueue(qctx, queuePath, f); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		logEvent(ctx, map[string]any{"module": mod, "outcome": "error", "step": "queue", "error": string(errkind.Of(err))})
		return false
	}
	return true
}

// drain empties the module's queue and returns its files that still belong to the module mod of the
// project root top, each once and spelled below mod; a queue that cannot be read is logged and counts
// as empty.
func drain(ctx context.Context, top, mod, queuePath string) []string {
	if queuePath == "" {
		return nil
	}
	queued, err := projlock.Drain(ctx, queuePath)
	if err != nil {
		logEvent(ctx, map[string]any{"module": mod, "outcome": "error", "step": "drain", "error": string(errkind.Of(err))})
	}
	var out []string
	for _, q := range queued {
		if rel, ok := project.Rel(mod, q); ok { // queued under another spelling of the folder
			q = filepath.Join(mod, filepath.FromSlash(rel))
		}
		if m, why := classify(top, q); why == "" && m == mod && !slices.Contains(out, q) {
			out = append(out, q)
		}
	}
	return out
}
