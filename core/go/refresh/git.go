package refresh

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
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
// the project runs, neither from a hooks folder nor from the configuration (configHooksOff).
func git(ctx context.Context, dir string, args ...string) (string, error) {
	env := append(gitrun.ForeignEnv(os.Environ()), "GIT_TERMINAL_PROMPT=0", hookEnabledEnv+"=false",
		"GIT_LITERAL_PATHSPECS=1", "GIT_GLOB_PATHSPECS=0", "GIT_ICASE_PATHSPECS=0")
	hooksOff, err := configHooksOff(ctx, dir, env)
	if err != nil {
		return "", fmt.Errorf("git %s: %w", gitrun.Subcommand(args), err)
	}
	argv := slices.Concat([]string{
		"-c", "core.hooksPath=" + os.DevNull, // no hook of a hooks folder runs
		"-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "core.fsmonitor=false", // nothing is left running
		"-c", "core.sparseCheckout=false", // the worktree holds the whole commit
		"-c", "submodule.recurse=false", // the worktree has no submodule to reset
		"-c", "worktree.useRelativePaths=false", // true changes the repository's config
	}, hooksOff, args)
	return gitrun.Output(ctx, dir, env, argv, gitTimeout)
}

// hookEnabledEnv is the variable that holds the value of the settings of configHooksOff.
const hookEnabledEnv = "BUENZLI_HOOK_ENABLED"

// configHooksOff returns the global options that switch off each hook that the configuration in
// effect in dir defines (hook.<name>.event and .command, since Git 2.54). They name each hook, since
// the switch for all hooks of an event, hook.<event>.enabled, exists only since Git 2.55
// (Documentation/config/hook.adoc of v2.54.0 and v2.55.0, read 2026-12-24). A name may hold a "=",
// at which -c would end the key; --config-env ends it at the last one (git(1)).
func configHooksOff(ctx context.Context, dir string, env []string) ([]string, error) {
	const none = 1 // the exit code when no key matches
	out, errOut, code, err := gitrun.RunEnv(ctx, dir, env,
		[]string{"config", "-z", "--name-only", "--get-regexp", `^hook\..*\.event$`}, gitTimeout)
	if err != nil {
		return nil, fmt.Errorf("look for hooks in Git's configuration: %w", err)
	}
	if code != 0 && code != none {
		return nil, fmt.Errorf("look for hooks in Git's configuration: exit %d: %s", code, strings.TrimSpace(string(errOut)))
	}
	var off []string
	for key := range strings.SplitSeq(string(out), "\x00") {
		if hook, found := strings.CutSuffix(key, ".event"); found {
			off = append(off, "--config-env="+hook+".enabled="+hookEnabledEnv)
		}
	}
	return off, nil
}
