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
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

func issue(check string, line int, msg string) credoIssue {
	return credoIssue{Check: raw(`"Elixir.Buenzli.Credo.` + check + `"`), LineNo: raw(strconv.Itoa(line)), Message: raw(strconv.Quote(msg))}
}

// raw is a JSON value as an issue field holds it.
func raw(s string) json.RawMessage { return json.RawMessage(s) }

func many(check string, from, to int) []credoIssue {
	var out []credoIssue
	for n := from; n < to; n++ {
		out = append(out, issue(check, n, "m"))
	}
	return out
}

func TestJsonAfterNoiseWithBraces(t *testing.T) {
	out := "warning {oops} text\n{\"issues\":[{\"line_no\":3,\"check\":\"X\"}],\"n\":1}\ntrailing {"
	issues, found, err := parseIssues(out)
	want := []credoIssue{{LineNo: raw("3"), Check: raw(`"X"`)}}
	if diff := cmp.Diff(want, issues); !found || err != nil || diff != "" {
		t.Fatalf("parseIssues(%q) = found %v, err %v, issues (-want +got):\n%s", out, found, err, diff)
	}
}

func TestSkipsABraceThatIsNotTheReport(t *testing.T) {
	for _, out := range []string{"{\"note\": 1}\n{\n  \"issues\": []\n}", `{"issues": null} {"issues": {}} {"issues": []}`} {
		issues, found, err := parseIssues(out)
		if !found || err != nil || len(issues) != 0 {
			t.Errorf("parseIssues(%q) = %v, %v, %v; want an empty list, found", out, issues, found, err)
		}
	}
}

func TestNoReportIsNone(t *testing.T) {
	if _, found, err := parseIssues("** (Mix) crashed {"); found || err != nil {
		t.Fatalf("parseIssues(crash text) = found %v, err %v; want neither", found, err)
	}
}

func TestANonObjectIssueIsADecodeError(t *testing.T) {
	for _, out := range []string{`{"issues":[1]}`, `{"issues":[null]}`, `{"issues":[{"check":"X"},[]]}`} {
		if _, found, err := parseIssues(out); !found || !errors.Is(err, errIssueNotObject) || errkind.Of(err) != errkind.Decode {
			t.Errorf("parseIssues(%q) = found %v, err %v; want found and errIssueNotObject of kind decode", out, found, err)
		}
	}
}

// rendered is render's text and blocking flag, failing the test on its error.
func rendered(t *testing.T, mine []credoIssue, rel string) (string, bool) {
	t.Helper()
	text, isBlocking, err := render(mine, rel)
	if err != nil {
		t.Fatalf("render(%v) error: %v", mine, err)
	}
	return text, isBlocking
}

func TestBlockingIssueIsNeverCutFromTheText(t *testing.T) {
	mine := append(many("Other", 1, 30), issue("NoSystemClock", 99, "clock"))
	text, isBlocking := rendered(t, mine, "lib/a.ex")
	lines := strings.Split(text, "\n")
	if !isBlocking || !strings.Contains(lines[0], "[NoSystemClock]") || !strings.HasPrefix(lines[len(lines)-1], "(+") {
		t.Fatalf("blocking=%v text=%q", isBlocking, text)
	}
}

func TestRenderCutsAfter12(t *testing.T) {
	text, isBlocking := rendered(t, many("Other", 1, 20), "lib/a.ex")
	lines := strings.Split(text, "\n")
	if isBlocking || len(lines) != 13 || lines[12] != "(+7 more)" {
		t.Fatalf("blocking=%v lines=%d last=%q", isBlocking, len(lines), lines[len(lines)-1])
	}
}

func TestAdvisoryOnly(t *testing.T) {
	text, isBlocking := rendered(t, []credoIssue{issue("Other", 1, "m")}, "lib/a.ex")
	if text != "lib/a.ex:1: [Other] m" || isBlocking {
		t.Fatalf("%q %v", text, isBlocking)
	}
}

