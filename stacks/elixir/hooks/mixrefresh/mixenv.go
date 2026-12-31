package mixrefresh

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/proctree"
	"github.com/Che4ter/agent-buenzli/core/go/refresh"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrun"
)

// Bounds, all policy: unmeasured.
const (
	probeTimeout = 30 * time.Second // each lookup of mixrun.Resolve; Mise may start cold
	maxOutput    = 16 << 20         // bytes kept of what a child prints
	shownLines   = 50               // the last lines of a failed task that are shown
)

// placeVars are the variables that lead Mix to another mix.exs, deps or _build than those of the
// folder it runs in. With modeVars they are the ones of "Environment variables" in Mix's docs
// (lib/mix/lib/mix.ex, Elixir 1.20.5) that change what a refresh does; the shared caches (MIX_HOME,
// MIX_ARCHIVES) stay.
var placeVars = []string{"MIX_EXS", "MIX_DEPS_PATH", "MIX_BUILD_PATH", "MIX_BUILD_ROOT"}

// modeVars could leave the dependency out, which is one of dev and test.
var modeVars = []string{"MIX_ENV", "MIX_TARGET"}

const (
	binaryVar    = "BUENZLI_BIN"
	miseTrustVar = "MISE_TRUSTED_CONFIG_PATHS"
)

// childEnv is the environment of every child of a move: the process's own, with this binary as the
// one that `mix buenzli.rules_sync` runs, and without what leads Mix or Git to the user's files.
// A BEAM that outlives a killed refresh fails to print and writes erl_crash.dump, or the file
// ERL_CRASH_DUMP names, which can be one of the user's; it does not attempt that with a size of 0
// (https://www.erlang.org/doc/apps/erts/erl_cmd.html, ERL_CRASH_DUMP_BYTES, read 2026-12-25).
// Mix's lock between OS processes is off (MIX_OS_CONCURRENCY_LOCK, "Environment variables" in Mix's
// docs): deps and _build of the temporary worktree are this refresh's alone, and the second task in a
// new folder waits for itself for ever when the kernel gives it the port of the first (Mix.Sync.Lock,
// lib/mix/lib/mix/sync/lock.ex, Elixir 1.20.5; fixed in 1.21.0-rc.0).
func childEnv() ([]string, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("find this binary: %w", err)
	}
	env := slices.DeleteFunc(gitrun.ForeignEnv(os.Environ()), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(placeVars, name) || slices.Contains(modeVars, name)
	})
	return append(env, binaryVar+"="+self, "GIT_TERMINAL_PROMPT=0", "ERL_CRASH_DUMP_BYTES=0", "MIX_OS_CONCURRENCY_LOCK=0"), nil
}

// inUserFolder is env for a child that runs in the user's folder, so that it writes nothing there.
// `mise exec` else installs each missing tool of the folder's configuration and, with Mise's lockfile
// setting, rewrites mise.lock (https://mise.jdx.dev/configuration/settings.html, exec_auto_install,
// read 2026-12-24).
func inUserFolder(env []string) []string {
	return append(slices.Clip(env), "MISE_EXEC_AUTO_INSTALL=false")
}

// mixIn is how Mix runs in one folder.
type mixIn struct {
	dir     string
	env     []string
	command mixrun.Command
	version string
}

func (x mixIn) String() string {
	if x.command.Runner == "mise" {
		return x.version + " through Mise"
	}
	return x.version + " from the PATH"
}

// lookUp finds how Mix runs in dir. `mix --version` answers before it loads a mix.exs (Mix.CLI,
// lib/mix/lib/mix/cli.ex, Elixir 1.20.5).
func lookUp(ctx context.Context, dir string, env []string) (mixIn, error) {
	command, err := mixrun.Resolve(ctx, dir, env, probeTimeout)
	if err != nil {
		return mixIn{}, err
	}
	x := mixIn{dir: dir, env: env, command: command}
	out, err := x.run(ctx, append(slices.Clone(command.Args), "--version")...)
	if err != nil {
		return mixIn{}, fmt.Errorf("mix --version: %w: %s", err, errorLine(out))
	}
	if x.version = versionLines(out); x.version == "" {
		return mixIn{}, fmt.Errorf("mix --version names no version: %s", errorLine(out))
	}
	return x, nil
}

