// Package project resolves the project root of an event (one resolver for every event of both
// harnesses) and tells whether two paths name one folder and whether a worktree is a linked one.
package project

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/userdirs"
)

// SameDir returns a test for "dir is the same folder as path" (os.SameFile), whatever the
// spelling of either: a symlink, a Windows 8.3 short name or another letter case. path is stat'ed
// once here (os.Stat, links followed), each dir once per call. When path is "" or cannot be
// stat'ed, the test is always false; a dir that cannot be stat'ed is not the same folder (rule
// INPUT-01: the caller's walk goes on). The returned func holds only immutable state and is safe
// for concurrent use.
func SameDir(path string) func(dir string) bool {
	if path == "" {
		return func(string) bool { return false }
	}
	want, err := os.Stat(path)
	if err != nil {
		return func(string) bool { return false }
	}
	return func(dir string) bool {
		if dir == "" {
			return false
		}
		got, err := os.Stat(dir)
		return err == nil && os.SameFile(want, got)
	}
}

// Ancestors yields start and the folders above it, up to and including top. Without Git (top "")
// it stops below the home folder and before the file-system root. top and the home folder are
// matched as the same folder (os.SameFile), whatever their spelling.
func Ancestors(start, top string) iter.Seq[string] {
	return func(yield func(string) bool) {
		nogit := top == ""
		bound := top
		if nogit {
			bound = userdirs.Home()
		}
		isBound := SameDir(bound)
		for dir := start; ; dir = filepath.Dir(dir) {
			atRoot := filepath.Dir(dir) == dir
			if nogit && (atRoot || isBound(dir)) {
				return
			}
			if !yield(dir) || atRoot || isBound(dir) {
				return
			}
		}
	}
}

// Nearest is the first folder of Ancestors(start, top) that holds a regular file of one of names, ""
// when none does. A stat error other than "not there" is returned only when no folder was found: the
// caller then cannot tell.
func Nearest(start, top string, names ...string) (string, error) {
	var firstErr error
	for dir := range Ancestors(start, top) {
		for _, name := range names {
			info, err := os.Stat(filepath.Join(dir, name))
			switch {
			case err == nil && info.Mode().IsRegular():
				return dir, nil
			case err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) && firstErr == nil:
				firstErr = err
			}
		}
	}
	return "", firstErr
}

// Inside reports whether p or one of its ancestors is the same folder (os.SameFile) as root,
// whatever its spelling: the spelling-proof form of fileio.Within, one stat per ancestor (p itself
// need not exist). fileio.Within stays for two paths known to be spelled alike. False when root
// is "" or cannot be stat'ed.
func Inside(root, p string) bool {
	_, ok := below(SameDir(root), p)
	return ok
}

// Rel is the "/"-separated path of path below root, "." for root itself, found by folder identity
// as in Inside, so another spelling of either does not matter; path need not exist. The names are
// path's own: path is walked as given, then with its folder resolved (a link that points into
// root), never its last element. False when path is outside root or root cannot be stat'ed.
func Rel(root, path string) (string, bool) {
	isRoot := SameDir(root)
	if rel, ok := below(isRoot, path); ok {
		return rel, true
	}
	return below(isRoot, filepath.Join(fileio.Lenient(filepath.Dir(path)), filepath.Base(path)))
}

// below walks p up to the first folder isRoot accepts and returns the names passed on the way.
func below(isRoot func(string) bool, p string) (string, bool) {
	var names []string
	for dir := filepath.Clean(p); ; dir = filepath.Dir(dir) {
		if isRoot(dir) {
			slices.Reverse(names)
			return path.Join(append([]string{"."}, names...)...), true
		}
		if filepath.Dir(dir) == dir {
			return "", false
		}
		names = append(names, filepath.Base(dir))
	}
}

// GitRoot is the Git worktree root of path, or "" (not in Git, no git, a missing folder, a
// timeout or a cancelled ctx). One `git rev-parse --show-toplevel` call.
func GitRoot(ctx context.Context, path string, timeout time.Duration) string {
	out, _, code, err := gitrun.Run(ctx, path, []string{"rev-parse", "--show-toplevel"}, timeout, false)
	if err != nil || code != 0 {
		return ""
	}
	top := strings.TrimRight(string(out), "\n")
	if top == "" {
		return ""
	}
	return fileio.Lenient(userdirs.Expand(top))
}

// errNoRoot is what a git that fails in a repository leaves of the root.
var errNoRoot = errors.New("git failed: it does not name the root of the worktree")

// WorktreeRoot is GitRoot of dir within ctx that tells a failure: "" without an error stands for a
// dir outside every repository, or one that is not there. When ctx ends first, the error is ctx.Err().
func WorktreeRoot(ctx context.Context, dir string) (string, error) {
	top := GitRoot(ctx, dir, 0)
	switch info, err := os.Stat(dir); {
	case top != "":
		return top, nil
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err != nil || !info.IsDir() || RepositoryAbove(dir) == "":
		return "", nil
	}
	return "", errNoRoot
}

