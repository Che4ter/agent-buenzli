// Package gitrun runs git: for the user's repository, whose environment it keeps, and for a
// foreign one, without the variables that bind git to a repository.
package gitrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/childenv"
	"github.com/Che4ter/agent-buenzli/core/go/proctree"
)

// gitWaitDelay bounds how long Go waits for a killed git's pipes (unit: time.Duration).
const gitWaitDelay = 500 * time.Millisecond

// ReadOnly is args behind the options that keep a git which only reads from writing the index of
// its repository: the write takes index.lock, and a `git add` or `git commit` of the user that runs
// at that moment fails. --no-optional-locks stops the write of `git status`
// (https://git-scm.com/docs/git-status, BACKGROUND REFRESH), diff.autoRefreshIndex=false that of
// `git diff` (https://git-scm.com/docs/git-config). With the latter, `git diff --name-only` also
// names a file whose time changed and whose content did not: read names with --numstat and
// NumstatPaths.
func ReadOnly(args ...string) []string {
	return append([]string{"--no-optional-locks", "-c", "diff.autoRefreshIndex=false"}, args...)
}

// NumstatPaths is the paths of the output of `git diff --numstat -z --no-renames`, as git prints
// them. A file that git treats as binary (a NUL byte, or the attribute -diff) has the row
// `- - <path>`; git does not compare its content, so it is named although only its time may have
// changed.
func NumstatPaths(out []byte) []string {
	var paths []string
	for _, row := range bytes.Split(out, []byte{0}) {
		if fields := bytes.SplitN(row, []byte{'\t'}, 3); len(fields) == 3 {
			paths = append(paths, string(fields[2]))
		}
	}
	return paths
}

// Run runs `git <args>` in dir with output captured, at most timeout (0 or less: ctx alone, see
// RunEnv), for a git that only reads (ReadOnly). Pathspecs are literal (a file named "[ab].ex"
// never names "a.ex") unless literal is false; the caller's variables do not change what they mean
// (pathspecEnv), nor how many lines a hunk of a diff has (GIT_DIFF_OPTS, which goes before -U).
// A timeout returns context.DeadlineExceeded and a ctx cancelled by the
// caller context.Canceled (ctx.Err(), git killed in both cases: on Unix the git process, on Windows
// the tree); a git that cannot start returns that error; a git that exits non-zero returns its code
// with a nil error. Child stdout is captured, never inherited.
func Run(ctx context.Context, dir string, args []string, timeout time.Duration, literal bool) (out, errOut []byte, code int, err error) {
	argv := ReadOnly(args...)
	if literal {
		argv = append([]string{"--literal-pathspecs"}, argv...)
	}
	return RunEnv(ctx, dir, readEnv(), argv, timeout)
}

// readEnv is the environment of Run.
func readEnv() []string {
	return slices.DeleteFunc(ownEnv(os.Environ()), func(kv string) bool {
		return pathspecEnv(kv) || strings.HasPrefix(kv, "GIT_DIFF_OPTS=")
	})
}

// RunIndex is Run with literal pathspecs for a git that works on the index file index in place of the
// repository's own. With a folder objects, git looks for objects only there and writes new ones there.
func RunIndex(ctx context.Context, dir, index, objects string, args []string) (out, errOut []byte, code int, err error) {
	env := append(readEnv(), "GIT_INDEX_FILE="+index)
	if objects != "" {
		env = append(env, "GIT_OBJECT_DIRECTORY="+objects)
	}
	// A split index would leave a part of the copy in the repository.
	argv := append([]string{"--literal-pathspecs", "-c", "core.splitIndex=false"}, ReadOnly(args...)...)
	return RunEnv(ctx, dir, env, argv, 0)
}

// pathspecEnv reports whether kv sets a variable that changes what a pathspec means (git(1),
// "Environment Variables"). A shell sets one, or a git that runs a hook under --literal-pathspecs.
// The pathspecs here are ours: with GIT_LITERAL_PATHSPECS "*.ex" names no file, and git refuses
// --literal-pathspecs beside the others.
func pathspecEnv(kv string) bool {
	switch name, _, _ := strings.Cut(kv, "="); name {
	case "GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS":
		return true
	}
	return false
}

