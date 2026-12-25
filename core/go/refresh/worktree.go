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

// worktree is the temporary worktree of one refresh.
type worktree struct {
	top string // the Git top of the user's worktree
	tmp string // the folder this refresh made for itself
	dir string // the worktree, in tmp
}

// addWorktree registers a worktree at commit, detached and still empty, in a new folder below
// tempDir ("": the system's). A cancel does not interrupt Git here, since a killed one leaves a
// half-made entry behind; the call copies no file, so it is short.
func addWorktree(ctx context.Context, top, commit, tempDir string) (worktree, error) {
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
	if _, err := git(context.WithoutCancel(ctx), top, "worktree", "add", "--detach", "--no-checkout", w.dir, commit); err != nil {
		return worktree{}, errors.Join(fmt.Errorf("add a temporary worktree: %w", err), removeAll(tmp))
	}
	return w, nil
}

// checkOut fills the worktree with its commit.
func (w worktree) checkOut(ctx context.Context) error {
	if _, err := git(ctx, w.dir, "reset", "--quiet", "--hard"); err != nil {
		return fmt.Errorf("fill the temporary worktree: %w", err)
	}
	return nil
}

// remove deletes the worktree and its folder, also after a cancel. Git only drops its entry: it
// would give up at the first file another process holds open. The entry is found by path, for which
// the parent folder must still be there.
func (w worktree) remove(ctx context.Context) error {
	dirErr := removeAll(w.dir)
	_, gitErr := git(context.WithoutCancel(ctx), w.top, "worktree", "remove", w.dir)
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

// requireFolder refuses a rel (from the Git top; "" is the top) that is not a folder of the commit.
// Git's own tree is asked, not the disk, so a committed link never leads out of the worktree.
func (w worktree) requireFolder(ctx context.Context, rel string) error {
	if rel == "" {
		return nil
	}
	out, err := git(ctx, w.dir, "ls-tree", "HEAD", "--", rel)
	if err != nil {
		return fmt.Errorf("find the project's folder in HEAD: %w", err)
	}
	if !strings.HasPrefix(out, "040000 ") { // the mode of a folder; a submodule has another
		return &Refused{Reason: fmt.Sprintf("the folder %q is not in HEAD", rel), Steps: []string{
			"commit the folder with its agent-buenzli pin", "run `buenzli refresh` again",
		}}
	}
	return nil
}

// commit commits paths (relative to root, a folder of the worktree) and returns the commit. Paths
// that Git ignores are a *Refused.
func (w worktree) commit(ctx context.Context, root string, paths []string, message string) (string, error) {
	if len(paths) == 0 {
		return "", errors.New("commit the new rules: the move wrote no file") // `git add` without a path takes all
	}
	ignored, err := git(ctx, root, append([]string{"ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--"}, paths...)...)
	if err != nil {
		return "", fmt.Errorf("look for ignored files: %w", err)
	}
	if first, _, found := strings.Cut(ignored, "\x00"); found {
		return "", &Refused{Reason: fmt.Sprintf("Git ignores generated files (%q), so they cannot be committed", first), Steps: []string{
			fetchrules.UnignoreAdvice, "commit .gitignore", "run `buenzli refresh` again",
		}}
	}
	if _, err := git(ctx, root, append([]string{"add", "--all", "--"}, paths...)...); err != nil {
		return "", fmt.Errorf("commit the new rules: %w", err)
	}
	if _, err := git(ctx, root, "commit", "--quiet", "-m", message); err != nil {
		return "", fmt.Errorf("commit the new rules: %w", err)
	}
	out, err := git(ctx, root, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("commit the new rules: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// changed returns the files that commit changes, from the Git top.
func (w worktree) changed(ctx context.Context, commit string) ([]string, error) {
	out, err := git(ctx, w.dir, "diff-tree", "-r", "-z", "--no-commit-id", "--name-only", commit)
	if err != nil {
		return nil, fmt.Errorf("list the changed files: %w", err)
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}
