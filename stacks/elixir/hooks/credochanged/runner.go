package credochanged

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/capbuf"
	"github.com/Che4ter/agent-buenzli/core/go/proctree"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrun"
)

// credoRunner runs one Credo call (runCredo in the binary).
type credoRunner func(ctx context.Context, root, rel string, budget time.Duration, mix mixrun.Command) (issues []credoIssue, err error)

// errTimeout is a Credo run that hit its budget.
var errTimeout = errors.New("credo run timed out")

// The other ways a run checks nothing; runCredoCapped has logged each of them.
var (
	errFailed      = errors.New("credo run failed")
	errOverCap     = errors.New("credo output over cap")
	errNoReport    = errors.New("no credo json")
	errDepsMissing = errors.New("mix dependencies are missing")
)

// depsMissing reports whether the stderr of a failed run says that Mix stopped on dependencies
// that are not fetched (elixir 1.20.5, Mix.Dep.format_status/1 and Mix.Tasks.Deps.Loadpaths:
// the fixes that fetch are written `run "mix deps.get"`, with MIX_ENV in front outside dev).
func depsMissing(stderr string) bool {
	return strings.Contains(stderr, "Can't continue due to errors on dependencies") &&
		strings.Contains(stderr, `mix deps.get"`)
}

// unreadError is a Credo run that left the file out: no check saw it, so its empty report says
// nothing about the file. reason is the text for the reader.
type unreadError struct{ reason string }

func (e *unreadError) Error() string { return "credo did not read the file: " + e.reason }

// unreadCheck is the package's check that reports a file Credo left out.
const unreadCheck = "UnreadSourceFile"

// unreadWarnings are the warnings Credo prints on stderr when it leaves files out, with exit 0 and
// an empty report (credo 1.7.19, Credo.CLI.Output; the fixture test credo_changed_test.sh pins them
// against the locked version).
var unreadWarnings = [...]struct{ text, reason string }{
	{"Some source files were not parsed in the time allotted", "parse timeout"},
	{"Some source files could not be parsed correctly and are excluded", "it does not parse"},
}

// unread is the *unreadError of a run on one file with the warnings stderr and the report issues,
// or nil when Credo read the file. The warning names the reason; the check's issue alone (a Credo
// that words the warning differently) does not.
func unread(stderr string, issues []credoIssue) error {
	for _, w := range unreadWarnings {
		if strings.Contains(stderr, w.text) {
			return &unreadError{w.reason}
		}
	}
	for _, i := range issues {
		if check, _ := i.checkName(); check == unreadCheck { // "" for a check that is no string
			return &unreadError{"Credo did not read it"}
		}
	}
	return nil
}

// maxCredoBytes caps Credo's captured stdout (rule INPUT-03); a run over it is logged as "credo output
// over cap" and fails open. stderrKeep is how much of the end of stderr is kept, at least the
// stderrTail characters the opt-in log needs.
const (
	maxCredoBytes = 16 << 20
	stderrKeep    = 64 << 10
)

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

// runCredo runs `<mix.Args> credo ...` for rel in root, at most budget. The issue list, or
// errFailed, errDepsMissing, errOverCap or errNoReport when the run checked nothing (logged here);
// errTimeout when the budget ran out (the run is killed: Unix the
// process, which Mise and the Elixir launcher exec into the BEAM, Windows the tree; the same when ctx
// is cancelled by the caller), errIssueNotObject for a report of a clean run
// whose issues list holds something other than a JSON object, an *unreadError for a clean run that
// left the file out, another error when the run could not start.
func runCredo(ctx context.Context, root, rel string, budget time.Duration, mix mixrun.Command) (issues []credoIssue, err error) {
	return runCredoCapped(ctx, root, rel, budget, mix, maxCredoBytes)
}

// runCredoCapped is runCredo with Credo's stdout captured up to stdoutCap bytes. A run that a
// Ctrl-C ended before the caller's ctx was cancelled is classified as the cancel (proctree.AfterExit
// on the caller's ctx); a run that fails on its own before the budget ran out is logged as a
// failure, even with less than the grace left.
func runCredoCapped(parent context.Context, root, rel string, budget time.Duration, mix mixrun.Command, stdoutCap int) (issues []credoIssue, err error) {
	runner := mix.Runner
	argv := append(append([]string(nil), mix.Args...), "credo", "--strict", "--format", "json", "--mute-exit-status", rel)
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = root
	// No scheduler busy-wait: a short-lived BEAM otherwise burns ~60 s of CPU across all cores per
	// run on a machine shared with a running workflow.
	flags := strings.TrimSpace(os.Getenv("ERL_FLAGS") + " +sbwt none +sbwtdcpu none +sbwtdio none")
	// root is the user's folder, and the hook writes nothing there: `mise exec` else installs each
	// missing tool and, with Mise's lockfile setting, rewrites mise.lock
	// (https://mise.jdx.dev/configuration/settings.html, exec_auto_install, read 2026-12-24), and a
	// BEAM that outlives a killed hook writes erl_crash.dump, which it does not attempt with a size
	// of 0 (https://www.erlang.org/doc/apps/erts/erl_cmd.html, ERL_CRASH_DUMP_BYTES, read 2026-12-25).
	cmd.Env = append(cmd.Environ(), "ERL_FLAGS="+flags, // Environ, after Dir: it sets PWD to root
		"MISE_EXEC_AUTO_INSTALL=false", "ERL_CRASH_DUMP_BYTES=0")
	stdout, stderr := capbuf.New(stdoutCap), &tailBuffer{keep: stderrKeep}
	cmd.Stdout, cmd.Stderr = stdout, stderr // captured (bounded), never inherited: stdout is the response only
	cmd.WaitDelay = killWait
	runErr := proctree.Run(ctx, cmd, proctree.Process)
	ended := ctx.Err() != nil // the budget ran out or the caller cancelled: the same timeout branch
	if !ended {
		proctree.AfterExit(parent, runErr, true)
		ended = parent.Err() != nil // the caller's cancel only: the budget's own clock no longer counts
	}
	if ended {
		return nil, errTimeout
	}
	code := 0
	var exit *exec.ExitError
	if errors.As(runErr, &exit) {
		code = exit.ExitCode()
	} else if runErr != nil {
		return nil, runErr
	}
	errRaw, cut := stderr.tail()
	errText := pycompat.UniversalNewlines(pycompat.DecodeReplace(errRaw))
	stderrBytes := len(errText)
	if cut {
		stderrBytes = stderr.total // only the end was kept: the raw byte count
	}
	if stdout.Cut() {
		rec := map[string]any{"file": rel, "outcome": "error", "runner": runner,
			"error": "credo output over cap", "exit": code, "stderr_bytes": stderrBytes}
		if os.Getenv("BUENZLI_CREDO_LOG_STDERR") == "1" {
			rec["stderr"] = tailChars(errText, stderrTail)
		}
		logEvent(parent, rec)
		return nil, errOverCap
	}
	out := pycompat.UniversalNewlines(pycompat.DecodeReplace(stdout.Bytes()))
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
		switch {
		case code != 0 && depsMissing(errText):
			return nil, errDepsMissing
		case code != 0:
			return nil, errFailed
		}
		return nil, errNoReport
	}
	if err != nil {
		return nil, err
	}
	if !isTemplate(rel) {
		if err := unread(errText, issues); err != nil {
			return nil, err
		}
	}
	return issues, nil
}

// tailChars is the last n characters (code points) of s.
func tailChars(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[len(r)-n:])
}