// RepositoryAbove is the folder that holds the repository of dir as far as the file system tells: dir
// or the nearest one above it with a .git, or what GIT_DIR names; "" without one. It starts no git,
// whose exit code is the same for "no repository" and for one it cannot read.
func RepositoryAbove(dir string) string {
	if named := os.Getenv("GIT_DIR"); named != "" {
		return named
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real // git starts in the folder itself, whose parents a link does not name
	}
	for ; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		if filepath.Dir(dir) == dir {
			return ""
		}
	}
}

// maxGitFile is the largest `.git` file read (unit: bytes; policy): it holds one path.
const maxGitFile = 64 << 10

// LinkedWorktree reports whether top, the root of a Git worktree, is a linked one (`git worktree
// add`). The main worktree, a submodule and a worktree with a separate Git folder are not linked. It
// reads files only and starts no Git.
func LinkedWorktree(top string) (bool, error) {
	common, err := commonDir(top)
	return common != "", err
}

// commonDir is the Git folder that top, the root of a linked worktree, shares with its repository, ""
// when top is no linked worktree: the `.git` of a linked one is a file that names a folder with a
// `commondir` file (gitrepository-layout(5); Git 2.98.0, read 2026-12-25).
func commonDir(top string) (string, error) {
	path := filepath.Join(top, ".git")
	info, err := os.Stat(path)
	if fileio.IsNotExist(err, path) {
		return "", nil
	}
	if err != nil || info.IsDir() {
		return "", err
	}
	data, err := fileio.Read(path, maxGitFile)
	if err != nil {
		return "", err
	}
	dir, found := strings.CutPrefix(strings.TrimRight(string(data), "\r\n"), "gitdir: ")
	if !found {
		return "", fmt.Errorf("%s names no gitdir", path)
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(top, dir)
	}
	file := filepath.Join(dir, "commondir")
	data, err = fileio.Read(file, maxGitFile)
	if fileio.IsNotExist(err, file) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	common := strings.TrimRight(string(data), "\r\n")
	if common == "" {
		return "", fmt.Errorf("%s is empty", file)
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	return filepath.Clean(common), nil
}

// InMainWorktree is dir, an absolute path, as the main worktree of its repository has it: below a
// linked worktree the same folder of the main one, which need not exist there, else dir itself. Of a
// repository without a main worktree (a bare one) it is a path below the Git folder, the same for all
// its worktrees. It reads files only and starts no Git.
func InMainWorktree(dir string) string {
	dir = filepath.Clean(dir)
	for top := dir; ; top = filepath.Dir(top) {
		if _, err := os.Lstat(filepath.Join(top, ".git")); err != nil {
			if filepath.Dir(top) == top {
				return dir
			}
			continue
		}
		common, err := commonDir(top)
		if err != nil || common == "" {
			return dir
		}
		if filepath.Base(common) == ".git" {
			common = filepath.Dir(common)
		}
		return filepath.Join(common, dir[len(top):]) // top is the start of dir: both are clean
	}
}

// cliRootTimeout bounds the root lookup of the read-only commands (`buenzli docs`, `buenzli
// spec-check`): a git that hangs (an fsmonitor hook, a lock) never blocks them.
const cliRootTimeout = 10 * time.Second

// GitRootOrSelf is GitRoot of dir (at most 10 s, git killed on a timeout), or dir
// itself when that is "": the one root lookup of the read-only commands.
func GitRootOrSelf(ctx context.Context, dir string) string {
	return gitRootOrSelf(ctx, dir, cliRootTimeout)
}

func gitRootOrSelf(ctx context.Context, dir string, timeout time.Duration) string {
	if top := GitRoot(ctx, dir, timeout); top != "" {
		return top
	}
	return dir
}

// gitRootTimeout bounds the root lookup (unit: time.Duration).
const gitRootTimeout = 3 * time.Second

// Resolve returns (start, root): the Git worktree of cwd first; BUENZLI_PROJECT_ROOT (a folder;
// its root is its own Git worktree, if any) only outside any Git repository; else (cwd, "").
// root "" stands for no root.
//
// One git call when cwd is in Git or the variable is unset; outside Git with the variable set, a
// second call finds the configured folder's own worktree. Digest discovery starts at start;
// checks are bounded by root.
func Resolve(ctx context.Context, cwd string) (start, root string) {
	cwd = fileio.Lenient(userdirs.Expand(cwd))
	if root := GitRoot(ctx, cwd, gitRootTimeout); root != "" {
		return cwd, root
	}
	if configured := os.Getenv("BUENZLI_PROJECT_ROOT"); configured != "" {
		path := fileio.Lenient(userdirs.Expand(configured))
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path, GitRoot(ctx, path, gitRootTimeout)
		}
	}
	return cwd, ""
}