// versionLines returns the lines of `mix --version` that name Erlang and Mix, "" when Mix's is
// missing. What a version manager prints beside them does not count.
func versionLines(out string) string {
	var lines []string
	mix := false
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		isMix := strings.HasPrefix(line, "Mix ")
		mix = mix || isMix
		if isMix || strings.HasPrefix(line, "Erlang/OTP ") {
			lines = append(lines, line)
		}
	}
	if !mix {
		return ""
	}
	return strings.Join(lines, ", ")
}

// findMix finds how Mix runs in the temporary worktree. It is a *refresh.Refused when that is another
// Elixir than in the user's folder: a version manager reads the folder it runs in and those above.
func findMix(ctx context.Context, m refresh.Move) (mixIn, error) {
	env, err := childEnv()
	if err != nil {
		return mixIn{}, err
	}
	copyEnv, err := trustCopy(ctx, m, env) // first: `mise exec` marks the folder it runs in as trusted
	if err != nil {
		return mixIn{}, err
	}
	user, err := lookUp(ctx, m.UserRoot, inUserFolder(env))
	if err != nil {
		return mixIn{}, fmt.Errorf("find Mix in %s: %w", m.UserRoot, cmp.Or(ctx.Err(), err))
	}
	inCopy, err := lookUp(ctx, m.Root, copyEnv)
	if ctx.Err() != nil {
		return mixIn{}, fmt.Errorf("find Mix in a checkout of HEAD: %w", ctx.Err())
	}
	const why = "a version manager's file that Git ignores, or one above the repository, is not in effect there"
	if err != nil {
		return mixIn{}, refused(mixExs, m.New, "your folder has %s, but Mix does not run in a checkout of HEAD (%v): %s", user, err, why)
	}
	if user.String() != inCopy.String() {
		return mixIn{}, refused(mixExs, m.New, "your folder has %s, a checkout of HEAD has %s: %s", user, inCopy, why)
	}
	return inCopy, inCopy.refusePlaces(ctx, m.New)
}

// refusePlaces is a *refresh.Refused when Mise's configuration sets one of placeVars, which wins over
// the environment Mise gets.
func (x mixIn) refusePlaces(ctx context.Context, to string) error {
	if x.command.Runner != "mise" {
		return nil
	}
	out, err := x.answer(ctx, x.command.Args[0], "env", "--json")
	if err != nil {
		return fmt.Errorf("mise env: %w", err)
	}
	var set map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &set); err != nil {
		return fmt.Errorf("mise env: %w", err)
	}
	for _, name := range placeVars {
		if _, found := set[name]; found {
			return refused(mixExs, to, "Mise sets %s for this project, so Mix may work outside the temporary copy of the project", name)
		}
	}
	return nil
}

// trustCopy is env with the temporary worktree as a folder that Mise trusts, or env itself unless Mise
// trusts every configuration file in effect in the user's folder. The setting covers all files below a
// path; its variable replaces the list of Mise's configuration
// (https://mise.jdx.dev/configuration/settings.html, trusted_config_paths, read 2026-12-24).
func trustCopy(ctx context.Context, m refresh.Move, env []string) ([]string, error) {
	mise, err := exec.LookPath("mise")
	if err != nil {
		return env, nil // no Mise, nothing to trust
	}
	out, err := mixIn{dir: m.UserRoot, env: inUserFolder(env)}.answer(ctx, mise, "trust", "--show")
	if err != nil || !allTrusted(out) {
		return env, nil
	}
	top, err := worktreeTop(m.Root)
	if err != nil {
		return nil, err
	}
	paths := top
	if own := os.Getenv(miseTrustVar); own != "" {
		paths += string(os.PathListSeparator) + own
	}
	return append(slices.Clip(env), miseTrustVar+"="+paths), nil
}

