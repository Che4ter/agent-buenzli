// Package mixrun finds the command that runs Mix for a project: plain mix, or mix through Mise when
// Mise manages the project's Elixir or Erlang.
package mixrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/capbuf"
	"github.com/Che4ter/agent-buenzli/core/go/childenv"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/proctree"
)

// probeWaitDelay is how long a timed-out probe waits for pipes a grandchild still holds (unit: time.Duration).
const probeWaitDelay = 500 * time.Millisecond

// Command is how Mix runs: Runner is its name in a log ("mix" or "mise"), Args the argv before the
// Mix task.
type Command struct {
	Runner string
	Args   []string
}

// noRunner is Mise managing Elixir or Erlang for the project but unable to resolve Mix, or the
// lookup itself failing (untrusted config, timeout). A probe that failed to run names its error
// kind in msg (errkind.Of: "timeout" for a ctx that ran out or was cancelled by the caller).
type noRunner struct{ msg string }

func (e *noRunner) Error() string { return e.msg }

// probe runs one short Mise command in root with its output captured, at most timeout. A timeout
// returns context.DeadlineExceeded, a ctx cancelled by the caller context.Canceled (Mise killed in
// both cases: Unix the process, Windows the tree). A Mise that a Ctrl-C ended before the caller's
// ctx was cancelled is classified as the cancel (proctree.AfterExit on the caller's ctx); a Mise that
// fails on its own before timeout reports its exit, even with less than the grace left.
func probe(parent context.Context, root string, env []string, timeout time.Duration, name string, args ...string) (stdout []byte, code int, err error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = root
	cmd.Env = childenv.WithPWD(env, root)
	out := capbuf.New(maxProbeBytes)
	cmd.Stdout = out // captured, never inherited
	cmd.Stderr = nil
	cmd.WaitDelay = probeWaitDelay
	runErr := proctree.Run(ctx, cmd, proctree.Process)
	ended := ctx.Err() // the timeout or the caller's cancel ended the run
	if ended == nil {
		proctree.AfterExit(parent, runErr, true)
		ended = parent.Err() // the caller's cancel only: the timeout's own clock no longer counts
	}
	if ended != nil {
		return nil, -1, ended
	}
	var exit *exec.ExitError
	if errors.As(runErr, &exit) {
		return out.Bytes(), exit.ExitCode(), nil
	}
	if runErr != nil {
		return nil, -1, runErr
	}
	return out.Bytes(), 0, nil
}

// maxProbeBytes caps a probe's captured stdout (rule INPUT-03; `mise ls` and `mise which` print a few
// lines).
const maxProbeBytes = 1 << 20

// truthy is the truth value of a decoded JSON value: false, 0, "", null and an empty list or object are false.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case json.Number:
		f, err := strconv.ParseFloat(string(x), 64)
		return err != nil || f != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

// miseManagesBeam is true when the project's Mise config requests elixir or erlang. `mise ls
// --current --json elixir erlang` lists the versions the loaded config files request (installed or
// not); an empty list means Mise is used for other tools only. A failed or slow lookup (an untrusted
// config in paranoid mode, a broken config, a cold start) is a *noRunner.
func miseManagesBeam(ctx context.Context, mise, root string, env []string, timeout time.Duration) (bool, error) {
	out, code, err := probe(ctx, root, env, timeout, mise, "ls", "--current", "--json", "elixir", "erlang")
	if err != nil {
		return false, &noRunner{"mise ls: " + string(errkind.Of(err))}
	}
	if code != 0 {
		return false, &noRunner{fmt.Sprintf("mise ls: exit %d", code)}
	}
	text := string(out)
	if text == "" {
		text = "[]"
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var requested any
	if dec.Decode(&requested) != nil || dec.More() {
		return false, &noRunner{"mise ls: unreadable output"}
	}
	if m, ok := requested.(map[string]any); ok { // one key per tool
		for _, v := range m {
			if truthy(v) {
				return true, nil
			}
		}
		return false, nil
	}
	return truthy(requested), nil
}

// Resolve is the command for Mix in root. Without Mise, or with a Mise that manages no Elixir or
// Erlang for the project (Elixir from asdf, nix or the distro), it is plain `mix` from the path. When
// Mise does manage them, Mix runs through `mise exec`. A Mise that cannot resolve Mix, or a lookup
// that fails or takes longer than timeout (the cap of each Mise probe), is an error whose text names
// the step: a system Elixir from the path could compile into the project's _build. env is the
// environment of the Mise probes, nil for the process's own.
func Resolve(ctx context.Context, root string, env []string, timeout time.Duration) (Command, error) {
	plain := Command{Runner: "mix", Args: []string{"mix"}}
	mise, lookErr := exec.LookPath("mise")
	if lookErr != nil {
		return plain, nil
	}
	managed, err := miseManagesBeam(ctx, mise, root, env, timeout)
	if err != nil {
		return Command{}, err
	}
	if !managed {
		return plain, nil
	}
	_, code, err := probe(ctx, root, env, timeout, mise, "which", "mix")
	if err != nil {
		return Command{}, &noRunner{string(errkind.Of(err))}
	}
	if code != 0 {
		return Command{}, &noRunner{fmt.Sprintf("exit %d", code)}
	}
	return Command{Runner: "mise", Args: []string{mise, "exec", "--", "mix"}}, nil
}
