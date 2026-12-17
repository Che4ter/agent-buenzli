// Package projlock is the per-project lock and the pending queue of the hooks that run a slow
// tool on a project (the Credo hook): one run at a time per project root, and the files edited
// while a run is busy wait in a queue file for the next run.
//
// The lock is flock on Unix and an exclusively created file on Windows (the standard library has
// no LockFileEx); a Windows lock file older than StaleAfter, left by a hook that was killed, is
// taken over (decide.go).
package projlock

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	// StaleAfter is the age past which a Windows lock file counts as left behind by a killed hook:
	// the Credo hook's whole deadline, so no live holder is older.
	StaleAfter = 75 * time.Second

	// pause is the wait between two attempts on a busy lock.
	pause = 200 * time.Millisecond
	// guardWait is how long Enqueue and Drain wait for the queue's own guard. Its holders only read
	// and write one small file.
	guardWait = 5 * time.Second
)

// ErrGuardBusy is returned by Enqueue and Drain when the queue's guard stayed busy for guardWait
// while their ctx was still live.
var ErrGuardBusy = errors.New("queue guard busy")

// Acquire takes the lock at lockPath, waiting for a busy one until ctx is done: one attempt is
// always made, then one every 200 ms. Callers bound the wait with context.WithTimeout. got is
// false when ctx ended before the lock was free (the caller's own ctx.Err tells a busy lock from a
// cancel); err is a lock file that cannot be opened. The caller calls release once, when got.
func Acquire(ctx context.Context, lockPath string) (release func(), got bool, err error) {
	tick := time.NewTicker(pause) // lock polling inside one hook run, not a LiveView-style poll
	defer tick.Stop()
	for {
		release, got, err := tryLock(lockPath)
		if err != nil || got {
			return release, got, err
		}
		select {
		case <-ctx.Done():
			return nil, false, nil
		case <-tick.C:
		}
	}
}

// Enqueue appends file (an absolute path, no line break in it) to the queue file, one path per
// line, under the queue's own short guard. The guard wait ends when ctx is done (ctx.Err is
// returned) or after guardWait (ErrGuardBusy).
func Enqueue(ctx context.Context, queuePath, file string) (err error) {
	if file == "" || strings.ContainsAny(file, "\r\n") {
		return fmt.Errorf("enqueue %q: not a one-line path", file)
	}
	release, err := guard(ctx, queuePath)
	if err != nil {
		return err
	}
	defer release()
	f, err := os.OpenFile(queuePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	_, err = f.WriteString(file + "\n")
	return err
}

// Drain returns the queued paths, duplicates removed and the order of first appearance kept, and
// empties the queue. A missing queue is empty, not an error. The guard wait ends when ctx is done
// (ctx.Err is returned) or after guardWait (ErrGuardBusy).
func Drain(ctx context.Context, queuePath string) ([]string, error) {
	release, err := guard(ctx, queuePath)
	if err != nil {
		return nil, err
	}
	defer release()
	f, err := os.OpenFile(queuePath, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read side; the truncate below carries the error
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if line := sc.Text(); line != "" && !slices.Contains(out, line) {
			out = append(out, line)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if err := f.Truncate(0); err != nil {
		return nil, err
	}
	return out, nil
}

// GuardPath is the lock file next to the queue file at queuePath that Enqueue and Drain hold while
// they read or write it.
func GuardPath(queuePath string) string { return queuePath + ".guard" }

// guard takes the short lock next to the queue file, waiting at most guardWait and never past ctx.
func guard(ctx context.Context, queuePath string) (release func(), err error) {
	gctx, cancel := context.WithTimeout(ctx, guardWait)
	defer cancel()
	release, got, err := Acquire(gctx, GuardPath(queuePath))
	switch {
	case err != nil:
		return nil, err
	case got:
		return release, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	}
	return nil, ErrGuardBusy
}
