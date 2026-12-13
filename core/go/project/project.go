// Package project resolves the project root of an event (one resolver for every event of both
// harnesses) and runs git.
package project

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"
)

// gitWaitDelay bounds how long Go waits for a killed git's pipes (unit: time.Duration).
const gitWaitDelay = 500 * time.Millisecond

// signalGrace bounds how long AfterExit waits for the caller's ctx to be cancelled after a child
// ended: a terminal Ctrl-C reaches the child and the binary at once, and the binary's cancel may come
// after the child's exit (unit: time.Duration).
const signalGrace = 500 * time.Millisecond

// maxLinks bounds the symlinks Lenient follows (like the kernel's limit).
const maxLinks = 40

// Lenient resolves path without requiring it to exist: symlinks of the existing prefix are followed, the missing tail is appended (with ".." handled lexically). A relative path is
// taken against the working directory; a symlink loop falls back to the cleaned absolute path.
//
// On POSIX the result is kept byte-identical with 0.4.0 output. On Windows a path is walked from its
// volume ("C:" or a UNC share) and both slash forms separate segments. A rooted path without a
// volume (`\dir`) is not absolute there (filepath.IsAbs) and is taken against the working
// directory; the 8.3 short names, junction semantics and case folding of a full Windows resolver
// are not reproduced.
func Lenient(path string) string {
	if path == "" {
		path = "."
	}
	if !filepath.IsAbs(path) {
		wd, err := os.Getwd()
		if err != nil {
			return filepath.Clean(path)
		}
		path = filepath.Join(wd, path)
	}
	path = filepath.FromSlash(path)
	fallback := filepath.Clean(path)
	volume := filepath.VolumeName(path)
	rest := splitPath(path[len(volume):])
	cur := volume + string(filepath.Separator)
	links := 0
	for len(rest) > 0 {
		part := rest[0]
		rest = rest[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, part)
		info, err := os.Lstat(next)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			cur = next
			continue
		}
		links++
		if links > maxLinks {
			return fallback
		}
		target, err := os.Readlink(next)
		if err != nil {
			cur = next
			continue
		}
		target = filepath.FromSlash(target)
		if filepath.IsAbs(target) {
			volume = filepath.VolumeName(target)
			cur = volume + string(filepath.Separator)
			target = target[len(volume):]
		}
		rest = append(splitPath(target), rest...)
	}
	return cur
}

func splitPath(p string) []string {
	return strings.Split(p, string(filepath.Separator))
}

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

// Inside reports whether p or one of its ancestors is the same folder (os.SameFile) as root,
// whatever its spelling: the spelling-proof form of fileio.Within, one stat per ancestor (p itself
// need not exist). fileio.Within stays for lexical uses (globs, relative paths). False when root
// is "" or cannot be stat'ed.
func Inside(root, p string) bool {
	isRoot := SameDir(root)
	for dir := filepath.Clean(p); ; dir = filepath.Dir(dir) {
		if isRoot(dir) {
			return true
		}
		if filepath.Dir(dir) == dir {
			return false
		}
	}
}

