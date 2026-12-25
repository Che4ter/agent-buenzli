package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/refresh"
)

func TestVersion(t *testing.T) {
	var out, errb bytes.Buffer
	code := Wiring{}.Main(t.Context(), []string{"version"}, strings.NewReader(""), &out, &errb)
	if code != 0 || out.String() != version.String()+"\n" {
		t.Errorf("code %d, stdout %q", code, out.String())
	}
}

func TestFetchRulesIsRouted(t *testing.T) {
	var out, errb bytes.Buffer
	code := Wiring{}.Main(t.Context(), []string{"fetch-rules", "--elixir-config", "--bogus"}, strings.NewReader(""), &out, &errb)
	if code != 2 || errb.Len() != 0 || !strings.Contains(out.String(), `"kind": "config"`) {
		t.Errorf("code %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
}

func TestRulesCompareIsRouted(t *testing.T) {
	var out, errb bytes.Buffer
	if code := (Wiring{}).Main(t.Context(), []string{"rules", "compare", "--help"}, strings.NewReader(""), &out, &errb); code != 0 || !strings.Contains(out.String(), "usage: buenzli rules compare") {
		t.Errorf("code %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
	out.Reset()
	if code := (Wiring{}).Main(t.Context(), []string{"--help"}, strings.NewReader(""), &out, &errb); code != 0 || !strings.Contains(out.String(), "buenzli rules compare --root <dir>") {
		t.Errorf("--help lists rules compare: %q", out.String())
	}
}

func TestUnknownSubcommand(t *testing.T) {
	for _, args := range [][]string{{"nope"}, {}} {
		t.Run(fmt.Sprint(args), func(t *testing.T) {
			var out, errb bytes.Buffer
			code := Wiring{}.Main(t.Context(), args, strings.NewReader(""), &out, &errb)
			if code != 2 || out.Len() != 0 || !strings.Contains(errb.String(), "usage") {
				t.Errorf("args %v: code %d, stdout %q, stderr %q", args, code, out.String(), errb.String())
			}
		})
	}
}

func TestHookFailureBeforeTheRunLogsStageEntry(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	noExe := func() (string, error) { return "", errors.New("no executable") }
	var out, errb bytes.Buffer
	if code := (Wiring{}).hook(t.Context(), noExe, []string{"claude", "session_start"}, strings.NewReader("{}"), &out, &errb); code != 0 || out.Len() != 0 {
		t.Errorf("code %d stdout %q", code, out.String())
	}
	raw, _ := os.ReadFile(logPath)
	for _, want := range []string{`"hook":"claude_entry"`, `"outcome":"error"`, `"stage":"entry"`, `"event":"session_start"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("log lacks %s: %s", want, raw)
		}
	}
}

func TestHookUnknownHarnessExitsZeroAndLogs(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	var out, errb bytes.Buffer
	if code := (Wiring{}).Main(t.Context(), []string{"hook"}, strings.NewReader(""), &out, &errb); code != 0 || out.Len() != 0 {
		t.Errorf("code %d stdout %q", code, out.String())
	}
	if raw, _ := os.ReadFile(logPath); !strings.Contains(string(raw), `"stage":"entry"`) {
		t.Errorf("log %s", raw)
	}
}

func TestExplainHelpIsPlainTextExitZero(t *testing.T) {
	for _, args := range [][]string{{"explain", "--help"}, {"explain", "claude", "post_edit", "-h"}} {
		t.Run(fmt.Sprint(args), func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := (Wiring{}).Main(t.Context(), args, strings.NewReader(""), &out, &errb); code != 0 || errb.Len() != 0 ||
				!strings.Contains(out.String(), "usage: buenzli explain <harness> <event>") {
				t.Errorf("%v: code %d, stdout %q, stderr %q", args, code, out.String(), errb.String())
			}
		})
	}
}

func TestExplainUsageErrorsExitTwo(t *testing.T) {
	for _, args := range [][]string{{"explain"}, {"explain", "claude"}, {"explain", "claude", "post_edit", "x"},
		{"explain", "vim", "post_edit"}, {"explain", "claude", "bogus"}, {"explain", "codex", "instructions_loaded"}} {
		t.Run(fmt.Sprint(args), func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := (Wiring{}).Main(t.Context(), args, strings.NewReader("{}"), &out, &errb); code != 2 || out.Len() != 0 ||
				!strings.Contains(errb.String(), "usage: buenzli explain") {
				t.Errorf("%v: code %d, stdout %q, stderr %q", args, code, out.String(), errb.String())
			}
		})
	}
}

// A payload the hooks could not read is a line of the report (rule INPUT-01), the exit stays 0, nothing
// is logged and the logs are unmuted again afterwards.
func TestExplainUnreadablePayloadIsReportedAndLogsNothing(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	for _, payload := range []string{"", "not json", "[1]", `{"cwd": 5} trailing`} {
		t.Run(fmt.Sprintf("%q", payload), func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := (Wiring{}).Main(t.Context(), []string{"explain", "claude", "session_start"}, strings.NewReader(payload), &out, &errb); code != 0 || errb.Len() != 0 ||
				!strings.Contains(out.String(), "buenzli explain claude session_start") || !strings.Contains(out.String(), "the hooks would skip this event") {
				t.Errorf("%q: code %d, stdout %q, stderr %q", payload, code, out.String(), errb.String())
			}
		})
	}
	if _, err := os.Stat(logPath); err == nil {
		t.Error("explain wrote the hook log")
	}
	// the mute was the explain run's own logger: a hook run of the same process still logs
	var out, errb bytes.Buffer
	if code := (Wiring{}).Main(t.Context(), []string{"hook", "nope", "session_start"}, strings.NewReader("{}"), &out, &errb); code != 0 {
		t.Fatalf("hook: code %d", code)
	}
	if raw, err := os.ReadFile(logPath); err != nil || !strings.Contains(string(raw), `"error":"unknown harness"`) {
		t.Errorf("the hook run after explain logged nothing: %q, %v", raw, err)
	}
}

func TestExplainReportsAFieldItCouldNotRead(t *testing.T) {
	var out, errb bytes.Buffer
	payload := `{"cwd": 42, "session_id": ["x"], "source": "startup"}`
	if code := (Wiring{}).Main(t.Context(), []string{"explain", "codex", "session_start"}, strings.NewReader(payload), &out, &errb); code != 0 {
		t.Fatalf("code %d, stderr %q", code, errb.String())
	}
	for _, want := range []string{"cwd: not a string (a number), ignored", "session_id: not a string (a list), ignored", "source: startup"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
}

func TestTopLevelHelpIsExitZeroOnStdout(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
		t.Run(fmt.Sprint(args), func(t *testing.T) {
			var out, errb bytes.Buffer
			code := Wiring{}.Main(t.Context(), args, strings.NewReader(""), &out, &errb)
			if code != 0 || errb.Len() != 0 || !strings.Contains(out.String(), "buenzli fetch-rules") {
				t.Errorf("args %v: code %d, stdout %q, stderr %q", args, code, out.String(), errb.String())
			}
		})
	}
}

// TestHookUnknownHarnessNameLogsIt: an unknown harness string from the command line is logged
// under its own name and never reaches the adapter.
func TestHookUnknownHarnessNameLogsIt(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	var out, errb bytes.Buffer
	if code := (Wiring{}).Main(t.Context(), []string{"hook", "vim", "post_edit"}, strings.NewReader("{}"), &out, &errb); code != 0 || out.Len()+errb.Len() != 0 {
		t.Errorf("code %d stdout %q stderr %q", code, out.String(), errb.String())
	}
	raw, _ := os.ReadFile(logPath)
	for _, want := range []string{`"hook":"vim_entry"`, `"outcome":"error"`, `"error":"unknown harness"`, `"stage":"entry"`, `"event":"post_edit"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("log lacks %s: %s", want, raw)
		}
	}
}

// TestExplainUnknownNamesExactMessages pins the stderr of an unknown harness and an unknown event.
func TestExplainUnknownNamesExactMessages(t *testing.T) {
	for args, first := range map[[2]string]string{
		{"vim", "post_edit"}:             "unknown harness \"vim\" (claude or codex)\n",
		{"Claude", "post_edit"}:          "unknown harness \"Claude\" (claude or codex)\n",
		{"claude", "bogus"}:              "claude has no event \"bogus\" (session_start, subagent_start, instructions_loaded, pre_shell, post_edit, post_shell)\n",
		{"codex", "instructions_loaded"}: "codex has no event \"instructions_loaded\" (session_start, subagent_start, pre_shell, post_edit, post_shell)\n",
	} {
		t.Run(fmt.Sprint(args), func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := (Wiring{}).Main(t.Context(), []string{"explain", args[0], args[1]}, strings.NewReader("{}"), &out, &errb); code != 2 || out.Len() != 0 ||
				errb.String() != first+explainUsage {
				t.Errorf("%v: code %d, stdout %q, stderr %q", args, code, out.String(), errb.String())
			}
		})
	}
}

func TestExplainAcceptsHarnessEventNames(t *testing.T) {
	run := func(event string) (int, string, string) {
		var out, errb bytes.Buffer
		code := (Wiring{}).Main(t.Context(), []string{"explain", "claude", event}, strings.NewReader("not json"), &out, &errb)
		return code, out.String(), errb.String()
	}
	wantCode, want, _ := run("session_start")
	if code, got, errs := run("SessionStart"); code != wantCode || got != want || errs != "" {
		t.Errorf("SessionStart: code %d, stdout %q, stderr %q; want the output of session_start %q", code, got, errs, want)
	}
	for _, name := range []string{"PostToolUse"} {
		code, out, errs := run(name)
		if code != 2 || out != "" || !strings.HasPrefix(errs, name+" is ") || !strings.Contains(errs, "; name one\n") {
			t.Errorf("%s: code %d, stdout %q, stderr %q", name, code, out, errs)
		}
	}
	if _, _, errs := run("PostToolUse"); !strings.HasPrefix(errs, "PostToolUse is post_edit or post_shell; name one\n") {
		t.Errorf("PostToolUse stderr = %q", errs)
	}
}

func TestRefreshIsRouted(t *testing.T) {
	var out, errb strings.Builder
	if code := (Wiring{}).Main(t.Context(), []string{"refresh", "--help"}, strings.NewReader(""), &out, &errb); code != 0 || !strings.Contains(out.String(), "usage: buenzli refresh [--root <dir>]") {
		t.Errorf("refresh --help = %d, %q, %q, want the help", code, out.String(), errb.String())
	}
	out.Reset()
	if code := (Wiring{}).Main(t.Context(), []string{"--help"}, strings.NewReader(""), &out, &errb); code != 0 || !strings.Contains(out.String(), "buenzli refresh [--root <dir>]") || !strings.Contains(out.String(), "rules and refresh") {
		t.Errorf("--help = %q, want it to list refresh", out.String())
	}
	movers := map[string]refresh.Mover{"other": nil}
	if got := (Wiring{Movers: movers}).refreshOptions().Movers; len(got) != 1 {
		t.Errorf("movers of the refresh = %v, want the wiring's", got)
	}
}