// allTrusted reads `mise trust --show`: one line "<folder>: trusted" or "<folder>: untrusted" for each
// folder with a configuration file, none without one (src/cli/trust.rs, Mise 2026.11.9).
func allTrusted(out string) bool {
	trusted := false
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if strings.HasSuffix(line, ": untrusted") {
			return false
		}
		trusted = trusted || strings.HasSuffix(line, ": trusted")
	}
	return trusted
}

// worktreeTop returns the folder at or above root that holds the .git of the worktree.
func worktreeTop(root string) (string, error) {
	for dir := root; ; dir = filepath.Dir(dir) {
		_, err := os.Lstat(filepath.Join(dir, ".git"))
		if err == nil {
			return dir, nil
		}
		if dir == filepath.Dir(dir) {
			return "", fmt.Errorf("find the top of the temporary worktree: %w", err)
		}
	}
}

// task runs one Mix task. When it fails, stderr gets the end of its output and the error its message.
func (x mixIn) task(ctx context.Context, stderr io.Writer, args ...string) error {
	_, err := x.report(ctx, stderr, args...)
	return err
}

// report is task for a task whose output counts.
func (x mixIn) report(ctx context.Context, stderr io.Writer, args ...string) (string, error) {
	name := "mix " + strings.Join(args, " ")
	fmt.Fprintf(stderr, "running %s\n", name)
	out, err := x.run(ctx, slices.Concat(x.command.Args, args)...)
	if err == nil {
		return out, nil
	}
	lines := slices.Collect(strings.Lines(out))
	for _, line := range lines[max(0, len(lines)-shownLines):] {
		fmt.Fprintln(stderr, refresh.Printable(line))
	}
	return "", fmt.Errorf("%s: %w: %s", name, err, errorLine(out))
}

// run runs argv as start does and returns what it printed on stdout and stderr.
func (x mixIn) run(ctx context.Context, argv ...string) (string, error) {
	out, err := x.start(ctx, toolrun.Call{Merged: true}, argv)
	text := string(out.Stdout)
	if out.StdoutTruncated {
		text += "\n(the rest of the output was dropped)\n"
	}
	return text, err
}

// answer runs argv as start does and returns what it printed on stdout; the error names what it said
// on stderr, where a script of the project's may print at any time.
func (x mixIn) answer(ctx context.Context, argv ...string) (string, error) {
	out, err := x.start(ctx, toolrun.Call{}, argv)
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, errorLine(string(out.Stderr)))
	}
	return string(out.Stdout), nil
}

// start runs argv in x.dir as c until it ends; a non-zero exit is an error. The child has no input
// and, on Unix, no terminal to ask on. The end of ctx, whose error it then returns, ends the child
// with everything it started.
func (x mixIn) start(ctx context.Context, c toolrun.Call, argv []string) (toolrun.Output, error) {
	c.Dir, c.Name, c.Args = x.dir, argv[0], argv[1:]
	c.Env = append(slices.Clip(x.env), "MISE_QUIET=1") // only Mise's own notices
	c.MaxOut, c.MaxErr, c.Scope = maxOutput, maxOutput, proctree.Session
	out, err := toolrun.Run(ctx, c)
	if err == nil && out.Code != 0 {
		err = errors.New(out.Status)
	}
	return out, err
}

// errorLine returns the line of out that says what failed: the last one that Mix marks as an error,
// else the last one with text.
func errorLine(out string) string {
	last, marked := "", ""
	for line := range strings.Lines(out) {
		if line = strings.TrimSpace(refresh.Printable(line)); line == "" {
			continue
		}
		last = line
		if strings.HasPrefix(line, "** (") {
			marked = line
		}
	}
	return cmp.Or(marked, last, "no output")
}
