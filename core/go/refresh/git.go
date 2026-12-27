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

// git is the one way this package starts Git: `git <args>` in dir, and its stdout. A call that
// fails is an error naming the subcommand, with Git's message; a cancel or a timeout wraps ctx's
// error.
//
// The repository is the one of dir, whatever a git hook's variables say, and paths are names, not
// patterns. Settings given with -c win over the configuration and the environment's
// (git-config(1), GIT_CONFIG_COUNT; the settings themselves there and in git-worktree(1); Git
// 2.56.1, read 2026-12-24). The user's identity and signing settings stay. No hook of the user or
// the project runs, neither from a hooks folder nor from the configuration (gitrun.HooksOff).
func git(ctx context.Context, dir string, args ...string) (string, error) {
	env := append(gitrun.ForeignEnv(os.Environ()), "GIT_TERMINAL_PROMPT=0",
		"GIT_LITERAL_PATHSPECS=1", "GIT_GLOB_PATHSPECS=0", "GIT_ICASE_PATHSPECS=0")
	hooksOff, env, err := gitrun.HooksOff(ctx, dir, env, gitTimeout)
	if err != nil {
		return "", fmt.Errorf("git %s: %w", gitrun.Subcommand(args), err)
	}
	argv := slices.Concat([]string{
		"-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "core.fsmonitor=false", // nothing is left running
		"-c", "core.sparseCheckout=false", // the worktree holds the whole commit
		"-c", "submodule.recurse=false", // the worktree has no submodule to reset
		"-c", "worktree.useRelativePaths=false", // true changes the repository's config
	}, hooksOff, args)
	return gitrun.Output(ctx, dir, env, argv, gitTimeout)
}