func TestRenderPrintsMissingValuesAsNone(t *testing.T) {
	text, _ := rendered(t, []credoIssue{{Check: raw(`"A.B"`)}}, "x.ex")
	if text != "x.ex:None: [B] None" {
		t.Fatalf("%q", text)
	}
}

func TestRenderRefusesANonStringCheck(t *testing.T) {
	for _, check := range []string{"7", "null", "true", `["X"]`} {
		if _, _, err := render([]credoIssue{{Check: raw(check)}}, "x.ex"); !errors.Is(err, errCheckNotString) {
			t.Errorf("render(check %s) error = %v, want errCheckNotString", check, err)
		}
	}
}

func TestLineOfAcceptsIntegralNumbersAndBooleans(t *testing.T) {
	for _, tc := range []struct {
		v    string
		want int
		ok   bool
	}{{"3", 3, true}, {"3.0", 3, true}, {"1e2", 100, true}, {"-0", 0, true}, {"3.5", 0, false}, {"3e9", 0, false},
		{"true", 1, true}, {"false", 0, true}, {`"3"`, 0, false}, {"null", 0, false}, {"", 0, false}, {"[3]", 0, false}, {`{"a":3}`, 0, false}} {
		t.Run(tc.v, func(t *testing.T) {
			var v json.RawMessage
			if tc.v != "" {
				v = raw(tc.v)
			}
			if n, ok := lineOf(credoIssue{LineNo: v}); n != tc.want || ok != tc.ok {
				t.Errorf("lineOf(line_no %s) = %d, %v; want %d, %v", tc.v, n, ok, tc.want, tc.ok)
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
	return s.hook.handle(s.t.Context(), model.Event{Kind: kind, Edits: edits}, model.HookEnv{})
}

// report is a mix script body that prints a Credo report of the issues.
func report(issues ...credoIssue) string {
	objects := make([]map[string]json.RawMessage, len(issues))
	for n, i := range issues {
		objects[n] = map[string]json.RawMessage{"check": i.Check, "line_no": i.LineNo, "message": i.Message}
	}
	b, _ := json.Marshal(map[string]any{"issues": objects})
	return "echo '" + string(b) + "'"
}

func TestACrashLogsExitAndStderrSize(t *testing.T) {
	s := newSandbox(t)
	s.mix("echo \"** (Mix) boom\" >&2\nexit 1")
	issues, ok, err := runCredo(t.Context(), s.root, "lib/a.ex", 20*time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}})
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
	if _, ok, err := runCredo(t.Context(), s.root, "lib/a.ex", 20*time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}}); !ok || err != nil {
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
	mix, err := mixRunner(t.Context(), s.root, 2*time.Second)
	return mix.runner, mix.prefix, err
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
	script(t, filepath.Join(s.bin, "mise"), "exec sleep 5")
	t0 := time.Now()
	_, err := mixRunner(t.Context(), s.root, 300*time.Millisecond)
	var nr *noRunner
	if !errors.As(err, &nr) || nr.msg != "mise ls: timeout" {
		t.Fatalf("%v", err)
	}
	if time.Since(t0) > 3*time.Second {
		t.Fatalf("the probe ran %v", time.Since(t0))
	}
}

// cancelAfter is t.Context() cancelled 100 ms after the call: a cancel that reaches the binary
// after the child it ran has exited, as a terminal Ctrl-C's may.
func cancelAfter(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	return ctx
}

// cancelOnMarker cancels once the file at marker has content (the fake child is running), polling
// for at most 5 s, then cancels anyway so the test cannot hang.
func cancelOnMarker(marker string, cancel context.CancelFunc) {
	for range 100 {
		if data, err := os.ReadFile(marker); err == nil && len(data) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
}

// TestCredoFailedExitWaitsForCancel: a Credo run that exits with a code before the caller's cancel
// arrives (a child that handles the interrupt itself) is the cancel: errTimeout.
func TestCredoFailedExitWaitsForCancel(t *testing.T) {
	s := newSandbox(t)
	s.mix("exit 3")
	_, _, err := runCredo(cancelAfter(t), s.root, "lib/a.ex", 20*time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}})
	if !errors.Is(err, errTimeout) {
		t.Fatalf("runCredo(lib/a.ex) err = %v, want errTimeout", err)
	}
}

