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

// maxLinks bounds the symlinks Lenient follows (like the kernel's limit).
const maxLinks = 40

// Lenient resolves path like Python's non-strict Path.resolve(): symlinks of the existing prefix
// are followed, the missing tail is appended (with ".." handled lexically). A relative path is
// taken against the working directory; a symlink loop falls back to the cleaned absolute path.
//
// On POSIX the behaviour is the 0.4.0 one, byte for byte. On Windows a path is walked from its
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

// HomeDir is the current user's home like Python's Path.home() and os.path.expanduser: $HOME, else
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

// ExpandUser replaces a leading "~" or "~/" with HomeDir (Python's expanduser for the current user).
func ExpandUser(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home := HomeDir(); home != "" {
			return home + p[1:]
		}
	}
	return p
}

// RunGit runs `git <args>` in dir with output captured, at most timeout. Pathspecs are literal (a
// file named "[ab].ex" never names "a.ex") unless literal is false. A timeout returns
// context.DeadlineExceeded; a git that cannot start returns that error; a git that exits non-zero
// returns its code with a nil error. Child stdout is captured, never inherited.
func RunGit(ctx context.Context, dir string, args []string, timeout time.Duration, literal bool) (out, errOut []byte, code int, err error) {
	argv := args
	if literal {
		argv = append([]string{"--literal-pathspecs"}, args...)
	}
	return RunGitEnv(ctx, dir, GitEnv(os.Environ()), argv, timeout)
}

// RunGitEnv is RunGit with the environment given (nil: the process's own) and the arguments as
// they are: at most timeout, the whole process tree killed on a timeout, output captured. Every
// git call of the binary goes through it.
func RunGitEnv(ctx context.Context, dir string, env []string, args []string, timeout time.Duration) (out, errOut []byte, code int, err error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = gitWaitDelay
	runErr := runTree(cmd)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return stdout.Bytes(), stderr.Bytes(), -1, context.DeadlineExceeded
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

// runTree is cmd.Run with the whole process tree of cmd killed on a timeout (see startTree).
func runTree(cmd *exec.Cmd) error {
	t, err := startTree(cmd)
	if err != nil {
		return err
	}
	defer t.close()
	return cmd.Wait()
}

// GitRoot is the Git worktree root of path, or "" (not in Git, no git, a missing folder, a
// timeout). One `git rev-parse --show-toplevel` call.
func GitRoot(path string, timeout time.Duration) string {
	out, _, code, err := runGitPlain(path, []string{"rev-parse", "--show-toplevel"}, timeout)
	if err != nil || code != 0 {
		return ""
	}
	top := strings.TrimRight(string(out), "\n")
	if top == "" {
		return ""
	}
	return Lenient(ExpandUser(top))
}

// CLIRootTimeout bounds the root lookup of the read-only commands (`buenzli docs`, `buenzli
// spec-check`): a git that hangs (an fsmonitor hook, a lock) never blocks them (a variable for
// tests).
var CLIRootTimeout = 10 * time.Second

// GitRootOrSelf is GitRoot of dir (at most CLIRootTimeout, the process tree killed on a timeout),
// or dir itself when that is "": the one root lookup of the read-only commands.
func GitRootOrSelf(dir string) string {
	if top := GitRoot(dir, CLIRootTimeout); top != "" {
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
func runGitPlain(dir string, args []string, timeout time.Duration) ([]byte, []byte, int, error) {
	return RunGit(context.Background(), dir, args, timeout, false)
}

// gitRootTimeout bounds the root lookup (unit: time.Duration, 0.4.0: 3 s).
const gitRootTimeout = 3 * time.Second

// Resolve returns (start, root): the Git worktree of cwd first; BUENZLI_PROJECT_ROOT (a folder;
// its root is its own Git worktree, if any) only outside any Git repository; else (cwd, "").
// root "" stands for no root.
//
// One git call when cwd is in Git or the variable is unset; outside Git with the variable set, a
// second call finds the configured folder's own worktree. Digest discovery starts at start;
// checks are bounded by root.
func Resolve(cwd string) (start, root string) {
	cwd = Lenient(ExpandUser(cwd))
	if root := GitRoot(cwd, gitRootTimeout); root != "" {
		return cwd, root
	}
	if configured := os.Getenv("BUENZLI_PROJECT_ROOT"); configured != "" {
		path := Lenient(ExpandUser(configured))
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path, GitRoot(path, gitRootTimeout)
		}
	}
	return cwd, ""
}
