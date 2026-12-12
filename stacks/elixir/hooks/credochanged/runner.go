package credochanged

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// credoRunner runs one Credo call (runCredo in the binary).
type credoRunner func(ctx context.Context, root, rel string, budget time.Duration, mix mixCommand) (issues []credoIssue, ok bool, err error)

// mixCommand is how Mix runs: runner is its name in the log ("mix" or "mise"), prefix the argv
// before the Mix task.
type mixCommand struct {
	runner string
	prefix []string
}

// errTimeout is a Credo run that hit its budget.
var errTimeout = errors.New("credo run timed out")

// noRunner is Mise managing Elixir or Erlang for the project but unable to resolve Mix, or the
// lookup itself failing (untrusted config, timeout). A probe that failed to run names its error
// kind in msg (errkind.Of: "timeout" for a ctx that ran out or was cancelled by the caller).
type noRunner struct{ msg string }

func (e *noRunner) Error() string { return e.msg }

// probe runs one short Mise command in root with its output captured, at most timeout. A timeout
// returns context.DeadlineExceeded, a ctx cancelled by the caller context.Canceled (Mise killed in
// both cases: Unix the process, Windows the tree). A Mise that a Ctrl-C ended before the caller's
// ctx was cancelled is classified as the cancel (project.AfterExit on the caller's ctx); a Mise that
// fails on its own before timeout reports its exit, even with less than the grace left.
func probe(parent context.Context, root string, timeout time.Duration, name string, args ...string) (stdout []byte, code int, err error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = root
	out := &capBuffer{limit: maxProbeBytes}
	cmd.Stdout = out // captured, never inherited
	cmd.Stderr = nil
	confine(cmd)                   // the caller's process group (Unix) or a taskkill of the tree on cancel (Windows): a timeout kills Mise
	cmd.WaitDelay = probeWaitDelay // after confine, which sets the longer killWait
	runErr := cmd.Run()
	ended := ctx.Err() // the timeout or the caller's cancel ended the run
	if ended == nil {
		project.AfterExit(parent, runErr, true)
		ended = parent.Err() // the caller's cancel only: the timeout's own clock no longer counts
	}
	if ended != nil {
		return nil, -1, ended
	}
	var exit *exec.ExitError
	if errors.As(runErr, &exit) {
		return out.buf.Bytes(), exit.ExitCode(), nil
	}
	if runErr != nil {
		return nil, -1, runErr
	}
	return out.buf.Bytes(), 0, nil
}

// maxProbeBytes caps a probe's captured stdout (rule INPUT-03; `mise ls` and `mise which` print a few
// lines).
const maxProbeBytes = 1 << 20

// maxCredoBytes caps Credo's captured stdout (rule INPUT-03); a run over it is logged as "credo output
// over cap" and fails open. stderrKeep is how much of the end of stderr is kept, at least the
// stderrTail characters the opt-in log needs.
const (
	maxCredoBytes = 16 << 20
	stderrKeep    = 64 << 10
)

// capBuffer keeps the first limit bytes written to it and drops the rest (over is then true); a
// write never fails, so the child is never killed by a broken pipe.
type capBuffer struct {
	buf   bytes.Buffer
	limit int
	over  bool
}

func (c *capBuffer) Write(p []byte) (int, error) {
	if room := c.limit - c.buf.Len(); len(p) > room {
		c.over = true
		c.buf.Write(p[:max(room, 0)])
	} else {
		c.buf.Write(p)
	}
	return len(p), nil
}

// tailBuffer keeps the last keep bytes written to it and counts them all.
type tailBuffer struct {
	data  []byte
	keep  int
	total int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.total += len(p)
	t.data = append(t.data, p...)
	if n := len(t.data); n > 2*t.keep {
		t.data = append([]byte(nil), t.data[n-t.keep:]...)
	}
	return len(p), nil
}