// HomeDir is the current user's home: $HOME, else
// os.UserHomeDir (USERPROFILE on Windows), else the account database. "" when none is known.
func HomeDir() string {
	if home := os.Getenv("HOME"); home != "" {
		return home
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

// ExpandUser replaces a leading "~" or "~/" with HomeDir (for the current user).
func ExpandUser(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home := HomeDir(); home != "" {
			return home + p[1:]
		}
	}
	return p
}

// RunGit runs `git <args>` in dir with output captured, at most timeout (0 or less: ctx alone, see
// RunGitEnv). Pathspecs are literal (a file named "[ab].ex" never names "a.ex") unless literal is
// false. A timeout returns
// context.DeadlineExceeded and a ctx cancelled by the caller context.Canceled (ctx.Err(), git killed
// in both cases: on Unix the git process, on Windows the tree); a git that cannot start returns that
// error; a git that exits non-zero returns its code with a nil error. Child stdout is captured, never
// inherited.
func RunGit(ctx context.Context, dir string, args []string, timeout time.Duration, literal bool) (out, errOut []byte, code int, err error) {
	argv := args
	if literal {
		argv = append([]string{"--literal-pathspecs"}, args...)
	}
	return RunGitEnv(ctx, dir, GitEnv(os.Environ()), argv, timeout)
}

// RunGitEnv is RunGit with the environment given (nil: the process's own) and the arguments as
// they are: at most timeout (0 or less: no bound of its own, ctx alone bounds it), git killed on a
// timeout or when ctx is cancelled (on Unix the git process, on Windows the tree; then ctx.Err(),
// context.DeadlineExceeded or context.Canceled), output captured. A git ended by SIGINT or SIGTERM
// while ctx is still live waits up to signalGrace for ctx to end and then reports ctx.Err(), so a
// terminal Ctrl-C answers as the cancel does. Every git call of the binary goes through it.
func RunGitEnv(ctx context.Context, dir string, env []string, args []string, timeout time.Duration) (out, errOut []byte, code int, err error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = gitWaitDelay
	runErr := runTree(ctx, cmd)
	AfterExit(ctx, runErr, false) // git re-raises SIGINT; a non-zero git exit is ordinary (git diff exits 1)
	if err := ctx.Err(); err != nil {
		return stdout.Bytes(), stderr.Bytes(), -1, err
	}
	var exit *exec.ExitError
	if errors.As(runErr, &exit) {
		return stdout.Bytes(), stderr.Bytes(), exit.ExitCode(), nil
	}
	if runErr != nil {
		return nil, nil, -1, runErr
	}
	return stdout.Bytes(), stderr.Bytes(), 0, nil
}

// AfterExit waits up to signalGrace for ctx to end when ctx is still live and runErr is the exit
// of a child that a terminal or console Ctrl-C may have ended before the caller's ctx was
// cancelled: a child ended by SIGINT or SIGTERM (Unix; an exit status on Windows carries no
// signal), and, when anyFailure is true, also one that exited with a non-zero code (a child that
// handles the interrupt itself and exits, on every OS). The caller reads ctx.Err() after it.
func AfterExit(ctx context.Context, runErr error, anyFailure bool) {
	var exit *exec.ExitError
	failed := anyFailure && errors.As(runErr, &exit) && exit.ExitCode() != 0
	if ctx.Err() != nil || !(exitedBySignal(runErr) || failed) {
		return
	}
	grace := time.NewTimer(signalGrace)
	defer grace.Stop()
	select {
	case <-ctx.Done():
	case <-grace.C:
	}
}

// runTree is cmd.Run with git killed on a timeout (on Unix the git process, on Windows the tree; see
// startTree); ctx carries the run's logger.
func runTree(ctx context.Context, cmd *exec.Cmd) error {
	t, err := startTree(ctx, cmd)
	if err != nil {
		return err
	}
	defer t.close()
	return cmd.Wait()
}

// GitRoot is the Git worktree root of path, or "" (not in Git, no git, a missing folder, a
// timeout or a cancelled ctx). One `git rev-parse --show-toplevel` call.
func GitRoot(ctx context.Context, path string, timeout time.Duration) string {
	out, _, code, err := runGitPlain(ctx, path, []string{"rev-parse", "--show-toplevel"}, timeout)
	if err != nil || code != 0 {
		return ""
	}
	top := strings.TrimRight(string(out), "\n")
	if top == "" {
		return ""
	}
	return Lenient(ExpandUser(top))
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

// GitEnv is env for a git call that finds its repository from the working folder. A hook of a
// linked worktree runs with an absolute GIT_DIR (the worktree's admin folder, which holds a
// `commondir` file) and no GIT_WORK_TREE, so a call from a subfolder takes that subfolder as the
// worktree top; that GIT_DIR is then dropped (GIT_INDEX_FILE stays, it is absolute and names the
// index a `commit -a` or `commit <paths>` reads). Any other GIT_DIR (a separate git dir chosen by
// the user, with or without GIT_WORK_TREE) is left alone.
func GitEnv(env []string) []string {
	gitDir, hasTree := "", false
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "GIT_DIR="); ok {
			gitDir = v
		}
		hasTree = hasTree || strings.HasPrefix(kv, "GIT_WORK_TREE=")
	}
	if gitDir == "" || hasTree {
		return env
	}
	if _, err := os.Stat(filepath.Join(gitDir, "commondir")); err != nil {
		return env
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, "GIT_DIR=") {
			out = append(out, kv)
		}
	}
	return out
}

// runGitPlain is RunGit without --literal-pathspecs (rev-parse takes no pathspec).
func runGitPlain(ctx context.Context, dir string, args []string, timeout time.Duration) ([]byte, []byte, int, error) {
	return RunGit(ctx, dir, args, timeout, false)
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
	cwd = Lenient(ExpandUser(cwd))
	if root := GitRoot(ctx, cwd, gitRootTimeout); root != "" {
		return cwd, root
	}
	if configured := os.Getenv("BUENZLI_PROJECT_ROOT"); configured != "" {
		path := Lenient(ExpandUser(configured))
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path, GitRoot(ctx, path, gitRootTimeout)
		}
	}
	return cwd, ""
}
