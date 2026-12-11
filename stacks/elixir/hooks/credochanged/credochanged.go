// Package credochanged is the PostToolUse hook (post_edit and post_shell) that runs Credo on the
// edited Elixir files and reports only the issues on the lines this tool call changed.
//
// The hook returns advisory context and blocking feedback (only the near-certain checks in
// blocking); the adapter owns exit codes and JSON. It fails open on any error, a busy lock or the
// time budget, and never runs for anything but .ex and .exs files. A git call that times out while
// the changed lines are looked up skips that file (logged); a file that is untracked, without a
// HEAD commit or with a failing `git diff` is checked whole.
//
// Env: BUENZLI_CREDO_BUDGET (seconds per file, default 60), BUENZLI_CREDO_LOG (append check
// outcomes, the runner and timings as JSON lines), BUENZLI_CREDO_LOG_STDERR=1 (also log the last
// 500 characters of a failed run's stderr; off by default because it holds compiler output).
//
// The Credo run and every probe capture the child's stdout and stderr: nothing a child prints
// reaches the hook's own stdout, which carries only the response.
package credochanged

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// Limits, kept as in 0.4.0.
const (
	// maxIssues is how many issues one file's text lists (count of issues).
	maxIssues = 12
	// stderrTail is how many characters of a failed run's stderr the opt-in log keeps (unit: characters).
	stderrTail = 500
	// defaultBudget is the Credo run's cap per file when BUENZLI_CREDO_BUDGET is unset (unit: seconds).
	defaultBudget = 60
	// lookupCap caps the changed-lines lookup of one file (unit: time.Duration).
	lookupCap = 5 * time.Second
	// lockWait is how long a busy per-project lock is waited for (unit: time.Duration).
	lockWait = 10 * time.Second
	// probeTimeout is the cap of each Mise probe (unit: time.Duration).
	probeTimeout = 2 * time.Second
	// probeWaitDelay is how long a timed-out probe waits for pipes a grandchild still holds (unit: time.Duration).
	probeWaitDelay = 500 * time.Millisecond
	// killWait is how long a killed run is waited for before its pipes are closed (unit: time.Duration).
	killWait = 5 * time.Second
)

// blocking are the checks whose issues block an edit.
var blocking = map[string]bool{"NoSystemClock": true, "UnboundedIdParse": true, "NoRawErrorInLogger": true,
	"NoCatchAllWithElse": true, "CatchAllElse": true}

// skipParts are path parts of generated or vendored code.
var skipParts = []string{"/deps/", "/_build/", "/node_modules/", "/.elixir_ls/", "/priv/static/"}

// totalBudget is the time for all files of one call (a Codex patch can name many); margin is the
// time kept free at the end of the deadline for killing a run and reaping it: every wait before
// Credo (lock, change lookup, Mise) and the Credo budget stop margin before the deadline.
const (
	totalBudget = 75 * time.Second
	margin      = 15 * time.Second
)

// lockPause is the wait between two attempts on a busy lock (unit: time.Duration).
const lockPause = 200 * time.Millisecond

// credoRunner runs one Credo call (runCredo in the binary).
type credoRunner func(ctx context.Context, root, rel string, budget time.Duration, mix mixCommand) (issues []credoIssue, ok bool, err error)

// mixCommand is how Mix runs: runner is its name in the log ("mix" or "mise"), prefix the argv
// before the Mix task.
type mixCommand struct {
	runner string
	prefix []string
}

// hook is the clock, the Credo runner and the time budget of one hook run. The zero hook is the
// binary's; the unit tests set fields (a fake clock, a stub run, a shrunk budget).
type hook struct {
	clock    func() time.Time // nil = time.Now
	runCredo credoRunner      // nil = runCredo
	total    time.Duration    // the time for all files; 0 = totalBudget
	margin   time.Duration    // the time kept free at the end; 0 = margin
}

// now is the one clock read of this package.
func (h hook) now() time.Time {
	if h.clock != nil {
		return h.clock()
	}
	return time.Now() // TIME-01: deadlines and elapsed times of a process run are wall-clock durations, not session time
}

func (h hook) credo() credoRunner {
	if h.runCredo != nil {
		return h.runCredo
	}
	return runCredo
}

