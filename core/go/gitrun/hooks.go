package gitrun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// hookEnabledEnv is the variable that holds the value of the hook settings of HooksOff.
const hookEnabledEnv = "BUENZLI_HOOK_ENABLED"

// ErrConfig is a git that ran and could not read its configuration (compare with errors.Is).
var ErrConfig = errors.New("git cannot read its configuration")

// HooksOff returns the global options and the environment, env and one variable more, with which a
// git call in dir runs no hook, neither one of a hooks folder nor one that the configuration in
// effect there defines (hook.<name>.event and .command, since Git 2.54). It asks git for the names
// of the latter, at most timeout, since the switch for all hooks of an event, hook.<event>.enabled,
// exists only since Git 2.55 (Documentation/config/hook.adoc of v2.54.0 and v2.55.0, read
// 2026-12-24). A name may hold a "=", at which -c would end the key; --config-env (Git 2.31) ends
// it at the last one (git(1)). The error is that of a git that cannot run, or ErrConfig:
// whether it holds hooks is then not known.
func HooksOff(ctx context.Context, dir string, env []string, timeout time.Duration) (options, envOut []string, err error) {
	const none = 1 // the exit code when no key matches
	out, errOut, code, err := RunEnv(ctx, dir, env,
		[]string{"config", "-z", "--name-only", "--get-regexp", `^hook\..*\.event$`}, timeout)
	if err != nil {
		return nil, nil, fmt.Errorf("look for hooks in Git's configuration: %w", err)
	}
	if code != 0 && code != none {
		return nil, nil, fmt.Errorf("%w: exit %d: %s", ErrConfig, code, strings.TrimSpace(string(errOut)))
	}
	options = []string{"-c", "core.hooksPath=" + os.DevNull}
	for key := range strings.SplitSeq(string(out), "\x00") {
		hook, found := strings.CutSuffix(key, ".event")
		switch {
		case !found:
		case strings.Contains(hook, "="):
			options = append(options, "--config-env="+hook+".enabled="+hookEnabledEnv)
		default:
			options = append(options, "-c", hook+".enabled=false")
		}
	}
	return options, append(env[:len(env):len(env)], hookEnabledEnv+"=false"), nil
}
