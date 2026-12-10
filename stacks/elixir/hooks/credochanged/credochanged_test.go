package credochanged

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

func issue(check string, line int, msg string) map[string]any {
	return map[string]any{"check": "Elixir.Buenzli.Credo." + check, "line_no": json.Number(strconv.Itoa(line)), "message": msg}
}

func many(check string, from, to int) []map[string]any {
	var out []map[string]any
	for n := from; n < to; n++ {
		out = append(out, issue(check, n, "m"))
	}
	return out
}

// --- pure parts ---

func TestJsonAfterNoiseWithBraces(t *testing.T) {
	out := "warning {oops} text\n{\"issues\":[{\"line_no\":3,\"check\":\"X\"}],\"n\":1}\ntrailing {"
	issues, found := parseIssues(out)
	if !found || len(issues) != 1 || issues[0].(map[string]any)["check"] != "X" {
		t.Fatalf("got %v %v", issues, found)
	}
}

func TestSkipsABraceThatIsNotTheReport(t *testing.T) {
	issues, found := parseIssues("{\"note\": 1}\n{\n  \"issues\": []\n}")
	if !found || len(issues) != 0 {
		t.Fatalf("got %v %v", issues, found)
	}
}

func TestNoReportIsNone(t *testing.T) {
	if _, found := parseIssues("** (Mix) crashed {"); found {
		t.Fatal("found a report")
	}
}

func TestBlockingIssueIsNeverCutFromTheText(t *testing.T) {
	mine := append(many("Other", 1, 30), issue("NoSystemClock", 99, "clock"))
	text, isBlocking := render(mine, "lib/a.ex")
	lines := strings.Split(text, "\n")
	if !isBlocking || !strings.Contains(lines[0], "[NoSystemClock]") || !strings.HasPrefix(lines[len(lines)-1], "(+") {
		t.Fatalf("blocking=%v text=%q", isBlocking, text)
	}
}

func TestRenderCutsAfter12(t *testing.T) {
	text, isBlocking := render(many("Other", 1, 20), "lib/a.ex")
	lines := strings.Split(text, "\n")
	if isBlocking || len(lines) != 13 || lines[12] != "(+7 more)" {
		t.Fatalf("blocking=%v lines=%d last=%q", isBlocking, len(lines), lines[len(lines)-1])
	}
}

func TestAdvisoryOnly(t *testing.T) {
	text, isBlocking := render([]map[string]any{issue("Other", 1, "m")}, "lib/a.ex")
	if text != "lib/a.ex:1: [Other] m" || isBlocking {
		t.Fatalf("%q %v", text, isBlocking)
	}
}

func TestRenderPrintsMissingValuesLikePython(t *testing.T) {
	text, _ := render([]map[string]any{{"check": "A.B"}}, "x.ex")
	if text != "x.ex:None: [B] None" {
		t.Fatalf("%q", text)
	}
}

func TestLineOfAcceptsWhatPythonInAcceptsAsAnInt(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want int
		ok   bool
	}{{json.Number("3"), 3, true}, {json.Number("3.0"), 3, true}, {json.Number("3.5"), 0, false},
		{true, 1, true}, {"3", 0, false}, {nil, 0, false}} {
		if n, ok := lineOf(map[string]any{"line_no": tc.v}); n != tc.want || ok != tc.ok {
			t.Errorf("%v: got %d %v", tc.v, n, ok)
		}
	}
}

func TestPyIntAndEnvBudget(t *testing.T) {
	for in, want := range map[string]int64{"60": 60, " 7 ": 7, "+5": 5, "-3": -3, "1_000": 1000} {
		if n, ok := pyInt(in); !ok || n != want {
			t.Errorf("%q: %d %v", in, n, ok)
		}
	}
	for _, in := range []string{"", "abc", "1.5", "_1", "1_", "1__0", "+-5", "--5", "0x10"} {
		if _, ok := pyInt(in); ok {
			t.Errorf("%q parsed", in)
		}
	}
	t.Setenv("BUENZLI_CREDO_BUDGET", "abc")
	defer func() {
		if recover() == nil {
			t.Fatal("a bad budget did not panic like int()")
		}
	}()
	envBudget()
}

func TestPySuffixAndWithin(t *testing.T) {
	for in, want := range map[string]string{"a.ex": ".ex", "a.b.exs": ".exs", ".ex": "", "a.": "", "a": ""} {
		if got := pySuffix(filepath.Join("lib", in)); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	root := filepath.FromSlash("/p/lib")
	if !pycompat.Within(root, filepath.FromSlash("/p/lib/a.ex")) || pycompat.Within(root, filepath.FromSlash("/p/library/a.ex")) {
		t.Fatal("within is not a component test")
	}
}

// --- the process helpers (sh scripts, so Unix only) ---

func needSh(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake mix and mise are sh scripts")
	}
}