func (h hook) budgets() (total, free time.Duration) {
	total, free = totalBudget, margin
	if h.total > 0 {
		total = h.total
	}
	if h.margin > 0 {
		free = h.margin
	}
	return total, free
}

// errTimeout is a Credo run that hit its budget.
var errTimeout = errors.New("credo run timed out")

// noRunner is Mise managing Elixir or Erlang for the project but unable to resolve Mix, or the
// lookup itself failing (untrusted config, timeout). A probe that failed to run names its error
// kind in msg (errkind.Of: "timeout" for a ctx that ran out or was cancelled by the caller).
type noRunner struct{ msg string }

func (e *noRunner) Error() string { return e.msg }

func logEvent(ctx context.Context, rec map[string]any) { hooklog.Event(ctx, rec, "buenzli_hooks") }

// findRoot is the nearest folder above path with a mix.exs and a lib folder (the Credo run's root;
// the setup check reads the outermost umbrella root instead, on purpose), or "".
func findRoot(path string) string {
	d := filepath.Dir(path)
	for {
		parent := filepath.Dir(d)
		if parent == d { // the filesystem root is never a Mix root
			return ""
		}
		if fileio.IsFile(filepath.Join(d, "mix.exs")) && fileio.IsDir(filepath.Join(d, "lib")) {
			return d
		}
		d = parent
	}
}

