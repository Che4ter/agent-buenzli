// Package credochanged is the PostToolUse hook (post_edit and post_shell) that runs Credo on the
// edited Elixir files and reports only the issues on the lines this tool call changed. A port of
// 0.4.0 stacks/elixir/hooks/credo_changed.py.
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
// reaches the hook's own stdout, which carries only the response (0.4.0 adapter._stdout_to_stderr).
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
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// The 0.4.0 numbers, kept verbatim.
const (
	// MAX_ISSUES is how many issues one file's text lists (count of issues).
	MAX_ISSUES = 12
	// STDERR_TAIL is how many characters of a failed run's stderr the opt-in log keeps (unit: characters).
	STDERR_TAIL = 500
	// defaultBudget is the Credo run's cap per file when BUENZLI_CREDO_BUDGET is unset (unit: seconds).
	defaultBudget = 60
	// lookupCap caps the changed-lines lookup of one file (unit: time.Duration).
	lookupCap = 5 * time.Second
	// lockWait is how long a busy per-project lock is waited for (unit: time.Duration).
	lockWait = 10 * time.Second
	// probeTimeout is the cap of each Mise probe (unit: time.Duration).
	probeTimeout = 2 * time.Second
	// probeWaitDelay is how long a timed-out probe waits for pipes a grandchild still holds (0.4.0
	// subprocess.run did not wait for them on POSIX; unit: time.Duration).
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
// Variables, not constants, so the unit tests can shrink them (0.4.0 monkeypatched the same names).
var (
	totalBudget = 75 * time.Second
	margin      = 15 * time.Second
)

// now is the one clock read of this package; tests replace it.
var now = func() time.Time {
	return time.Now() // TIME-01: deadlines and elapsed times of a process run are wall-clock durations, not session time
}

// runCredoFn runs one Credo call; tests replace it.
var runCredoFn = runCredo

// lockPause is the wait between two attempts on a busy lock (unit: time.Duration).
var lockPause = 200 * time.Millisecond

// errTimeout is a Credo run that hit its budget (0.4.0 subprocess.TimeoutExpired).
var errTimeout = errors.New("credo run timed out")

// noRunner is Mise managing Elixir or Erlang for the project but unable to resolve Mix, or the
// lookup itself failing (untrusted config, timeout).
type noRunner struct{ msg string }

func (e *noRunner) Error() string { return e.msg }

func logEvent(rec map[string]any) { hooklog.Event(rec, "buenzli_hooks") }

// findRoot is the nearest folder above path with a mix.exs and a lib folder (the Credo run's root;
// the setup check reads the outermost umbrella root instead, on purpose), or "".
func findRoot(path string) string {
	d := filepath.Dir(path)
	for {
		parent := filepath.Dir(d)
		if parent == d { // the filesystem root is never a Mix root (0.4.0: `while d != "/"`)
			return ""
		}
		if pycompat.IsFile(filepath.Join(d, "mix.exs")) && pycompat.IsDir(filepath.Join(d, "lib")) {
			return d
		}
		d = parent
	}
}

// probe runs one short Mise command in root with its output captured, at most timeout. A timeout
// returns context.DeadlineExceeded.
func probe(root string, timeout time.Duration, name string, args ...string) (stdout []byte, code int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = root
	out := &capBuffer{limit: maxProbeBytes}
	cmd.Stdout = out // captured, never inherited
	cmd.Stderr = nil
	confine(cmd)                   // own session or job: a timeout kills Mise and any backend it started (GO-24)
	cmd.WaitDelay = probeWaitDelay // after confine, which sets the longer killWait
	runErr := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, -1, context.DeadlineExceeded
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

// maxProbeBytes caps a probe's captured stdout (INPUT-03; `mise ls` and `mise which` print a few
// lines).
const maxProbeBytes = 1 << 20

// maxCredoBytes caps Credo's captured stdout (INPUT-03); a run over it is logged as "credo output
// over cap" and fails open. stderrKeep is how much of the end of stderr is kept, at least the
// STDERR_TAIL characters the opt-in log needs. Variables for tests.
var (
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

// errName is the error name the log carries for a failed probe (0.4.0 logged Python class names).
func errName(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "TimeoutExpired"
	}
	return "OSError"
}

// truthy is Python's bool() of a decoded JSON value.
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
func miseManagesBeam(mise, root string, timeout time.Duration) (bool, error) {
	out, code, err := probe(root, timeout, mise, "ls", "--current", "--json", "elixir", "erlang")
	if err != nil {
		return false, &noRunner{"mise ls: " + errName(err)}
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

// mixRunner is the runner name and argv prefix for Mix. Without Mise, or with a Mise that manages no
// Elixir or Erlang for the project (Elixir from asdf, nix or the distro), plain `mix` from the path.
// When Mise does manage them, Mix runs through `mise exec`, and a Mise that cannot resolve Mix within
// timeout (2 s) is a *noRunner: a system Elixir from the path could compile into the project's _build.
func mixRunner(root string, timeout time.Duration) (string, []string, error) {
	mise, lookErr := exec.LookPath("mise")
	if lookErr != nil {
		return "mix", []string{"mix"}, nil
	}
	managed, err := miseManagesBeam(mise, root, timeout)
	if err != nil {
		return "", nil, err
	}
	if !managed {
		return "mix", []string{"mix"}, nil
	}
	_, code, err := probe(root, timeout, mise, "which", "mix")
	if err != nil {
		return "", nil, &noRunner{errName(err)}
	}
	if code != 0 {
		return "", nil, &noRunner{fmt.Sprintf("exit %d", code)}
	}
	return "mise", []string{mise, "exec", "--", "mix"}, nil
}

// runCredo runs `<prefix> credo ...` for rel in root, at most budget. The issue list, or ok false
// when the run failed (logged here); errTimeout when the budget ran out (the whole process group is
// killed), another error when the run could not start.
func runCredo(root, rel string, budget time.Duration, prefix []string, runner string) (issues []any, ok bool, err error) {
	argv := append(append([]string(nil), prefix...), "credo", "--strict", "--format", "json", "--mute-exit-status", rel)
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = root
	// No scheduler busy-wait: a short-lived BEAM otherwise burns ~60 s of CPU across all cores per
	// run on a machine shared with a running workflow.
	flags := strings.TrimSpace(os.Getenv("ERL_FLAGS") + " +sbwt none +sbwtdcpu none +sbwtdio none")
	cmd.Env = append(os.Environ(), "ERL_FLAGS="+flags)
	stdout, stderr := &capBuffer{limit: maxCredoBytes}, &tailBuffer{keep: stderrKeep}
	cmd.Stdout, cmd.Stderr = stdout, stderr // captured (bounded), never inherited: stdout is the response only
	confine(cmd)                            // own session or job, so a timeout kills mise, the BEAM and anything they started
	runErr := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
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
			rec["stderr"] = tailChars(errText, STDERR_TAIL)
		}
		logEvent(rec)
		return nil, false, nil
	}
	out := pycompat.UniversalNewlines(pycompat.DecodeReplace(stdout.buf.Bytes()))
	issues, found := parseIssues(out)
	if !found || code != 0 {
		rec := map[string]any{"file": rel, "outcome": "error", "runner": runner,
			"error": "credo exited nonzero", "exit": code, "stderr_bytes": stderrBytes}
		if !found {
			rec["error"] = "no credo json"
		}
		if os.Getenv("BUENZLI_CREDO_LOG_STDERR") == "1" {
			rec["stderr"] = tailChars(errText, STDERR_TAIL)
		}
		logEvent(rec)
		return nil, false, nil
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

// pySpace is the class of Python's \s for str patterns (see mixscan.PySpace).
const pySpace = `[\t\n\v\f\r \x{1c}-\x{1f}\x{85}\p{Z}]`

var issuesStart = regexp.MustCompile(`\{` + pySpace + `*"issues"`)

// parseIssues is the `issues` list of the first JSON object in out that starts with an `issues`
// key, else found false.
func parseIssues(out string) (issues []any, found bool) {
	for _, loc := range issuesStart.FindAllStringIndex(out, -1) {
		dec := json.NewDecoder(strings.NewReader(out[loc[0]:]))
		dec.UseNumber()
		var obj map[string]any
		if dec.Decode(&obj) != nil {
			continue
		}
		if list, ok := obj["issues"].([]any); ok {
			return list, true
		}
	}
	return nil, false
}

// lastCheck is the part of an issue's check name after the last dot.
func lastCheck(issue map[string]any) string {
	v, ok := issue["check"]
	if !ok {
		return ""
	}
	s := v.(string) // a non-string check crashes like 0.4.0 (`.split` of a non-string); dispatch logs it
	return s[strings.LastIndex(s, ".")+1:]
}

// credoStr is Python's str() of a decoded JSON scalar (what an f-string prints).
func credoStr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case string:
		return x
	case json.Number:
		return string(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// render is the text for the issues on changed lines (blocking ones first, then a count of the
// rest) and whether any is blocking.
func render(mine []map[string]any, rel string) (text string, isBlocking bool) {
	var ordered []map[string]any
	for _, i := range mine {
		if blocking[lastCheck(i)] {
			ordered = append(ordered, i)
			isBlocking = true
		}
	}
	for _, i := range mine {
		if !blocking[lastCheck(i)] {
			ordered = append(ordered, i)
		}
	}
	var lines []string
	for n, i := range ordered {
		if n >= MAX_ISSUES {
			break
		}
		lines = append(lines, fmt.Sprintf("%s:%s: [%s] %s", rel, credoStr(i["line_no"]), lastCheck(i), credoStr(i["message"])))
	}
	text = strings.Join(lines, "\n")
	if len(ordered) > MAX_ISSUES {
		text += fmt.Sprintf("\n(+%d more)", len(ordered)-MAX_ISSUES)
	}
	return text, isBlocking
}

// lineOf is an issue's line number the way Python's `line_no in lines` sees it: an int, an
// integral float, or a bool (True is 1).
func lineOf(issue map[string]any) (int, bool) {
	switch x := issue["line_no"].(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case json.Number:
		if n, err := strconv.ParseInt(string(x), 10, 64); err == nil {
			return int(n), true
		}
		if f, err := strconv.ParseFloat(string(x), 64); err == nil && f == math.Trunc(f) && math.Abs(f) < 1<<31 {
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
// change lookup, the lock wait, the Mise lookups and the run all stop margin before it.
func checkFile(root string, edited model.EditedFile, budget time.Duration, deadline time.Time) *fileResult {
	t0 := now()
	stop := deadline.Add(-margin)
	rel, err := filepath.Rel(root, edited.Path)
	if err != nil {
		rel = edited.Path
	}
	if !pycompat.IsFile(edited.Path) {
		logEvent(map[string]any{"file": rel, "outcome": "error", "error": "FileNotFoundError"})
		return nil
	}
	lookup := min(lookupCap, stop.Sub(now()))
	lines, all, err := changes.ChangedLines(root, edited, max(0, lookup))
	if err != nil {
		var le *changes.LookupError
		detail := err.Error()
		if errors.As(err, &le) {
			detail = le.Detail
		}
		logEvent(map[string]any{"file": rel, "outcome": "error", "error": "ChangeLookupError", "detail": detail})
		return nil
	}
	if !all && len(lines) == 0 {
		logEvent(map[string]any{"file": rel, "outcome": "skipped", "reason": "no changed lines"})
		return nil
	}

	if err := os.MkdirAll(filepath.Join(root, "_build"), 0o777); err != nil {
		panic(err) // 0.4.0 let os.makedirs raise; the dispatch logs it and the hook fails open
	}
	lockUntil := now().Add(lockWait)
	if stop.Before(lockUntil) {
		lockUntil = stop
	}
	release, ok := acquire(filepath.Join(root, "_build", ".credo-hook.lock"), lockUntil)
	if !ok {
		logEvent(map[string]any{"file": rel, "outcome": "skipped", "reason": "lock busy"})
		return nil
	}
	defer release()
	runner, prefix, err := mixRunner(root, max(100*time.Millisecond, min(probeTimeout, stop.Sub(now()))))
	if err != nil {
		logEvent(map[string]any{"file": rel, "outcome": "skipped", "reason": "mise cannot resolve mix", "error": err.Error()})
		return nil
	}
	budget = min(budget, time.Duration(int64(stop.Sub(now()).Seconds()))*time.Second)
	if budget < time.Second {
		logEvent(map[string]any{"file": rel, "outcome": "skipped", "reason": "hook time budget"})
		return nil
	}
	issues, ok, err := runCredoFn(root, rel, budget, prefix, runner)
	if errors.Is(err, errTimeout) {
		logEvent(map[string]any{"file": rel, "outcome": "timeout", "runner": runner, "seconds": seconds(t0)})
		return nil
	}
	if err != nil {
		logEvent(map[string]any{"file": rel, "outcome": "error", "runner": runner, "error": "OSError"})
		return nil
	}
	if !ok {
		return nil
	}
	items := make([]map[string]any, len(issues))
	for n, i := range issues {
		items[n] = i.(map[string]any) // a non-object issue crashes like 0.4.0 (`.get`); dispatch logs it
	}
	mine := changes.Within(items, lines, all, lineOf)
	logEvent(map[string]any{"file": rel, "outcome": "checked", "runner": runner,
		"seconds": seconds(t0), "issues": len(mine)})
	if len(mine) == 0 {
		return nil
	}
	text, isBlocking := render(mine, rel)
	return &fileResult{text, isBlocking}
}

// seconds is the time since t0 in seconds, rounded to two places.
func seconds(t0 time.Time) float64 {
	return math.Round(now().Sub(t0).Seconds()*100) / 100
}

// acquire waits for the per-project lock until `until`: one attempt is always made, then every
// lockPause until the time is past. ok false means the lock stayed busy.
func acquire(path string, until time.Time) (release func(), ok bool) {
	for {
		release, got, err := tryLock(path)
		if err != nil {
			panic(err) // 0.4.0 let open() raise; the dispatch logs it and the hook fails open
		}
		if got {
			return release, true
		}
		if now().After(until) {
			return nil, false
		}
		time.Sleep(lockPause) // lock polling inside one hook run, not a LiveView-style poll
	}
}

// pySuffix is Python's PurePath.suffix of a file name.
func pySuffix(path string) string {
	name := filepath.Base(path)
	i := strings.LastIndex(name, ".")
	if i <= 0 || i == len(name)-1 {
		return ""
	}
	return name[i:]
}

// pyInt is Python's int(s) for a decimal string: surrounding whitespace, a sign, digits with single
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

// envBudget is BUENZLI_CREDO_BUDGET in seconds. A value that is no integer panics like 0.4.0's
// int() (a ValueError); the dispatch logs it and the hook adds nothing.
func envBudget() time.Duration {
	raw, set := os.LookupEnv("BUENZLI_CREDO_BUDGET")
	if !set {
		raw = strconv.Itoa(defaultBudget)
	}
	n, ok := pyInt(raw)
	if !ok {
		panic(fmt.Errorf("BUENZLI_CREDO_BUDGET is not an integer"))
	}
	if n > int64(math.MaxInt64/int64(time.Second)) {
		n = int64(math.MaxInt64 / int64(time.Second))
	}
	if n < -int64(math.MaxInt64/int64(time.Second)) {
		n = -int64(math.MaxInt64 / int64(time.Second))
	}
	return time.Duration(n) * time.Second
}

// explainFile reports what Handle would do for one Elixir file of the event, without taking the
// lock, creating _build or running Credo. It reads what the hook reads: the changed lines (git
// ls-files and diff, read only) and the runner (mise ls and mise which, read only).
func explainFile(rep *explain.Report, root string, edited model.EditedFile) {
	rel, err := filepath.Rel(root, edited.Path)
	if err != nil {
		rel = edited.Path
	}
	rep.Line(2, "file: %s", rel)
	rep.Line(2, "mix root: %s", root)
	if !pycompat.IsFile(edited.Path) {
		rep.Line(2, "decision: skip, the file does not exist")
		return
	}
	lines, all, err := changes.ChangedLines(root, edited, lookupCap)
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
	runner, prefix, err := mixRunner(root, probeTimeout)
	if err != nil {
		rep.Line(2, "decision: skip, mise cannot resolve mix (%s)", err.Error())
		return
	}
	rep.Line(2, "would run: %s credo --strict --format json --mute-exit-status %s (runner %s; not run by explain)",
		strings.Join(prefix, " "), rel, runner)
	rep.Line(2, "decision: report the Credo issues on those lines; blocking checks stop the edit (the size of the report is not estimated)")
}

// Handle is the hook: Credo on every Elixir file the event edited, below the project root, scoped
// to the changed lines. Blocking issues come back as Block, the rest as Context.
func Handle(_ context.Context, ev model.Event, env model.HookEnv) model.Decision {
	if ev.Kind != "post_edit" && ev.Kind != "post_shell" {
		return model.Decision{}
	}
	rep := env.Explain
	var d model.Decision
	deadline := now().Add(totalBudget)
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
		if ev.Root != "" && !pycompat.Within(ev.Root, path) {
			rep.Line(2, "file: %s: skipped, outside the project root %s", path, ev.Root)
			if rep.Enabled() {
				continue
			}
			logEvent(map[string]any{"file": path, "outcome": "skipped", "root": ev.Root,
				"reason": "outside the project root"})
			continue
		}
		root := findRoot(path)
		if rep.Enabled() {
			if root == "" {
				rep.Line(2, "file: %s: skipped, no folder with mix.exs and lib above it", path)
			} else {
				explainFile(rep, root, edited)
			}
			continue
		}
		if root == "" {
			logEvent(map[string]any{"file": filepath.Base(path), "outcome": "skipped", "reason": "no Mix root"})
			continue
		}
		if deadline.Add(-margin).Sub(now()) < time.Second {
			logEvent(map[string]any{"file": path, "outcome": "skipped", "reason": "hook time budget"})
			break
		}
		res := checkFile(root, edited, envBudget(), deadline)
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
	return d
}
