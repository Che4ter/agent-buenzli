package credochanged

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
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

func TestRenderPrintsMissingValuesAsNone(t *testing.T) {
	text, _ := render([]map[string]any{{"check": "A.B"}}, "x.ex")
	if text != "x.ex:None: [B] None" {
		t.Fatalf("%q", text)
	}
}

func TestLineOfAcceptsIntegralNumbersAndBooleans(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want int
		ok   bool
	}{{json.Number("3"), 3, true}, {json.Number("3.0"), 3, true}, {json.Number("3.5"), 0, false},
		{true, 1, true}, {"3", 0, false}, {nil, 0, false}} {
		t.Run(fmt.Sprintf("%#v", tc.v), func(t *testing.T) {
			if n, ok := lineOf(map[string]any{"line_no": tc.v}); n != tc.want || ok != tc.ok {
				t.Errorf("%v: got %d %v", tc.v, n, ok)
			}
		})
	}
}

func TestPyIntAndEnvBudget(t *testing.T) {
	for in, want := range map[string]int64{"60": 60, " 7 ": 7, "+5": 5, "-3": -3, "1_000": 1000} {
		t.Run(fmt.Sprintf("%q", in), func(t *testing.T) {
			if n, ok := pyInt(in); !ok || n != want {
				t.Errorf("%q: %d %v", in, n, ok)
			}
		})
	}
	for _, in := range []string{"", "abc", "1.5", "_1", "1_", "1__0", "+-5", "--5", "0x10"} {
		t.Run(fmt.Sprintf("%q", in), func(t *testing.T) {
			if _, ok := pyInt(in); ok {
				t.Errorf("%q parsed", in)
			}
		})
	}
	t.Setenv("BUENZLI_CREDO_BUDGET", "abc")
	if _, err := envBudget(); !errors.Is(err, errBudgetNotInteger) || err.Error() != "BUENZLI_CREDO_BUDGET is not an integer" {
		t.Fatalf("a bad budget: %v", err)
	}
	t.Setenv("BUENZLI_CREDO_BUDGET", "7")
	if d, err := envBudget(); err != nil || d != 7*time.Second {
		t.Fatalf("%v %v", d, err)
	}
}

func TestPySuffixAndWithin(t *testing.T) {
	for in, want := range map[string]string{"a.ex": ".ex", "a.b.exs": ".exs", ".ex": "", "a.": "", "a": ""} {
		t.Run(fmt.Sprintf("%q", in), func(t *testing.T) {
			if got := pySuffix(filepath.Join("lib", in)); got != want {
				t.Errorf("%q: %q", in, got)
			}
		})
	}
	root := filepath.FromSlash("/p/lib")
	if !fileio.Within(root, filepath.FromSlash("/p/lib/a.ex")) || fileio.Within(root, filepath.FromSlash("/p/library/a.ex")) {
		t.Fatal("within is not a component test")
	}
}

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
	t                      *testing.T
	root, target, ran, bin string
	hook                   hook // the run's clock, Credo runner and budget (zero: the binary's)
}

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	needSh(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &sandbox{t: t, root: filepath.Join(base, "p"), bin: filepath.Join(base, "p", "bin")}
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

func (s *sandbox) handle(kind model.EventKind, edits ...model.EditedFile) model.Decision {
	s.t.Helper()
	return handled(s.t)(s.handleErr(kind, edits...))
}

// handleErr is Handle on the edits, with its error.
func (s *sandbox) handleErr(kind model.EventKind, edits ...model.EditedFile) (model.Decision, error) {
	return s.hook.handle(context.Background(), model.Event{Kind: kind, Edits: edits}, model.HookEnv{})
}

func report(issues ...map[string]any) string {
	b, _ := json.Marshal(map[string]any{"issues": issues})
	return "echo '" + string(b) + "'"
}

func TestACrashLogsExitAndStderrSize(t *testing.T) {
	s := newSandbox(t)
	s.mix("echo \"** (Mix) boom\" >&2\nexit 1")
	issues, ok, err := runCredo(context.Background(), s.root, "lib/a.ex", 20*time.Second, []string{"mix"}, "mix")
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
	if _, ok, err := runCredo(context.Background(), s.root, "lib/a.ex", 20*time.Second, []string{"mix"}, "mix"); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	raw, _ := os.ReadFile(out)
	if strings.TrimSpace(string(raw)) != "+K true +sbwt none +sbwtdcpu none +sbwtdio none" {
		t.Fatalf("ERL_FLAGS = %q", raw)
	}
}

const managed = "[ \"$1\" = ls ] && echo '[{\"version\":\"1.19\"}]' && exit 0\n"

func (s *sandbox) runnerWith(t *testing.T, mise string) (string, []string, error) {
	t.Helper()
	if mise != "" {
		script(t, filepath.Join(s.bin, "mise"), mise)
	}
	return mixRunner(context.Background(), s.root, 2*time.Second)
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
		t.Run(fmt.Sprintf("%q", listing), func(t *testing.T) {
			name, _, err := newSandbox(t).runnerWith(t, "[ \"$1\" = ls ] && echo '"+listing+"' && exit 0\nexit 1")
			if err != nil || name != "mix" {
				t.Errorf("%q: %v %v", listing, name, err)
			}
		})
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
		t.Run(fmt.Sprintf("%q", body), func(t *testing.T) {
			_, _, err := newSandbox(t).runnerWith(t, body)
			var nr *noRunner
			if !errors.As(err, &nr) || !strings.HasPrefix(nr.msg, "mise ls: ") {
				t.Errorf("%q: %v", body, err)
			}
		})
	}
}