// probe runs one short Mise command in root with its output captured, at most timeout. A timeout
// returns context.DeadlineExceeded, a ctx cancelled by the caller context.Canceled (Mise killed in
// both cases: Unix the process, Windows the tree).
func probe(ctx context.Context, root string, timeout time.Duration, name string, args ...string) (stdout []byte, code int, err error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = root
	out := &capBuffer{limit: maxProbeBytes}
	cmd.Stdout = out // captured, never inherited
	cmd.Stderr = nil
	confine(cmd)                   // the caller's process group (Unix) or a taskkill of the tree on cancel (Windows): a timeout kills Mise
	cmd.WaitDelay = probeWaitDelay // after confine, which sets the longer killWait
	runErr := cmd.Run()
	if err := ctx.Err(); err != nil {
		return nil, -1, err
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

// runCredoCapped is runCredo with Credo's stdout captured up to stdoutCap bytes.
func runCredoCapped(ctx context.Context, root, rel string, budget time.Duration, mix mixCommand, stdoutCap int) (issues []credoIssue, ok bool, err error) {
	runner := mix.runner
	argv := append(append([]string(nil), mix.prefix...), "credo", "--strict", "--format", "json", "--mute-exit-status", rel)
	ctx, cancel := context.WithTimeout(ctx, budget)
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
	if ctx.Err() != nil { // the budget ran out or the caller cancelled: the same timeout branch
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
		logEvent(ctx, rec)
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
		logEvent(ctx, rec)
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

// pySpace is the Unicode white-space class of the patterns (see mixscan.PySpace).
const pySpace = `[\t\n\v\f\r \x{1c}-\x{1f}\x{85}\p{Z}]`

var issuesStart = regexp.MustCompile(`\{` + pySpace + `*"issues"`)

// credoIssue is one issue of a Credo report: the fields the hook reads, each in its raw JSON form
// (nil when absent). Credo writes `line_no` as an integer and `check` and `message` as strings,
// but the hook reads every field leniently (lineOf, checkName, credoText), so a field of another
// type is never a decode error. `filename` is not read: the report is of the one file Credo ran on.
type credoIssue struct {
	LineNo  json.RawMessage
	Check   json.RawMessage
	Message json.RawMessage
}

// parseIssues is the `issues` list of the first JSON object in out that starts with an `issues`
// key and holds a list there, else found false. err is errIssueNotObject when that list holds
// something other than a JSON object.
func parseIssues(out string) (issues []credoIssue, found bool, err error) {
	for _, loc := range issuesStart.FindAllStringIndex(out, -1) {
		var obj map[string]json.RawMessage
		if json.NewDecoder(strings.NewReader(out[loc[0]:])).Decode(&obj) != nil {
			continue
		}
		var list []json.RawMessage
		if raw := obj["issues"]; len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &list) != nil {
			continue
		}
		issues = make([]credoIssue, len(list))
		for n, raw := range list {
			if issues[n], err = newIssue(raw); err != nil {
				return nil, true, err
			}
		}
		return issues, true, nil
	}
	return nil, false, nil
}

// newIssue is the issue of one JSON object (keys match exactly, the last of a repeated key wins), or
// errIssueNotObject.
func newIssue(raw json.RawMessage) (credoIssue, error) {
	var fields map[string]json.RawMessage
	if raw[0] != '{' || json.Unmarshal(raw, &fields) != nil {
		return credoIssue{}, errIssueNotObject
	}
	return credoIssue{LineNo: fields["line_no"], Check: fields["check"], Message: fields["message"]}, nil
}

// checkName is the part of an issue's check name after the last dot ("" when absent). A present
// check that is not a JSON string is errCheckNotString; the hook asks only for the issues it reports.
func (i credoIssue) checkName() (string, error) {
	if i.Check == nil {
		return "", nil
	}
	var s string
	if i.Check[0] != '"' || json.Unmarshal(i.Check, &s) != nil {
		return "", errCheckNotString
	}
	return s[strings.LastIndex(s, ".")+1:], nil
}

// credoText is the text of a raw JSON value in the report line: a string unquoted, a number as
// written, null and an absent field as None, booleans as True and False, a list or an object as
// compact JSON with sorted keys (kept byte-identical with 0.4.0 output, tests pin it).
func credoText(raw json.RawMessage) string {
	switch {
	case raw == nil || string(raw) == "null":
		return "None"
	case string(raw) == "true":
		return "True"
	case string(raw) == "false":
		return "False"
	case raw[0] == '"':
		var s string
		_ = json.Unmarshal(raw, &s) // valid: the report decoded
		return s
	case raw[0] == '{' || raw[0] == '[':
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		_ = dec.Decode(&v) // valid: the report decoded
		b, _ := json.Marshal(v)
		return string(b)
	}
	return string(raw) // a number, as written
}

// reported is an issue on a changed line with its check name.
type reported struct {
	credoIssue
	check string
}

// render is the text for the issues on changed lines (blocking ones first, then a count of the
// rest) and whether any is blocking, or errCheckNotString when one of them has a check that is
// not a string.
func render(mine []credoIssue, rel string) (text string, isBlocking bool, err error) {
	var first, rest []reported
	for _, i := range mine {
		check, err := i.checkName()
		if err != nil {
			return "", false, err
		}
		if blocking[check] {
			first = append(first, reported{i, check})
		} else {
			rest = append(rest, reported{i, check})
		}
	}
	ordered := append(first, rest...)
	var lines []string
	for _, i := range ordered[:min(len(ordered), maxIssues)] {
		lines = append(lines, fmt.Sprintf("%s:%s: [%s] %s", rel, credoText(i.LineNo), i.check, credoText(i.Message)))
	}
	text = strings.Join(lines, "\n")
	if len(ordered) > maxIssues {
		text += fmt.Sprintf("\n(+%d more)", len(ordered)-maxIssues)
	}
	return text, len(first) > 0, nil
}

// lineOf is an issue's line number as the changed-line lookup counts it: an integer, an integral
// float, or a boolean (true is 1).
func lineOf(issue credoIssue) (int, bool) {
	switch raw := string(issue.LineNo); {
	case raw == "true":
		return 1, true
	case raw == "false":
		return 0, true
	case raw == "" || raw[0] == '"' || raw[0] == '{' || raw[0] == '[' || raw == "null":
		return 0, false
	default: // a number, as written
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return int(n), true
		}
		if f, err := strconv.ParseFloat(raw, 64); err == nil && f == math.Trunc(f) && math.Abs(f) < 1<<31 {
			return int(f), true
		}
	}
	return 0, false
}

// fileResult is what one checked file adds to the decision.
type fileResult struct {
	text     string
	blocking bool
}

// checkFile is the result for one edited Elixir file, or nil (nothing to report, skipped or failed
// open; the reason is in the log). budget caps the Credo run; deadline bounds the whole file: the
// change lookup, the lock wait, the Mise lookups and the run all stop margin before it. The error
// is a _build folder or lock file that cannot be made or opened, a Credo issue that is no JSON
// object, or a reported issue whose check is no JSON string; Handle returns it and the dispatch logs it. ctx is the parent of every child (git, Mise,
// Credo); the budget arithmetic stays on now and deadline.
func (h hook) checkFile(ctx context.Context, root string, edited model.EditedFile, budget time.Duration, deadline time.Time) (*fileResult, error) {
	t0 := h.now()
	_, free := h.budgets()
	stop := deadline.Add(-free)
	rel, err := filepath.Rel(root, edited.Path)
	if err != nil {
		rel = edited.Path
	}
	if !fileio.IsFile(edited.Path) {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "error", "error": string(errkind.NotFound)})
		return nil, nil
	}
	lines, all, found := h.changedLines(ctx, root, rel, edited, stop)
	if !found {
		return nil, nil
	}

	if err := os.MkdirAll(filepath.Join(root, "_build"), 0o777); err != nil {
		return nil, err
	}
	lockUntil := h.now().Add(lockWait)
	if stop.Before(lockUntil) {
		lockUntil = stop
	}
	release, ok, err := h.acquire(ctx, filepath.Join(root, "_build", ".credo-hook.lock"), lockUntil)
	if err != nil {
		return nil, err
	}
	if !ok && ctx.Err() != nil { // cancelled while waiting: the timeout branch of a Credo run (no runner chosen yet)
		logEvent(ctx, map[string]any{"file": rel, "outcome": "timeout", "seconds": h.seconds(t0)})
		return nil, nil
	}
	if !ok {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "skipped", "reason": "lock busy"})
		return nil, nil
	}
	defer release()
	mix, err := mixRunner(ctx, root, max(100*time.Millisecond, min(probeTimeout, stop.Sub(h.now()))))
	if err != nil {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "skipped", "reason": "mise cannot resolve mix", "error": err.Error()})
		return nil, nil
	}
	budget = min(budget, time.Duration(int64(stop.Sub(h.now()).Seconds()))*time.Second)
	if budget < time.Second {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "skipped", "reason": "hook time budget"})
		return nil, nil
	}
	runner := mix.runner
	issues, ok, err := h.credo()(ctx, root, rel, budget, mix)
	if errors.Is(err, errTimeout) {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "timeout", "runner": runner, "seconds": h.seconds(t0)})
		return nil, nil
	}
	if errors.Is(err, errIssueNotObject) {
		return nil, err
	}
	if err != nil {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "error", "runner": runner, "error": string(errkind.Of(err))})
		return nil, nil
	}
	if !ok {
		return nil, nil
	}
	mine := onChangedLines(issues, lines, all)
	logEvent(ctx, map[string]any{"file": rel, "outcome": "checked", "runner": runner,
		"seconds": h.seconds(t0), "issues": len(mine)})
	if len(mine) == 0 {
		return nil, nil
	}
	text, isBlocking, err := render(mine, rel)
	if err != nil {
		return nil, err
	}
	return &fileResult{text, isBlocking}, nil
}