func script(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// sandbox is a Mix project with lib/a.ex, a bin folder for fake tools and a PATH of only sh, touch
// and sleep (a host Mise must not be found).
type sandbox struct {
	root, target, ran, bin string
}

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	needSh(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &sandbox{root: filepath.Join(base, "p"), bin: filepath.Join(base, "p", "bin")}
	s.target = filepath.Join(s.root, "lib", "a.ex")
	s.ran = filepath.Join(s.root, "mix-ran")
	for _, d := range []string{filepath.Join(s.root, "lib"), s.bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sys := filepath.Join(base, "sysbin")
	if err := os.MkdirAll(sys, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"sh", "touch", "sleep", "git"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(p, filepath.Join(sys, tool)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.root, "mix.exs"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.target, []byte("defmodule Fixture do\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", s.bin+string(os.PathListSeparator)+sys)
	t.Setenv("BUENZLI_CREDO_LOG", filepath.Join(s.root, "hook.log"))
	t.Setenv("BUENZLI_CREDO_LOG_STDERR", "")
	t.Setenv("BUENZLI_CREDO_BUDGET", "60")
	s.mix("echo '{\"issues\":[]}'")
	return s
}

func (s *sandbox) mix(body string) {
	if err := os.WriteFile(filepath.Join(s.bin, "mix"), []byte("#!/bin/sh\ntouch '"+s.ran+"'\n"+body+"\n"), 0o755); err != nil {
		panic(err)
	}
}

func (s *sandbox) logEntries(t *testing.T) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.root, "hook.log"))
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func (s *sandbox) ranMix() bool { _, err := os.Stat(s.ran); return err == nil }

// whole is an edit checked as a whole file (a new text the file does not hold).
func whole(path string) model.EditedFile {
	return model.EditedFile{Path: path, NewTexts: []string{"\x00"}}
}

func (s *sandbox) handle(kind string, edits ...model.EditedFile) model.Decision {
	return Handle(context.Background(), model.Event{Kind: kind, Edits: edits}, model.HookEnv{})
}

func report(issues ...map[string]any) string {
	b, _ := json.Marshal(map[string]any{"issues": issues})
	return "echo '" + string(b) + "'"
}

func TestACrashLogsExitAndStderrSize(t *testing.T) {
	s := newSandbox(t)
	s.mix("echo \"** (Mix) boom\" >&2\nexit 1")
	issues, ok, err := runCredo(s.root, "lib/a.ex", 20*time.Second, []string{"mix"}, "mix")
	if issues != nil || ok || err != nil {
		t.Fatalf("%v %v %v", issues, ok, err)
	}
	e := s.logEntries(t)[0]
	if e["error"] != "no credo json" || e["exit"] != float64(1) || e["stderr_bytes"] != float64(14) || e["hook"] != "buenzli_hooks" {
		t.Fatalf("%v", e)
	}
	if _, has := e["stderr"]; has {
		t.Fatal("compiler output logged by default")
	}
}

func TestErlFlagsKeepTheCallersAndAddNoBusyWait(t *testing.T) {
	s := newSandbox(t)
	t.Setenv("ERL_FLAGS", "+K true")
	out := filepath.Join(s.root, "flags")
	s.mix("echo \"$ERL_FLAGS\" > '" + out + "'\necho '{\"issues\":[]}'")
	if _, ok, err := runCredo(s.root, "lib/a.ex", 20*time.Second, []string{"mix"}, "mix"); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	raw, _ := os.ReadFile(out)
	if strings.TrimSpace(string(raw)) != "+K true +sbwt none +sbwtdcpu none +sbwtdio none" {
		t.Fatalf("ERL_FLAGS = %q", raw)
	}
}

// --- the runner ---

const managed = "[ \"$1\" = ls ] && echo '[{\"version\":\"1.19\"}]' && exit 0\n"

func (s *sandbox) runnerWith(t *testing.T, mise string) (string, []string, error) {
	t.Helper()
	if mise != "" {
		script(t, filepath.Join(s.bin, "mise"), mise)
	}
	return mixRunner(s.root, 2*time.Second)
}

func TestWithoutMisePlainMixRuns(t *testing.T) {
	name, prefix, err := newSandbox(t).runnerWith(t, "")
	if err != nil || name != "mix" || len(prefix) != 1 || prefix[0] != "mix" {
		t.Fatalf("%v %v %v", name, prefix, err)
	}
}

func TestMiseThatCannotResolveMixSkips(t *testing.T) {
	_, _, err := newSandbox(t).runnerWith(t, managed+"[ \"$1\" = which ] && exit 1\nexec \"$@\"")
	var nr *noRunner
	if !errors.As(err, &nr) || nr.msg != "exit 1" {
		t.Fatalf("%v", err)
	}
}

func TestMiseThatResolvesMixRunsThroughMise(t *testing.T) {
	s := newSandbox(t)
	name, prefix, err := s.runnerWith(t, managed+"[ \"$1\" = which ] && exit 0\nshift 2\nexec \"$@\"")
	if err != nil || name != "mise" || len(prefix) != 4 || filepath.Base(prefix[0]) != "mise" || strings.Join(prefix[1:], " ") != "exec -- mix" {
		t.Fatalf("%v %v %v", name, prefix, err)
	}
}

func TestMiseWithoutElixirOrErlangRunsPlainMix(t *testing.T) {
	for _, listing := range []string{"[]", "{}", "{\"elixir\":[],\"erlang\":[]}", "null"} {
		name, _, err := newSandbox(t).runnerWith(t, "[ \"$1\" = ls ] && echo '"+listing+"' && exit 0\nexit 1")
		if err != nil || name != "mix" {
			t.Errorf("%q: %v %v", listing, name, err)
		}
	}
}

func TestMiseWithNoListingAtAllRunsPlainMix(t *testing.T) {
	name, _, err := newSandbox(t).runnerWith(t, "[ \"$1\" = ls ] && exit 0\nexit 1")
	if err != nil || name != "mix" {
		t.Fatalf("%v %v", name, err)
	}
}

func TestMiseObjectListingWithAToolRunsThroughMise(t *testing.T) {
	name, _, err := newSandbox(t).runnerWith(t, "[ \"$1\" = ls ] && echo '{\"elixir\":[{\"version\":\"1\"}]}' && exit 0\n[ \"$1\" = which ] && exit 0\nexit 1")
	if err != nil || name != "mise" {
		t.Fatalf("%v %v", name, err)
	}
}

func TestUntrustedOrBrokenMiseConfigSkips(t *testing.T) {
	for _, body := range []string{
		"[ \"$1\" = ls ] && echo \"not trusted\" >&2 && exit 1\nexit 0",
		"[ \"$1\" = ls ] && echo \"not json\" && exit 0\nexit 0",
		"[ \"$1\" = ls ] && echo '[] x' && exit 0\nexit 0"} {
		_, _, err := newSandbox(t).runnerWith(t, body)
		var nr *noRunner
		if !errors.As(err, &nr) || !strings.HasPrefix(nr.msg, "mise ls: ") {
			t.Errorf("%q: %v", body, err)
		}
	}
}

func TestSlowMiseSkips(t *testing.T) {
	s := newSandbox(t)
	script(t, filepath.Join(s.bin, "mise"), "sleep 5")
	t0 := time.Now()
	_, _, err := mixRunner(s.root, 300*time.Millisecond)
	var nr *noRunner
	if !errors.As(err, &nr) || nr.msg != "mise ls: TimeoutExpired" {
		t.Fatalf("%v", err)
	}
	if time.Since(t0) > 3*time.Second {
		t.Fatalf("the probe ran %v", time.Since(t0))
	}
}

// --- the hook ---

func TestOtherEventsAndFilesDoNothing(t *testing.T) {
	s := newSandbox(t)
	js := filepath.Join(s.root, "assets", "x.js")
	if err := os.MkdirAll(filepath.Dir(js), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(js, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"session_start", "pre_shell", "subagent_start", "instructions_loaded"} {
		if d := s.handle(kind, whole(s.target)); len(d.Context)+len(d.Block) != 0 {
			t.Errorf("%s: %v", kind, d)
		}
	}
	if d := s.handle("post_edit", whole(js)); len(d.Context)+len(d.Block) != 0 || s.ranMix() {
		t.Fatalf("%v ran=%v", d, s.ranMix())
	}
}

func TestVendoredAndGeneratedPathsAreSkippedSilently(t *testing.T) {
	s := newSandbox(t)
	for _, part := range []string{"deps", "_build", "node_modules", ".elixir_ls", filepath.Join("priv", "static")} {
		p := filepath.Join(s.root, "lib", part, "x.ex")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		s.handle("post_edit", whole(p))
	}
	if s.ranMix() || len(s.logEntries(t)) != 0 {
		t.Fatalf("ran=%v log=%v", s.ranMix(), s.logEntries(t))
	}
}

func TestNoMixRootIsLogged(t *testing.T) {
	s := newSandbox(t)
	lone := filepath.Join(t.TempDir(), "x.ex")
	if err := os.WriteFile(lone, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.handle("post_edit", whole(lone))
	e := s.logEntries(t)[0]
	if e["outcome"] != "skipped" || e["reason"] != "no Mix root" || e["file"] != "x.ex" {
		t.Fatalf("%v", e)
	}
}

func TestPostShellBlockStaysABlockForTheAdapterToFold(t *testing.T) {
	s := newSandbox(t)
	s.mix(report(issue("NoSystemClock", 2, "clock")))
	d := s.handle("post_shell", whole(s.target))
	if len(d.Block) != 1 || len(d.Context) != 0 || !strings.Contains(d.Block[0], "[NoSystemClock]") {
		t.Fatalf("%v", d)
	}
}

func TestTheEnvBudgetCapsTheRun(t *testing.T) {
	s := newSandbox(t)
	t.Setenv("BUENZLI_CREDO_BUDGET", "1")
	s.mix("sleep 10")
	t0 := time.Now()
	s.handle("post_edit", whole(s.target))
	if time.Since(t0) > 6*time.Second {
		t.Fatalf("took %v", time.Since(t0))
	}
	if e := s.logEntries(t)[0]; e["outcome"] != "timeout" || e["runner"] != "mix" {
		t.Fatalf("%v", e)
	}
}

// fakeClock is the package clock of a test; spend moves it.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func useClock(t *testing.T) *fakeClock {
	t.Helper()
	c := &fakeClock{t: time.Unix(1_000_000, 0)}
	old := now
	now = c.now
	t.Cleanup(func() { now = old })
	return c
}

func twoFiles(t *testing.T, s *sandbox) (model.EditedFile, model.EditedFile) {
	t.Helper()
	second := filepath.Join(s.root, "lib", "b.ex")
	if err := os.WriteFile(second, []byte("defmodule Second do\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return whole(s.target), whole(second)
}

func stubRun(t *testing.T, fn func(root, rel string, budget time.Duration, prefix []string, runner string) ([]any, bool, error)) {
	t.Helper()
	old := runCredoFn
	runCredoFn = fn
	t.Cleanup(func() { runCredoFn = old })
}

func TestTotalBudgetSkipsTheFilesAfterItIsSpent(t *testing.T) {
	s := newSandbox(t)
	c := useClock(t)
	first, second := twoFiles(t, s)
	stubRun(t, func(_, _ string, _ time.Duration, _ []string, _ string) ([]any, bool, error) {
		c.t = c.t.Add(80 * time.Second)
		return []any{map[string]any{"check": "X.Other", "line_no": json.Number("1"), "message": "m"}}, true, nil
	})
	d := s.handle("post_edit", first, second)
	if len(d.Context) != 1 || !strings.Contains(d.Context[0], "a.ex:1:") {
		t.Fatalf("%v", d)
	}
	entries := s.logEntries(t)
	if len(entries) != 2 || entries[0]["outcome"] != "checked" || entries[1]["outcome"] != "skipped" ||
		entries[1]["reason"] != "hook time budget" || !strings.HasSuffix(entries[1]["file"].(string), "b.ex") {
		t.Fatalf("%v", entries)
	}
}

func TestThePerFileBudgetIsTheSmallerOfWhatIsLeftAndTheEnvBudget(t *testing.T) {
	s := newSandbox(t)
	c := useClock(t)
	first, second := twoFiles(t, s)
	var budgets []time.Duration
	stubRun(t, func(_, _ string, budget time.Duration, _ []string, _ string) ([]any, bool, error) {
		budgets = append(budgets, budget)
		c.t = c.t.Add(55 * time.Second)
		return nil, true, nil
	})
	t.Setenv("BUENZLI_CREDO_BUDGET", "30")
	// the deadline is 75 s, margin 15 s stays free: file one has 60 s left, env 30 -> 30; after 55 s
	// file two has 5 s left -> 5
	s.handle("post_edit", first, second)
	if len(budgets) != 2 || budgets[0] != 30*time.Second || budgets[1] != 5*time.Second {
		t.Fatalf("%v", budgets)
	}
}

func shrink(t *testing.T, total, mar time.Duration) {
	t.Helper()
	oldT, oldM := totalBudget, margin
	totalBudget, margin = total, mar
	t.Cleanup(func() { totalBudget, margin = oldT, oldM })
}

func TestSlowMixOnTwoFilesEndsBelowTheHookDeadline(t *testing.T) {
	s := newSandbox(t)
	shrink(t, 6*time.Second, 2*time.Second)
	t.Setenv("BUENZLI_CREDO_BUDGET", "60")
	s.mix("sleep 100")
	first, second := twoFiles(t, s)
	t0 := time.Now()
	d := s.handle("post_edit", first, second)
	elapsed := time.Since(t0)
	if len(d.Context)+len(d.Block) != 0 {
		t.Fatalf("%v", d)
	}
	// the run stops margin (2 s) before the 6 s deadline, leaving room to kill it
	if elapsed > 5*time.Second {
		t.Fatalf("the hook ran %v of its 6 s deadline", elapsed)
	}
	entries := s.logEntries(t)
	if len(entries) < 2 || entries[0]["outcome"] != "timeout" || entries[1]["outcome"] != "skipped" {
		t.Fatalf("%v", entries)
	}
}

func TestABusyLockWaitStopsAtTheHookDeadline(t *testing.T) {
	s := newSandbox(t)
	shrink(t, 6*time.Second, 2*time.Second)
	lock := filepath.Join(s.root, "_build", ".credo-hook.lock")
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	release, got, err := tryLock(lock)
	if err != nil || !got {
		t.Fatalf("could not hold the lock: %v %v", got, err)
	}
	defer release()
	t0 := time.Now()
	d := s.handle("post_edit", whole(s.target))
	elapsed := time.Since(t0)
	if len(d.Context)+len(d.Block) != 0 || s.ranMix() {
		t.Fatalf("%v ran=%v", d, s.ranMix())
	}
	if elapsed > 6*time.Second {
		t.Fatalf("the lock wait ran %v past the 6 s deadline", elapsed)
	}
	if e := s.logEntries(t); len(e) != 1 || e[0]["reason"] != "lock busy" {
		t.Fatalf("%v", e)
	}
}

func TestALockIsFreeAgainAfterTheRun(t *testing.T) {
	s := newSandbox(t)
	s.handle("post_edit", whole(s.target))
	release, got, err := tryLock(filepath.Join(s.root, "_build", ".credo-hook.lock"))
	if err != nil || !got {
		t.Fatalf("the lock stayed held: %v %v", got, err)
	}
	release()
}

func TestTheChildsStdoutDoesNotReachOurs(t *testing.T) {
	s := newSandbox(t)
	s.mix("echo noise\n" + report(issue("Other", 2, "m")))
	devnull := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	d := s.handle("post_edit", whole(s.target))
	os.Stdout = devnull
	_ = w.Close()
	buf := make([]byte, 64)
	n, _ := r.Read(buf)
	if n != 0 {
		t.Fatalf("stdout got %q", buf[:n])
	}
	if len(d.Context) != 1 {
		t.Fatalf("%v", d)
	}
}

// TestCredoOutputOverTheCapFailsOpen: Credo's stdout is captured up to maxCredoBytes; a run over it
// is one log line and no issues (GO-25: it was buffered without bound).
func TestCredoOutputOverTheCapFailsOpen(t *testing.T) {
	s := newSandbox(t)
	old := maxCredoBytes
	maxCredoBytes = 64
	defer func() { maxCredoBytes = old }()
	s.mix(`echo '{"issues":[]} padding padding padding padding padding padding padding padding'`)
	issues, ok, err := runCredo(s.root, "lib/a.ex", 10*time.Second, []string{"mix"}, "mix")
	if err != nil || ok || issues != nil {
		t.Fatalf("runCredo = %v, %v, %v", issues, ok, err)
	}
	log := s.logEntries(t)
	if len(log) != 1 || log[0]["error"] != "credo output over cap" {
		t.Fatalf("log = %v", log)
	}
}

func TestTailBufferKeepsTheEnd(t *testing.T) {
	b := &tailBuffer{keep: 4}
	for _, p := range []string{"abc", "defgh", "ij"} {
		_, _ = b.Write([]byte(p))
	}
	got, cut := b.tail()
	if string(got) != "ghij" || !cut || b.total != 10 {
		t.Fatalf("tail = %q, %v, %d", got, cut, b.total)
	}
	small := &tailBuffer{keep: 4}
	_, _ = small.Write([]byte("ab"))
	if got, cut := small.tail(); string(got) != "ab" || cut {
		t.Fatalf("small tail = %q, %v", got, cut)
	}
}
