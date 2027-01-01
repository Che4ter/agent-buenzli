package refresh

import (
	"context"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
)

// gitTimeout bounds one Git call of a refresh; the fetch of the playbook is fetchrules' own call.
const gitTimeout = time.Minute

// repository is a folder in which no Git call runs a hook of the user or the project, neither from a
// hooks folder nor from the configuration (gitrun.HooksOff). The configuration is asked for its
// hooks once, by openRepository, not before each call: that would double the processes, which are
// slow to start on Windows. So one is opened for each folder, since a worktree can have settings of
// its own, and again after a step in which the project's tools ran.
type repository struct {
	dir      string
	hooksOff []string
	env      []string
}

func openRepository(ctx context.Context, dir string) (repository, error) {
	hooksOff, env, err := gitrun.HooksOff(ctx, dir, gitEnv(), gitTimeout)
	if err != nil {
		return repository{}, fmt.Errorf("open the repository of %s: %w", dir, err)
	}
	return repository{dir: dir, hooksOff: hooksOff, env: env}, nil
}

// at is r for calls in dir, a folder of the same worktree.
func (r repository) at(dir string) repository {
	r.dir = dir
	return r
}

// git is `git <args>` in r, and its stdout. A call that fails is an error naming the subcommand,
// with Git's message; a cancel or a timeout wraps ctx's error.
//
// The repository is the one of the folder, whatever a git hook's variables say, and paths are names,
// not patterns. Settings given with -c win over the configuration and the environment's
// (git-config(1), GIT_CONFIG_COUNT; the settings themselves there and in git-worktree(1); Git
// 2.56.1, read 2026-12-24). The user's identity and signing settings stay.
func (r repository) git(ctx context.Context, args ...string) (string, error) {
	argv := slices.Concat([]string{
		"-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "core.fsmonitor=false", // nothing is left running
		"-c", "core.sparseCheckout=false", // the worktree holds the whole commit
		"-c", "submodule.recurse=false", // the worktree has no submodule to reset
		"-c", "worktree.useRelativePaths=false", // true changes the repository's config
	}, r.hooksOff, args)
	return gitrun.Output(ctx, r.dir, r.env, argv, gitTimeout)
}

// gitWhere is for a call that only says where the repository, its HEAD or its branch is. It
// writes nothing and reads no object, which a partial clone might have to fetch: no hook can start,
// so none is looked for.
func gitWhere(ctx context.Context, dir string, args ...string) (string, error) {
	return gitrun.Output(ctx, dir, gitEnv(), args, gitTimeout)
}

// gitEnv is the environment of every call: the repository is the one of the folder, nothing asks at
// a terminal, and paths are names.
func gitEnv() []string {
	return append(gitrun.ForeignEnv(os.Environ()), "GIT_TERMINAL_PROMPT=0",
		"GIT_LITERAL_PATHSPECS=1", "GIT_GLOB_PATHSPECS=0", "GIT_ICASE_PATHSPECS=0")
}