// onChangedLines is the issues on a changed line (all of them when all is true); an issue with no
// line number is kept only for the whole file.
func onChangedLines(issues []credoIssue, lines map[int]bool, all bool) []credoIssue {
	if all {
		return issues
	}
	var out []credoIssue
	for _, is := range issues {
		if n, has := lineOf(is); has && lines[n] {
			out = append(out, is)
		}
	}
	return out
}

// changedLines is the changed lines of the edited file (all: the whole file counts), looked up
// with what is left before stop (at most lookupCap). found is false, and the reason logged, when
// the lookup failed or nothing changed.
func (h hook) changedLines(ctx context.Context, root, rel string, edited model.EditedFile, stop time.Time) (lines map[int]bool, all, found bool) {
	lookup := min(lookupCap, stop.Sub(h.now()))
	lines, all, err := changes.ChangedLines(ctx, root, edited, max(0, lookup))
	if err != nil {
		var le *changes.LookupError
		detail := err.Error()
		if errors.As(err, &le) {
			detail = le.Detail
		}
		logEvent(ctx, map[string]any{"file": rel, "outcome": "error", "error": string(errkind.Of(err)), "detail": detail})
		return nil, false, false
	}
	if !all && len(lines) == 0 {
		logEvent(ctx, map[string]any{"file": rel, "outcome": "skipped", "reason": "no changed lines"})
		return nil, false, false
	}
	return lines, all, true
}