// TestProbeFailedExitWaitsForCancel: a Mise probe that exits with a code before the caller's
// cancel arrives is the cancel: context.Canceled.
func TestProbeFailedExitWaitsForCancel(t *testing.T) {
	s := newSandbox(t)
	mise := filepath.Join(s.bin, "fake-mise")
	script(t, mise, "exit 3")
	_, _, err := probe(cancelAfter(t), s.root, 20*time.Second, mise, "ls")
	if !errors.Is(err, context.Canceled) || errkind.Of(err) != errkind.Timeout {
		t.Fatalf("probe(ls) err = %v (kind %s), want Canceled of kind timeout", err, errkind.Of(err))
	}
}

// TestProbeFailedExitNearItsTimeoutIsAFailure: a probe that exits with a code on its own, with less
// than the grace left on its timeout and no cancel coming, reports its exit code, not a timeout.
func TestProbeFailedExitNearItsTimeoutIsAFailure(t *testing.T) {
	s := newSandbox(t)
	mise := filepath.Join(s.bin, "fake-mise")
	script(t, mise, "exit 3")
	_, code, err := probe(t.Context(), s.root, 400*time.Millisecond, mise, "ls")
	if code != 3 || err != nil {
		t.Fatalf("probe(ls) = code %d, err %v; want 3, nil", code, err)
	}
}

// TestCredoFailedExitNearTheBudgetIsAFailure: a Credo run that exits with a code on its own, with
// less than the grace left of its budget and no cancel coming, is logged as the failed run it is.
func TestCredoFailedExitNearTheBudgetIsAFailure(t *testing.T) {
	s := newSandbox(t)
	s.mix("sleep 0.6\nexit 3")
	issues, ok, err := runCredo(t.Context(), s.root, "lib/a.ex", time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}})
	if issues != nil || ok || err != nil {
		t.Fatalf("runCredo(lib/a.ex) = %v, %v, %v; want nil, false, nil", issues, ok, err)
	}
	entries := s.logEntries(t)
	if len(entries) != 1 || entries[0]["error"] != "no credo json" || entries[0]["exit"] != float64(3) {
		t.Fatalf("log = %v, want one record with error \"no credo json\" and exit 3", entries)
	}
}

// TestCredoFailedExitWithoutCancelIsAFailure: with no cancel coming, a run that exits with a code
// is still logged as the failed run it is, at most the grace (0.5 s) later.
func TestCredoFailedExitWithoutCancelIsAFailure(t *testing.T) {
	s := newSandbox(t)
	s.mix("exit 3")
	t0 := time.Now()
	issues, ok, err := runCredo(t.Context(), s.root, "lib/a.ex", 20*time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}})
	if elapsed := time.Since(t0); elapsed > 1500*time.Millisecond {
		t.Errorf("runCredo(lib/a.ex) took %v, want at most 1.5 s", elapsed)
	}
	if issues != nil || ok || err != nil {
		t.Fatalf("runCredo(lib/a.ex) = %v, %v, %v; want nil, false, nil", issues, ok, err)
	}
	entries := s.logEntries(t)
	if len(entries) != 1 || entries[0]["error"] != "no credo json" || entries[0]["exit"] != float64(3) {
		t.Fatalf("log = %v, want one record with error \"no credo json\" and exit 3", entries)
	}
}