// tail is the kept end of the stream (at most keep bytes) and whether anything before it was dropped.
func (t *tailBuffer) tail() ([]byte, bool) {
	if len(t.data) > t.keep {
		return t.data[len(t.data)-t.keep:], true
	}
	return t.data, t.total > len(t.data)
}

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
func miseManagesBeam(ctx context.Context, mise, root string, timeout time.Duration) (bool, error) {
	out, code, err := probe(ctx, root, timeout, mise, "ls", "--current", "--json", "elixir", "erlang")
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

// mixRunner is the command for Mix. Without Mise, or with a Mise that manages no
// Elixir or Erlang for the project (Elixir from asdf, nix or the distro), plain `mix` from the path.
// When Mise does manage them, Mix runs through `mise exec`, and a Mise that cannot resolve Mix within
// timeout (2 s) is a *noRunner: a system Elixir from the path could compile into the project's _build.
func mixRunner(ctx context.Context, root string, timeout time.Duration) (mixCommand, error) {
	plain := mixCommand{runner: "mix", prefix: []string{"mix"}}
	mise, lookErr := exec.LookPath("mise")
	if lookErr != nil {
		return plain, nil
	}
	managed, err := miseManagesBeam(ctx, mise, root, timeout)
	if err != nil {
		return mixCommand{}, err
	}
	if !managed {
		return plain, nil
	}
	_, code, err := probe(ctx, root, timeout, mise, "which", "mix")
	if err != nil {
		return mixCommand{}, &noRunner{string(errkind.Of(err))}
	}
	if code != 0 {
		return mixCommand{}, &noRunner{fmt.Sprintf("exit %d", code)}
	}
	return mixCommand{runner: "mise", prefix: []string{mise, "exec", "--", "mix"}}, nil
}

// runCredo runs `<mix.prefix> credo ...` for rel in root, at most budget. The issue list, or ok false
// when the run failed (logged here); errTimeout when the budget ran out (the run is killed: Unix the
// process, which Mise and the Elixir launcher exec into the BEAM, Windows the tree; the same when ctx
// is cancelled by the caller), errIssueNotObject for a report of a clean run
// whose issues list holds something other than a JSON object, another error when the run could
// not start.
func runCredo(ctx context.Context, root, rel string, budget time.Duration, mix mixCommand) (issues []credoIssue, ok bool, err error) {
	return runCredoCapped(ctx, root, rel, budget, mix, maxCredoBytes)
}

// runCredoCapped is runCredo with Credo's stdout captured up to stdoutCap bytes. A run that a
// Ctrl-C ended before the caller's ctx was cancelled is classified as the cancel (project.AfterExit
// on the caller's ctx); a run that fails on its own before the budget ran out is logged as a
// failure, even with less than the grace left.
func runCredoCapped(parent context.Context, root, rel string, budget time.Duration, mix mixCommand, stdoutCap int) (issues []credoIssue, ok bool, err error) {
	runner := mix.runner
	argv := append(append([]string(nil), mix.prefix...), "credo", "--strict", "--format", "json", "--mute-exit-status", rel)
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = root
	// No scheduler busy-wait: a short-lived BEAM otherwise burns ~60 s of CPU across all cores per
	// run on a machine shared with a running workflow.
	flags := strings.TrimSpace(os.Getenv("ERL_FLAGS") + " +sbwt none +sbwtdcpu none +sbwtdio none")
	cmd.Env = append(os.Environ(), "ERL_FLAGS="+flags)
	stdout, stderr := &capBuffer{limit: stdoutCap}, &tailBuffer{keep: stderrKeep}
	cmd.Stdout, cmd.Stderr = stdout, stderr // captured (bounded), never inherited: stdout is the response only
	confine(cmd)                            // the caller's process group (Unix: a timeout kills the BEAM, which Mise execs into) or a taskkill of the tree on cancel (Windows)
	runErr := cmd.Run()
	ended := ctx.Err() != nil // the budget ran out or the caller cancelled: the same timeout branch
	if !ended {
		project.AfterExit(parent, runErr, true)
		ended = parent.Err() != nil // the caller's cancel only: the budget's own clock no longer counts
	}
	if ended {
		return nil, false, errTimeout
	}
	code := 0
	var exit *exec.ExitError
	if errors.As(runErr, &exit) {
		code = exit.ExitCode()
	} else if runErr != nil {
		return nil, false, runErr
	}
	errRaw, cut := stderr.tail()
	errText := pycompat.UniversalNewlines(pycompat.DecodeReplace(errRaw))
	stderrBytes := len(errText)
	if cut {
		stderrBytes = stderr.total // only the end was kept: the raw byte count
	}
	if stdout.over {
		rec := map[string]any{"file": rel, "outcome": "error", "runner": runner,
			"error": "credo output over cap", "exit": code, "stderr_bytes": stderrBytes}
		if os.Getenv("BUENZLI_CREDO_LOG_STDERR") == "1" {
			rec["stderr"] = tailChars(errText, stderrTail)
		}
		logEvent(parent, rec)
		return nil, false, nil
	}
	out := pycompat.UniversalNewlines(pycompat.DecodeReplace(stdout.buf.Bytes()))
	issues, found, err := parseIssues(out)
	if !found || code != 0 { // a failed run's report is not read, so its issues are never a decode error
		rec := map[string]any{"file": rel, "outcome": "error", "runner": runner,
			"error": "credo exited nonzero", "exit": code, "stderr_bytes": stderrBytes}
		if !found {
			rec["error"] = "no credo json"
		}
		if os.Getenv("BUENZLI_CREDO_LOG_STDERR") == "1" {
			rec["stderr"] = tailChars(errText, stderrTail)
		}
		logEvent(parent, rec)
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return issues, true, nil
}

// tailChars is the last n characters (code points) of s.
func tailChars(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[len(r)-n:])
}