// errIssueNotObject is a Credo report whose issues list holds something other than a JSON object.
var errIssueNotObject = errkind.New(errkind.Decode, "credo issue is not a JSON object")

// errCheckNotString is a reported Credo issue whose "check" is not a JSON string.
var errCheckNotString = errkind.New(errkind.Decode, "credo issue check is not a string")

// seconds is the time since t0 in seconds, rounded to two places.
func (h hook) seconds(t0 time.Time) float64 {
	return math.Round(h.now().Sub(t0).Seconds()*100) / 100
}

// acquire waits for the per-project lock until `until` or until ctx is cancelled (a signal to the
// binary): one attempt is always made, then one every lockPause until the time is past. ok false
// means the lock stayed busy or the wait was cancelled (ctx.Err tells them apart); the error is a
// lock file that cannot be opened.
func (h hook) acquire(ctx context.Context, path string, until time.Time) (release func(), ok bool, err error) {
	tick := time.NewTicker(lockPause) // lock polling inside one hook run, not a LiveView-style poll
	defer tick.Stop()
	for {
		release, got, err := tryLock(path)
		if err != nil {
			return nil, false, err
		}
		if got {
			return release, true, nil
		}
		if h.now().After(until) {
			return nil, false, nil
		}
		select {
		case <-ctx.Done():
			return nil, false, nil
		case <-tick.C:
		}
	}
}

// pySuffix is the suffix of a file name: from its last dot; "" for a name with no dot, a leading dot only or a trailing dot.
func pySuffix(path string) string {
	name := filepath.Base(path)
	i := strings.LastIndex(name, ".")
	if i <= 0 || i == len(name)-1 {
		return ""
	}
	return name[i:]
}

// pyInt parses a decimal integer: surrounding whitespace, a sign, digits with single
// underscores between them.
func pyInt(s string) (int64, bool) {
	s = strings.TrimFunc(s, func(r rune) bool {
		return r == ' ' || (r >= '\t' && r <= '\r') || (r >= 0x1c && r <= 0x1f) || r == 0x85 || r == 0xa0
	})
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	if s == "" || s[0] == '_' || s[len(s)-1] == '_' || strings.Contains(s, "__") {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(s, "_", ""), 10, 64)
	if err != nil || strings.HasPrefix(strings.ReplaceAll(s, "_", ""), "+") || strings.HasPrefix(strings.ReplaceAll(s, "_", ""), "-") {
		return 0, false
	}
	if neg {
		n = -n
	}
	return n, true
}

// envBudget is BUENZLI_CREDO_BUDGET in seconds. A value that is no integer is errBudgetNotInteger;
// Handle returns it, the dispatch logs it and the hook adds nothing.
func envBudget() (time.Duration, error) {
	raw, set := os.LookupEnv("BUENZLI_CREDO_BUDGET")
	if !set {
		raw = strconv.Itoa(defaultBudget)
	}
	n, ok := pyInt(raw)
	if !ok {
		return 0, errBudgetNotInteger
	}
	if n > int64(math.MaxInt64/int64(time.Second)) {
		n = int64(math.MaxInt64 / int64(time.Second))
	}
	if n < -int64(math.MaxInt64/int64(time.Second)) {
		n = -int64(math.MaxInt64 / int64(time.Second))
	}
	return time.Duration(n) * time.Second, nil
}

// errBudgetNotInteger is a BUENZLI_CREDO_BUDGET that is no integer.
var errBudgetNotInteger = errors.New("BUENZLI_CREDO_BUDGET is not an integer")

