package refresh

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
)

// removeWait bounds how long the removal of the temporary worktree is tried again (as Go's testing
// package does for its temp folders: 2 s, src/testing/testing.go, removeAll).
const removeWait = 2 * time.Second

// worktreeTries bounds how often a `git worktree` call that failed is made. Two at the same moment in
// one repository can disturb each other: the removal of the last worktree deletes .git/worktrees, in
// which an add is about to make its entry, and a removal reads the half-made entry of an add. Two
// loops of add and remove side by side met it in 11 of 7274 rounds (Git 2.98.0), so a third failure
// in a row has another reason.
const worktreeTries = 3

// worktree is the temporary worktree of one refresh.
type worktree struct {
	top repository // the user's worktree
	tmp string     // the folder this refresh made for itself
	dir string     // the worktree, in tmp
	in  repository // the worktree; the zero value before open
}

// addWorktree registers a worktree at commit, detached and still empty, in a new folder below
// tempDir ("": the system's). A cancel does not interrupt Git here, since a killed one leaves a
// half-made entry behind; the call copies no file, so it is short.
func addWorktree(ctx context.Context, top repository, commit, tempDir string) (worktree, error) {
	if tempDir == "" {
		tempDir = os.TempDir()
	}
	tempDir, err := filepath.Abs(tempDir) // Git runs in another folder
	if err != nil {
		return worktree{}, fmt.Errorf("find the temp folder: %w", err)
	}
	tmp, err := os.MkdirTemp(tempDir, "buenzli-refresh-")
	if err != nil {
		return worktree{}, fmt.Errorf("make a temp folder: %w", err)
	}
	w := worktree{top: top, tmp: tmp, dir: filepath.Join(tmp, "wt")}
	if err := w.register(ctx, "add", "--detach", "--no-checkout", w.dir, commit); err != nil {
		return worktree{}, errors.Join(fmt.Errorf("add a temporary worktree: %w", err), removeAll(tmp))
	}
	return w, nil
}

// register is `git worktree <args>`, which adds or removes the entry of w, and is made again when it
// fails (worktreeTries), but not after a timeout. At that moment w.dir holds nothing of use: an add
// has not finished, or remove has emptied it.
func (w worktree) register(ctx context.Context, args ...string) error {
	ctx = context.WithoutCancel(ctx)
	for try := 1; ; try++ {
		_, err := w.top.git(ctx, append([]string{"worktree"}, args...)...)
		if err == nil || try == worktreeTries || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		if rerr := removeAll(w.dir); rerr != nil {
			return errors.Join(err, rerr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// open asks the worktree for its hooks: before the first call in it, and again once the project's
// tools ran there.
func (w *worktree) open(ctx context.Context) error {
	in, err := openRepository(ctx, w.dir)
	if err != nil {
		return err
	}
	w.in = in
	return nil
}

// checkOut fills the worktree with its commit.
func (w worktree) checkOut(ctx context.Context) error {
	if _, err := w.in.git(ctx, "reset", "--quiet", "--hard"); err != nil {
		return fmt.Errorf("fill the temporary worktree: %w", err)
	}
	return nil
}

// remove deletes the worktree and its folder, also after a cancel. Git only drops its entry: it
// would give up at the first file another process holds open. The entry is found by path, for which
// the parent folder must still be there.
func (w worktree) remove(ctx context.Context) error {
	dirErr := removeAll(w.dir)
	gitErr := w.register(ctx, "remove", w.dir)
	if err := errors.Join(dirErr, gitErr, removeAll(w.tmp)); err != nil {
		return fmt.Errorf("remove the temporary worktree %s: %w", w.dir, err)
	}
	return nil
}

// removeAll removes dir and tries again for a while when that fails: on Windows a file that a
// virus scanner or an ending process holds open cannot be removed.
func removeAll(dir string) error {
	for deadline := time.Now().Add(removeWait); ; time.Sleep(20 * time.Millisecond) {
		if err := os.RemoveAll(dir); err == nil || time.Now().After(deadline) {
			return err
		}
	}
}

// commit commits paths (relative to root, a folder of the worktree) and returns the commit. Paths
// that Git ignores are a *Refused.
func (w worktree) commit(ctx context.Context, root string, paths []string, message string) (string, error) {
	if len(paths) == 0 {
		return "", errors.New("commit the new rules: the move wrote no file") // `git add` without a path takes all
	}
	in := w.in.at(root)
	ignored, err := in.git(ctx, append([]string{"ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--"}, paths...)...)
	if err != nil {
		return "", fmt.Errorf("look for ignored files: %w", err)
	}
	if first, _, found := strings.Cut(ignored, "\x00"); found {
		return "", &Refused{Reason: fmt.Sprintf("Git ignores generated files (%q), so they cannot be committed", first), Steps: []string{
			fetchrules.UnignoreAdvice, "commit .gitignore", "run `buenzli refresh` again",
		}}
	}
	if _, err := in.git(ctx, append([]string{"add", "--all", "--"}, paths...)...); err != nil {
		return "", fmt.Errorf("commit the new rules: %w", err)
	}
	if _, err := in.git(ctx, "commit", "--quiet", "-m", message); err != nil {
		return "", fmt.Errorf("commit the new rules: %w", err)
	}
	out, err := gitWhere(ctx, root, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("commit the new rules: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// changed returns the files that commit changes, from the Git top.
func (w worktree) changed(ctx context.Context, commit string) ([]string, error) {
	out, err := w.in.git(ctx, "diff-tree", "-r", "-z", "--no-commit-id", "--name-only", commit)
	if err != nil {
		return nil, fmt.Errorf("list the changed files: %w", err)
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}