func TestSlowMiseSkips(t *testing.T) {
	s := newSandbox(t)
	script(t, filepath.Join(s.bin, "mise"), "sleep 5")
	t0 := time.Now()
	_, _, err := mixRunner(context.Background(), s.root, 300*time.Millisecond)
	var nr *noRunner
	if !errors.As(err, &nr) || nr.msg != "mise ls: timeout" {
		t.Fatalf("%v", err)
	}
	if time.Since(t0) > 3*time.Second {
		t.Fatalf("the probe ran %v", time.Since(t0))
	}
}

func TestOtherEventsAndFilesDoNothing(t *testing.T) {
	s := newSandbox(t)
	js := filepath.Join(s.root, "assets", "x.js")
	if err := os.MkdirAll(filepath.Dir(js), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(js, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []model.EventKind{model.SessionStart, model.PreShell, model.SubagentStart, model.InstructionsLoaded} {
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

// TestFailuresAreHandlerErrors: a bad budget, a _build that cannot be made, a lock file that cannot
// be opened and an issue that is no JSON object are errors of Handle (the dispatch logs them and
// the hook fails open), never a partial decision.
func TestFailuresAreHandlerErrors(t *testing.T) {
	s := newSandbox(t)
	t.Setenv("BUENZLI_CREDO_BUDGET", "abc")
	if d, err := s.handleErr("post_edit", whole(s.target)); !errors.Is(err, errBudgetNotInteger) || len(d.Context)+len(d.Block) != 0 {
		t.Fatalf("budget: %v %v", d, err)
	}
	t.Setenv("BUENZLI_CREDO_BUDGET", "60")
	build := filepath.Join(s.root, "_build")
	if err := os.WriteFile(build, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var pathErr *os.PathError
	if _, err := s.handleErr("post_edit", whole(s.target)); !errors.As(err, &pathErr) || s.ranMix() {
		t.Fatalf("_build a file: %v (mix ran %v)", err, s.ranMix())
	}
	if err := os.Remove(build); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(build, ".credo-hook.lock")
	if err := os.MkdirAll(lock, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.handleErr("post_edit", whole(s.target)); !errors.As(err, &pathErr) || s.ranMix() {
		t.Fatalf("lock a folder: %v (mix ran %v)", err, s.ranMix())
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	s.mix(`echo '{"issues":[1]}'`)
	if _, err := s.handleErr("post_edit", whole(s.target)); !errors.Is(err, errIssueNotObject) || errkind.Of(err) != errkind.Decode {
		t.Fatalf("non-object issue: got %v (kind %s), want errIssueNotObject of kind decode", err, errkind.Of(err))
	}
}

func TestANonStringCheckOfAReportedIssueIsADecodeError(t *testing.T) {
	for _, c := range []struct {
		name  string
		check string
		want  error
	}{
		{"number", `"check":7,`, errCheckNotString},
		{"null", `"check":null,`, errCheckNotString},
		{"list", `"check":["X"],`, errCheckNotString},
		{"missing", ``, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newSandbox(t)
			s.mix(`echo '{"issues":[{` + c.check + `"line_no":1,"message":"m"}]}'`)
			_, err := s.handleErr("post_edit", whole(s.target))
			if !errors.Is(err, c.want) || (c.want != nil && errkind.Of(err) != errkind.Decode) {
				t.Fatalf("got %v (kind %s), want %v", err, errkind.Of(err), c.want)
			}
		})
	}
}

func TestTheLogErrorValuesAreKinds(t *testing.T) {
	t.Run("missing file", func(t *testing.T) {
		s := newSandbox(t)
		s.handle("post_edit", whole(filepath.Join(s.root, "lib", "absent.ex")))
		e := s.logEntries(t)
		if len(e) != 1 || e[0]["error"] != "not_found" {
			t.Fatalf("got %v, want one record with error not_found", e)
		}
	})
	t.Run("credo cannot start", func(t *testing.T) {
		s := newSandbox(t)
		stubRun(s, func(context.Context, string, string, time.Duration, []string, string) ([]any, bool, error) {
			return nil, false, &exec.Error{Name: "mix", Err: exec.ErrNotFound}
		})
		s.handle("post_edit", whole(s.target))
		e := s.logEntries(t)
		if len(e) != 1 || e[0]["error"] != "not_found" {
			t.Fatalf("got %v, want one record with error not_found", e)
		}
	})
	t.Run("change lookup", func(t *testing.T) {
		s := newSandbox(t)
		if err := os.WriteFile(s.target, []byte{0xff, 0xfe, 0x00}, 0o644); err != nil {
			t.Fatal(err)
		}
		s.handle("post_edit", whole(s.target))
		e := s.logEntries(t)
		if len(e) != 1 || e[0]["error"] != "decode" || e[0]["detail"] != "UnicodeDecodeError" {
			t.Fatalf("got %v, want one record with error decode and detail UnicodeDecodeError", e)
		}
	})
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

// useClock gives the sandbox's runs a fake clock.
func useClock(s *sandbox) *fakeClock {
	c := &fakeClock{t: time.Unix(1_000_000, 0)}
	s.hook.clock = c.now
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

// stubRun replaces the Credo run of the sandbox's runs.
func stubRun(s *sandbox, fn credoRunner) { s.hook.runCredo = fn }

func TestTotalBudgetSkipsTheFilesAfterItIsSpent(t *testing.T) {
	s := newSandbox(t)
	c := useClock(s)
	first, second := twoFiles(t, s)
	stubRun(s, func(_ context.Context, _, _ string, _ time.Duration, _ []string, _ string) ([]any, bool, error) {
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
	c := useClock(s)
	first, second := twoFiles(t, s)
	var budgets []time.Duration
	stubRun(s, func(_ context.Context, _, _ string, budget time.Duration, _ []string, _ string) ([]any, bool, error) {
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

// shrink sets the time budget of the sandbox's runs.
func shrink(s *sandbox, total, free time.Duration) { s.hook.total, s.hook.margin = total, free }

func TestSlowMixOnTwoFilesEndsBelowTheHookDeadline(t *testing.T) {
	s := newSandbox(t)
	shrink(s, 6*time.Second, 2*time.Second)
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
	shrink(s, 6*time.Second, 2*time.Second)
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
// is one log line and no issues.
func TestCredoOutputOverTheCapFailsOpen(t *testing.T) {
	s := newSandbox(t)
	s.mix(`echo '{"issues":[]} padding padding padding padding padding padding padding padding'`)
	issues, ok, err := runCredoCapped(context.Background(), s.root, "lib/a.ex", 10*time.Second, []string{"mix"}, "mix", 64)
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

// handled is the decision of a handler call; a handler error fails the test.
func handled(t *testing.T) func(model.Decision, error) model.Decision {
	t.Helper()
	return func(d model.Decision, err error) model.Decision {
		t.Helper()
		if err != nil {
			t.Fatalf("handler error: %v", err)
		}
		return d
	}
}