// explainFile reports what Handle would do for one Elixir file of the event, without taking the
// lock, creating _build or running Credo. It reads what the hook reads: the changed lines (git
// ls-files and diff, read only) and the runner (mise ls and mise which, read only).
func explainFile(ctx context.Context, rep *explain.Report, root string, edited model.EditedFile) {
	rel, err := filepath.Rel(root, edited.Path)
	if err != nil {
		rel = edited.Path
	}
	rep.Line(2, "file: %s", rel)
	rep.Line(2, "mix root: %s", root)
	if !fileio.IsFile(edited.Path) {
		rep.Line(2, "decision: skip, the file does not exist")
		return
	}
	lines, all, err := changes.ChangedLines(ctx, root, edited, lookupCap)
	if err != nil {
		var le *changes.LookupError
		detail := err.Error()
		if errors.As(err, &le) {
			detail = le.Detail
		}
		rep.Line(2, "decision: skip, the changed lines cannot be read (%s)", detail)
		return
	}
	source := "the diff against HEAD"
	if !edited.ByDiff {
		source = "the new text of the edit"
	}
	switch {
	case all:
		rep.Line(2, "changed lines: whole file (%s gives none: untracked file, no HEAD commit or git failed)", source)
	case len(lines) == 0:
		rep.Line(2, "changed lines: none (of %s)", source)
		rep.Line(2, "decision: skip, no changed lines")
		return
	default:
		nums := make([]int, 0, len(lines))
		for n := range lines {
			nums = append(nums, n)
		}
		slices.Sort(nums)
		text := make([]string, len(nums))
		for i, n := range nums {
			text[i] = strconv.Itoa(n)
		}
		rep.Line(2, "changed lines: %s (of %s)", strings.Join(text, ", "), source)
	}
	mix, err := mixRunner(ctx, root, probeTimeout)
	if err != nil {
		rep.Line(2, "decision: skip, mise cannot resolve mix (%s)", err.Error())
		return
	}
	rep.Line(2, "would run: %s credo --strict --format json --mute-exit-status %s (runner %s; not run by explain)",
		strings.Join(mix.prefix, " "), rel, mix.runner)
	rep.Line(2, "decision: report the Credo issues on those lines; blocking checks stop the edit (the size of the report is not estimated)")
}

// Handle is the hook: Credo on every Elixir file the event edited, below the project root, scoped
// to the changed lines. Blocking issues come back as Block, the rest as Context.
func Handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	return hook{}.handle(ctx, ev, env)
}

func (h hook) handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	if ev.Kind != model.PostEdit && ev.Kind != model.PostShell {
		return model.Decision{}, nil
	}
	rep := env.Explain
	var d model.Decision
	total, free := h.budgets()
	deadline := h.now().Add(total)
	for _, edited := range ev.Edits {
		path := edited.Path
		if s := pySuffix(path); s != ".ex" && s != ".exs" {
			rep.Line(2, "file: %s: skipped, not an .ex or .exs file", path)
			continue
		}
		slash := filepath.ToSlash(path)
		skip := false
		for _, p := range skipParts {
			skip = skip || strings.Contains(slash, p)
		}
		if skip {
			rep.Line(2, "file: %s: skipped, generated or vendored code", path)
			continue
		}
		if ev.Root != "" && !fileio.Within(ev.Root, path) {
			rep.Line(2, "file: %s: skipped, outside the project root %s", path, ev.Root)
			if rep.Enabled() {
				continue
			}
			logEvent(ctx, map[string]any{"file": path, "outcome": "skipped", "root": ev.Root,
				"reason": "outside the project root"})
			continue
		}
		root := findRoot(path)
		if rep.Enabled() {
			if root == "" {
				rep.Line(2, "file: %s: skipped, no folder with mix.exs and lib above it", path)
			} else {
				explainFile(ctx, rep, root, edited)
			}
			continue
		}
		if root == "" {
			logEvent(ctx, map[string]any{"file": filepath.Base(path), "outcome": "skipped", "reason": "no Mix root"})
			continue
		}
		if deadline.Add(-free).Sub(h.now()) < time.Second {
			logEvent(ctx, map[string]any{"file": path, "outcome": "skipped", "reason": "hook time budget"})
			break
		}
		budget, err := envBudget()
		if err != nil {
			return model.Decision{}, err
		}
		res, err := h.checkFile(ctx, root, edited, budget, deadline)
		if err != nil {
			return model.Decision{}, err
		}
		if res == nil {
			continue
		}
		if res.blocking {
			d.Block = append(d.Block, "Credo (blocking checks) on the lines you just changed; fix before "+
				"continuing:\n"+res.text)
		} else {
			d.Context = append(d.Context, "Credo on the lines you just changed (advisory; `mix credo --strict` "+
				"is the gate, see .claude/rules/digest.md):\n"+res.text)
		}
	}
	return d, nil
}