// TestCancelledMiseLookupLogsATimeout: a Mise lookup cancelled by the caller is logged as the
// timeout it is, like a cancelled lock wait (no runner key), not as a Mise that cannot resolve Mix.
func TestCancelledMiseLookupLogsATimeout(t *testing.T) {
	s := newSandbox(t)
	started := filepath.Join(s.root, "mise.started")
	script(t, filepath.Join(s.bin, "mise"), "echo up > '"+started+"'\nexec sleep 5")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go cancelOnMarker(started, cancel) // cancel once Mise runs, so the cancel lands in the lookup
	if _, err := s.hook.handle(ctx, model.Event{Kind: model.PostEdit, Edits: []model.EditedFile{whole(s.target)}}, model.HookEnv{}); err != nil {
		t.Fatal(err)
	}
	entries := s.logEntries(t)
	if len(entries) != 1 || entries[0]["file"] != "lib/a.ex" || entries[0]["outcome"] != "timeout" {
		t.Fatalf("log = %v, want one timeout record for lib/a.ex", entries)
	}
	for _, key := range []string{"reason", "runner"} {
		if _, has := entries[0][key]; has {
			t.Errorf("log record %v has the key %q", entries[0], key)
		}
	}
	if s.ranMix() {
		t.Error("mix ran after a cancelled Mise lookup")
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
		stubRun(s, func(context.Context, string, string, time.Duration, mixCommand) ([]credoIssue, bool, error) {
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
	s.mix("exec sleep 10")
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
	stubRun(s, func(_ context.Context, _, _ string, _ time.Duration, _ mixCommand) ([]credoIssue, bool, error) {
		c.t = c.t.Add(80 * time.Second)
		return []credoIssue{{Check: raw(`"X.Other"`), LineNo: raw("1"), Message: raw(`"m"`)}}, true, nil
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
	stubRun(s, func(_ context.Context, _, _ string, budget time.Duration, _ mixCommand) ([]credoIssue, bool, error) {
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
	s.mix("exec sleep 100")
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

// TestACancelledLockWaitTakesTheTimeoutBranch: a run cancelled while it waits for a busy lock (a
// signal to the binary) stops waiting at once and answers as a run that timed out: nothing added,
// no mix started, one "timeout" record for the file.
func TestACancelledLockWaitTakesTheTimeoutBranch(t *testing.T) {
	s := newSandbox(t)
	lock := filepath.Join(s.root, "_build", ".credo-hook.lock")
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	release, got, err := tryLock(lock)
	if err != nil || !got {
		t.Fatalf("tryLock(%q) = %v, %v; want the lock held", lock, got, err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	timer := time.AfterFunc(300*time.Millisecond, cancel)
	defer timer.Stop()
	t0 := time.Now()
	d, err := s.hook.handle(ctx, model.Event{Kind: "post_edit", Edits: []model.EditedFile{whole(s.target)}}, model.HookEnv{})
	elapsed := time.Since(t0)
	if err != nil || len(d.Context)+len(d.Block) != 0 || s.ranMix() {
		t.Fatalf("handle(cancelled during the lock wait) = %v, %v, mix ran %v; want nothing, no error, no mix", d, err, s.ranMix())
	}
	if elapsed > 2*time.Second {
		t.Errorf("handle(cancelled during the lock wait) took %v; want the wait to stop at the cancel (300ms)", elapsed)
	}
	e := s.logEntries(t)
	if len(e) != 1 || e[0]["outcome"] != "timeout" || e[0]["file"] != "lib/a.ex" {
		t.Errorf("handle(cancelled during the lock wait): log %v, want one timeout record for lib/a.ex", e)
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
	issues, ok, err := runCredoCapped(t.Context(), s.root, "lib/a.ex", 10*time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}}, 64)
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

// TestALockPathThatIsAFolderIsAnError runs on every OS: a folder where the lock file goes is the
// error Linux gives (open: is a directory, kind not_regular), never a busy lock, and never removed
// as a stale one (Windows creates the lock file exclusively and would read the folder as held).
func TestALockPathThatIsAFolderIsAnError(t *testing.T) {
	lock := filepath.Join(t.TempDir(), ".credo-hook.lock")
	if err := os.Mkdir(lock, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour) // older than any budget: a lock file would be taken over
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	release, got, err := tryLock(lock)
	if release != nil {
		release()
	}
	if got || err == nil || errkind.Of(err) != errkind.NotRegular {
		t.Errorf("tryLock(%q) on a folder = got %v, err %v (kind %q), want an error of kind %q", lock, got, err, errkind.Of(err), errkind.NotRegular)
	}
	if want := "open " + lock + ": is a directory"; err != nil && err.Error() != want {
		t.Errorf("tryLock(%q) error = %q, want %q", lock, err.Error(), want)
	}
	if !fileio.IsDir(lock) {
		t.Errorf("tryLock(%q) removed the folder", lock)
	}
}

// issueOutcome is what one Credo report does through Handle: the decision text, the error, and the
// outcome and issue count of each log record.
type issueOutcome struct {
	Block, Context []string
	Err            string
	Records        []string
}

// runReport is Handle on lib/a.ex for a Credo report with the given issues (a JSON list body);
// line2 scopes the edit to line 2 of the file, else the whole file counts.
func runReport(t *testing.T, issues string, line2 bool) issueOutcome {
	t.Helper()
	s := newSandbox(t)
	s.mix(`printf '%s\n' '{"issues":[` + issues + `]}'`) // printf: dash's echo would read the backslashes
	edit := whole(s.target)
	if line2 {
		edit = model.EditedFile{Path: s.target, NewTexts: []string{"end"}}
	}
	d, err := s.handleErr("post_edit", edit)
	got := issueOutcome{Block: d.Block, Context: d.Context}
	if err != nil {
		got.Err = fmt.Sprintf("%v (kind %s)", err, errkind.Of(err))
	}
	for _, e := range s.logEntries(t) {
		got.Records = append(got.Records, fmt.Sprintf("%v:%v", e["outcome"], e["issues"]))
	}
	return got
}

// TestCredoIssueFieldTypes pins the text and log records for issue fields of every JSON type
// (null, a float, a boolean, a string, absent, a container), a non-object issue, and a non-string
// check on a reported and an unreported issue (only the reported one fails).
func TestCredoIssueFieldTypes(t *testing.T) {
	const advisory = "Credo on the lines you just changed (advisory; `mix credo --strict` is the gate, see .claude/rules/digest.md):\n"
	ctx := func(line string) []string { return []string{advisory + line} }
	checked := []string{"checked:1"}
	const notObject = "credo issue is not a JSON object (kind decode)"
	const notString = "credo issue check is not a string (kind decode)"
	for _, c := range []struct {
		name   string
		issues string
		line2  bool
		want   issueOutcome
	}{
		{"line_no null", `{"check":"X.Other","line_no":null,"message":"m"}`, false, issueOutcome{Context: ctx("lib/a.ex:None: [Other] m"), Records: checked}},
		{"line_no float", `{"check":"X.Other","line_no":3.0,"message":"m"}`, false, issueOutcome{Context: ctx("lib/a.ex:3.0: [Other] m"), Records: checked}},
		{"line_no exponent", `{"check":"X.Other","line_no":1e2,"message":"m"}`, false, issueOutcome{Context: ctx("lib/a.ex:1e2: [Other] m"), Records: checked}},
		{"line_no true", `{"check":"X.Other","line_no":true,"message":"m"}`, false, issueOutcome{Context: ctx("lib/a.ex:True: [Other] m"), Records: checked}},
		{"line_no false", `{"check":"X.Other","line_no":false,"message":"m"}`, false, issueOutcome{Context: ctx("lib/a.ex:False: [Other] m"), Records: checked}},
		{"line_no string", `{"check":"X.Other","line_no":"3","message":"m"}`, false, issueOutcome{Context: ctx("lib/a.ex:3: [Other] m"), Records: checked}},
		{"line_no absent", `{"check":"X.Other","message":"m"}`, false, issueOutcome{Context: ctx("lib/a.ex:None: [Other] m"), Records: checked}},
		{"message null", `{"check":"X.Other","line_no":1,"message":null}`, false, issueOutcome{Context: ctx("lib/a.ex:1: [Other] None"), Records: checked}},
		{"message float", `{"check":"X.Other","line_no":1,"message":2.50}`, false, issueOutcome{Context: ctx("lib/a.ex:1: [Other] 2.50"), Records: checked}},
		{"message bool", `{"check":"X.Other","line_no":1,"message":false}`, false, issueOutcome{Context: ctx("lib/a.ex:1: [Other] False"), Records: checked}},
		{"message absent", `{"check":"X.Other","line_no":1}`, false, issueOutcome{Context: ctx("lib/a.ex:1: [Other] None"), Records: checked}},
		{"message object", `{"check":"X.Other","line_no":1,"message":{"z": 1, "a": [1.0, "<"]}}`, false, issueOutcome{Context: ctx(`lib/a.ex:1: [Other] {"a":[1.0,"\u003c"],"z":1}`), Records: checked}},
		{"message escaped", `{"check":"X.Other","line_no":1,"message":"aé\n<b>"}`, false, issueOutcome{Context: ctx("lib/a.ex:1: [Other] aé\n<b>"), Records: checked}},
		{"check without dot", `{"check":"Other","line_no":1,"message":"m"}`, false, issueOutcome{Context: ctx("lib/a.ex:1: [Other] m"), Records: checked}},
		{"check absent", `{"line_no":1,"message":"m"}`, false, issueOutcome{Context: ctx("lib/a.ex:1: [] m"), Records: checked}},
		{"check blocking", `{"check":"Elixir.Buenzli.Credo.NoSystemClock","line_no":1,"message":"m"}`, false,
			issueOutcome{Block: []string{"Credo (blocking checks) on the lines you just changed; fix before continuing:\nlib/a.ex:1: [NoSystemClock] m"}, Records: checked}},
		{"check null reported", `{"check":null,"line_no":1,"message":"m"}`, false, issueOutcome{Err: notString, Records: checked}},
		{"check float reported", `{"check":3.0,"line_no":1,"message":"m"}`, false, issueOutcome{Err: notString, Records: checked}},
		{"check bool reported", `{"check":true,"line_no":1,"message":"m"}`, false, issueOutcome{Err: notString, Records: checked}},
		{"filename of every type", `{"check":"X.Other","line_no":1,"message":"m","filename":null},{"check":"X.Other","line_no":1,"message":"m","filename":3.0},` +
			`{"check":"X.Other","line_no":1,"message":"m","filename":true},{"check":"X.Other","line_no":1,"message":"m","filename":"lib/other.ex"},{"check":"X.Other","line_no":1,"message":"m"}`, false,
			issueOutcome{Context: ctx(strings.Repeat("lib/a.ex:1: [Other] m\n", 4) + "lib/a.ex:1: [Other] m"), Records: []string{"checked:5"}}},
		{"non-object issue", `1`, false, issueOutcome{Err: notObject}},
		{"null issue", `null`, false, issueOutcome{Err: notObject}},
		{"non-object issue after a good one", `{"check":"X.Other","line_no":1,"message":"m"},"x"`, false, issueOutcome{Err: notObject}},
		{"non-object issue, scoped", `{"check":"X.Other","line_no":9,"message":"m"},[]`, true, issueOutcome{Err: notObject}},
		{"scoped int", `{"check":"X.Other","line_no":2,"message":"m"}`, true, issueOutcome{Context: ctx("lib/a.ex:2: [Other] m"), Records: checked}},
		{"scoped float", `{"check":"X.Other","line_no":2.0,"message":"m"}`, true, issueOutcome{Context: ctx("lib/a.ex:2.0: [Other] m"), Records: checked}},
		{"scoped fraction", `{"check":"X.Other","line_no":2.5,"message":"m"}`, true, issueOutcome{Records: []string{"checked:0"}}},
		{"scoped string", `{"check":"X.Other","line_no":"2","message":"m"}`, true, issueOutcome{Records: []string{"checked:0"}}},
		{"scoped null", `{"check":"X.Other","line_no":null,"message":"m"}`, true, issueOutcome{Records: []string{"checked:0"}}},
		{"scoped absent", `{"check":"X.Other","message":"m"}`, true, issueOutcome{Records: []string{"checked:0"}}},
		{"scoped true is line 1", `{"check":"X.Other","line_no":true,"message":"m"}`, true, issueOutcome{Records: []string{"checked:0"}}},
		{"non-string check unreported", `{"check":7,"line_no":5,"message":"m"},{"check":"X.Other","line_no":2,"message":"m"}`, true,
			issueOutcome{Context: ctx("lib/a.ex:2: [Other] m"), Records: checked}},
		{"non-string check reported", `{"check":7,"line_no":2,"message":"m"}`, true, issueOutcome{Err: notString, Records: checked}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := runReport(t, c.issues, c.line2)
			if diff := cmp.Diff(c.want, got); diff != "" {
				t.Errorf("Handle on issues %s (-want +got):\n%s", c.issues, diff)
			}
		})
	}
}

// TestOnChangedLinesAllReturnsACopy: for the whole file the result is a new slice; appending to it
// leaves the caller's issues unchanged.
func TestOnChangedLinesAllReturnsACopy(t *testing.T) {
	issues := make([]credoIssue, 2, 4) // spare capacity: an append to the input's own slice would write into it
	issues[0], issues[1] = issue("A", 2, "a"), issue("B", 5, "b")
	want := slices.Clone(issues)
	got := onChangedLines(issues, nil, true)
	got = append(got, issue("C", 7, "c"))
	got[0] = issue("D", 9, "d")
	if diff := cmp.Diff(want, issues); diff != "" || len(issues) != 2 {
		t.Errorf("issues (len %d) after a change to onChangedLines' result (-want +got):\n%s", len(issues), diff)
	}
	if spare := issues[:3][2]; spare.LineNo != nil {
		t.Errorf("the append to the result wrote into the input's spare capacity: %v", spare)
	}
}

func TestOnChangedLines(t *testing.T) {
	noLine := credoIssue{Check: raw(`"Elixir.Buenzli.Credo.X"`), Message: raw(`"m"`)}
	issues := []credoIssue{issue("A", 2, "a"), issue("B", 5, "b"), noLine}
	for _, tc := range []struct {
		name  string
		lines map[int]bool
		all   bool
		want  []credoIssue
	}{
		{"a changed line keeps its issue", map[int]bool{2: true, 3: true}, false, []credoIssue{issues[0]}},
		{"no changed line keeps none", map[int]bool{}, false, nil},
		{"the whole file keeps all, even one with no line", nil, true, issues},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := onChangedLines(issues, tc.lines, tc.all)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("onChangedLines(%d issues, %v, %v) mismatch (-want +got):\n%s", len(issues), tc.lines, tc.all, diff)
			}
		})
	}
}

// TestAnEditThroughALinkedRootIsChecked: an edit path spelled through a link to the project root is
// inside the root.
func TestAnEditThroughALinkedRootIsChecked(t *testing.T) {
	s := newSandbox(t)
	link := filepath.Join(filepath.Dir(s.root), "link")
	if err := os.Symlink(s.root, link); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	ev := model.Event{Kind: "post_edit", Root: s.root, Edits: []model.EditedFile{whole(filepath.Join(link, "lib", "a.ex"))}}
	if _, err := s.hook.handle(t.Context(), ev, model.HookEnv{}); err != nil {
		t.Fatal(err)
	}
	if !s.ranMix() {
		t.Fatalf("mix did not run; log=%v", s.logEntries(t))
	}
}