// RunEnv is Run with the environment given (nil: the process's own) and the arguments as they
// are. PWD is set to dir made absolute (not for an empty dir, not on Windows).
//
// git runs at most timeout (0 or less: no bound of its own, ctx alone bounds it) and is killed on a
// timeout or when ctx is cancelled (on Unix the git process, on Windows the tree; then ctx.Err(),
// context.DeadlineExceeded or context.Canceled), output captured. A git ended by SIGINT or SIGTERM
// while ctx is still live waits for ctx to end (proctree.AfterExit) and then reports ctx.Err(), so a
// terminal Ctrl-C answers as the cancel does. Every git call of the binary goes through it.
func RunEnv(ctx context.Context, dir string, env []string, args []string, timeout time.Duration) (out, errOut []byte, code int, err error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = childenv.WithPWD(env, dir)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = gitWaitDelay
	runErr := proctree.Run(ctx, cmd, proctree.Process)
	proctree.AfterExit(ctx, runErr, false) // git re-raises SIGINT; a non-zero git exit is ordinary (git diff exits 1)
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

// Output is RunEnv for a git call whose only success is exit 0: it returns the stdout. Else the
// error names the subcommand, with git's message; a git that did not run to its end wraps the
// error of RunEnv.
func Output(ctx context.Context, dir string, env []string, args []string, timeout time.Duration) (string, error) {
	out, errOut, code, err := RunEnv(ctx, dir, env, args, timeout)
	if err != nil {
		return "", fmt.Errorf("git %s: %w", Subcommand(args), err)
	}
	if code != 0 {
		return "", fmt.Errorf("git %s failed: %s", Subcommand(args), strings.TrimSpace(string(errOut)))
	}
	return string(out), nil
}

// Subcommand is the subcommand of a git argument list (global options such as -C <dir> and -c
// <key=value> skipped), for a message; a list without one is returned as a whole.
func Subcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-C" || a == "-c":
			i++
		case !strings.HasPrefix(a, "-"):
			return a
		}
	}
	return strings.Join(args, " ")
}

// ownEnv is env for a git call that finds its repository from the working folder. A hook of a
// linked worktree runs with an absolute GIT_DIR (the worktree's admin folder, which holds a
// `commondir` file) and no GIT_WORK_TREE, so a call from a subfolder takes that subfolder as the
// worktree top; that GIT_DIR is then dropped (GIT_INDEX_FILE stays, it is absolute and names the
// index a `commit -a` or `commit <paths>` reads). Any other GIT_DIR (a separate git dir chosen by
// the user, with or without GIT_WORK_TREE) is left alone.
func ownEnv(env []string) []string {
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

// ForeignEnv is env for a git call in another repository than the user's (a temporary one, a
// checkout of the playbook): without the variables that bind git to a repository, which a git hook
// sets for the repository it runs in (https://git-scm.com/docs/githooks, DESCRIPTION). They are the
// list of `git rev-parse --local-env-vars` except GIT_CONFIG_PARAMETERS and GIT_CONFIG_COUNT: those
// two carry settings (`git -c`, the credentials of a CI job), and git itself keeps them for another
// repository. The variables of pathspecEnv go too. The result is never nil, which exec would take for the process's own environment.
func ForeignEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if pathspecEnv(kv) {
			continue
		}
		switch name, _, _ := strings.Cut(kv, "="); name {
		case "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR", "GIT_CONFIG", "GIT_DIR", "GIT_GRAFT_FILE",
			"GIT_IMPLICIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_NO_REPLACE_OBJECTS", "GIT_OBJECT_DIRECTORY", "GIT_PREFIX",
			"GIT_REPLACE_REF_BASE", "GIT_SHALLOW_FILE", "GIT_WORK_TREE":
		default:
			out = append(out, kv)
		}
	}
	return out
}
