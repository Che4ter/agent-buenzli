package credochanged

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/capbuf"
	"github.com/Che4ter/agent-buenzli/core/go/proctree"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrun"
)

// Limits of a run.
const (
	// maxCredoBytes caps Credo's captured stdout (unit: bytes; not measured).
	maxCredoBytes = 16 << 20
	// stderrKeep is how much of the end of stderr is kept (unit: bytes; not measured).
	stderrKeep = 64 << 10
	// stderrTail is how many characters of a failed run's stderr the opt-in log keeps (unit: characters).
	stderrTail = 500
	// killWait is how long a killed run is waited for before its pipes are closed (unit: time.Duration).
	killWait = 5 * time.Second
)

// credoRunner runs Credo on the file rel of the project root (runCredo in the binary).
type credoRunner func(ctx context.Context, root, rel string, budget time.Duration, mix mixrun.Command) ([]issue, error)

// errTimeout is a Credo run that hit its budget or that the caller ended.
var errTimeout = errors.New("credo run timed out")

// The reasons of a failedRun, as the reader sees them.
const (
	whyFailed   = "it failed"
	whyOverCap  = "output over the cap"
	whyNoReport = "it gave no report"
	whyDeps     = "dependencies missing, run mix deps.get"
)

// A failedRun is a Credo run that ended without an answer.
type failedRun struct {
	reason      string
	code        int    // the exit code
	stderr      string // the end of it
	stderrBytes int    // of all of it
}

func (e *failedRun) Error() string { return "credo run: " + e.reason }

// record is what the log says of the run. The text of stderr holds compiler output, so it needs an
// opt-in.
func (e *failedRun) record() map[string]any {
	rec := map[string]any{"reason": e.reason, "exit": e.code, "stderr_bytes": e.stderrBytes}
	if os.Getenv("BUENZLI_CREDO_LOG_STDERR") == "1" {
		rec["stderr"] = tailChars(e.stderr, stderrTail)
	}
	return rec
}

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
func unread(stderr string, issues []issue) error {
	for _, w := range unreadWarnings {
		if strings.Contains(stderr, w.text) {
			return &unreadError{w.reason}
		}
	}
	for _, i := range issues {
		if i.name() == unreadCheck {
			return &unreadError{"Credo did not read it"}
		}
	}
	return nil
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

// tail is the kept end of the stream, at most keep bytes.
func (t *tailBuffer) tail() []byte { return t.data[max(0, len(t.data)-t.keep):] }

// credoArgs is the command line of the run on the file rel.
func credoArgs(mix mixrun.Command, rel string) []string {
	return append(slices.Clone(mix.Args), "credo", "--strict", "--format", "json", "--mute-exit-status", rel)
}

// mixOutput is what a Mix run that ended by itself printed.
type mixOutput struct {
	stdout      string
	cut         bool   // stdout went over the cap
	stderr      string // the end of it
	stderrBytes int    // of all of it
	code        int
}

// runMix runs argv in root, at most budget, with its stdout captured up to stdoutCap bytes; errTimeout
// when the budget ran out or the caller's ctx ended (the run is killed: Unix the process, which Mise
// and the Elixir launcher exec into the BEAM, Windows the tree), another error when it could not start.
// A run that a Ctrl-C ended before the caller's ctx was cancelled is classified as the cancel
// (proctree.AfterExit on the caller's ctx).
func runMix(parent context.Context, root string, argv []string, budget time.Duration, stdoutCap int) (mixOutput, error) {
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
	ended := ctx.Err() != nil
	if !ended {
		proctree.AfterExit(parent, runErr, true)
		ended = parent.Err() != nil // the caller's cancel only: the budget's own clock no longer counts
	}
	if ended {
		return mixOutput{}, errTimeout
	}
	code := 0
	var exit *exec.ExitError
	if errors.As(runErr, &exit) {
		code = exit.ExitCode()
	} else if runErr != nil {
		return mixOutput{}, runErr
	}
	return mixOutput{stdout: string(stdout.Bytes()), cut: stdout.Cut(), stderr: string(stderr.tail()), stderrBytes: stderr.total, code: code}, nil
}

// runCredo runs Credo on rel in root, at most budget, and returns its issues; errTimeout when the
// budget ran out or the caller's ctx ended, a *failedRun without an answer, an *unreadError for a run
// that left the file out, another error when the run could not start.
func runCredo(ctx context.Context, root, rel string, budget time.Duration, mix mixrun.Command) ([]issue, error) {
	return runCredoCapped(ctx, root, rel, budget, mix, maxCredoBytes)
}

// runCredoCapped is runCredo with Credo's stdout captured up to stdoutCap bytes.
func runCredoCapped(ctx context.Context, root, rel string, budget time.Duration, mix mixrun.Command, stdoutCap int) ([]issue, error) {
	out, err := runMix(ctx, root, credoArgs(mix, rel), budget, stdoutCap)
	if err != nil {
		return nil, err
	}
	failed := func(reason string) error {
		return &failedRun{reason: reason, code: out.code, stderr: out.stderr, stderrBytes: out.stderrBytes}
	}
	if out.cut {
		return nil, failed(whyOverCap)
	}
	issues, found := parseIssues(out.stdout)
	switch {
	case out.code != 0 && depsMissing(out.stderr):
		return nil, failed(whyDeps)
	case out.code != 0: // its report, if there is one, is not whole
		return nil, failed(whyFailed)
	case !found:
		return nil, failed(whyNoReport)
	}
	if !strings.HasSuffix(rel, template) {
		if err := unread(out.stderr, issues); err != nil {
			return nil, err
		}
	}
	return issues, nil
}

// credoLister lists the files that the project's own Credo run reads (listCredo in the binary).
type credoLister func(ctx context.Context, root string, budget time.Duration, mix mixrun.Command) ([]string, error)

// errNoList is a listing that does not tell which files the project's own run reads.
var errNoList = errors.New("credo info gave no whole list of files")

// listCredo asks Credo which files `mix credo` reads in root, by the project's config: a file named on
// the command line, as in credoArgs, takes the place of the config's `included`. Credo leaves out of
// its answer a file that it had no time to parse, so such a list is errNoList; it can be told from the
// whole stderr only.
func listCredo(ctx context.Context, root string, budget time.Duration, mix mixrun.Command) ([]string, error) {
	out, err := runMix(ctx, root, append(slices.Clone(mix.Args), "credo", "info", "--verbose", "--format", "json"), budget, maxCredoBytes)
	if err != nil {
		return nil, err
	}
	files := parseFiles(out.stdout)
	if out.code != 0 || out.cut || len(files) == 0 || out.stderrBytes > stderrKeep || strings.Contains(out.stderr, unreadWarnings[0].text) {
		return nil, errNoList
	}
	return files, nil
}

// tailChars is the last n characters (code points) of s.
func tailChars(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[len(r)-n:])
}
