package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/instlog"
)

func TestVersion(t *testing.T) {
	var out, errb bytes.Buffer
	code := Main([]string{"version"}, strings.NewReader(""), &out, &errb)
	if code != 0 || out.String() != Version+"\n" {
		t.Errorf("code %d, stdout %q", code, out.String())
	}
}

func TestFetchRulesIsRouted(t *testing.T) {
	var out, errb bytes.Buffer
	code := Main([]string{"fetch-rules", "--elixir-config", "--bogus"}, strings.NewReader(""), &out, &errb)
	if code != 2 || errb.Len() != 0 || !strings.Contains(out.String(), `"kind": "config"`) {
		t.Errorf("code %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
}

func TestRulesCompareIsRouted(t *testing.T) {
	var out, errb bytes.Buffer
	if code := Main([]string{"rules", "compare", "--help"}, strings.NewReader(""), &out, &errb); code != 0 || !strings.Contains(out.String(), "usage: buenzli rules compare") {
		t.Errorf("code %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
	out.Reset()
	if code := Main([]string{"--help"}, strings.NewReader(""), &out, &errb); code != 0 || !strings.Contains(out.String(), "buenzli rules compare --root <dir>") {
		t.Errorf("--help lists rules compare: %q", out.String())
	}
}

func TestUnknownSubcommand(t *testing.T) {
	for _, args := range [][]string{{"nope"}, {}} {
		var out, errb bytes.Buffer
		code := Main(args, strings.NewReader(""), &out, &errb)
		if code != 2 || out.Len() != 0 || !strings.Contains(errb.String(), "usage") {
			t.Errorf("args %v: code %d, stdout %q, stderr %q", args, code, out.String(), errb.String())
		}
	}
}

func TestHookFailureBeforeTheRunLogsStageEntry(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	old := hooksDir
	hooksDir = func() (string, error) { return "", errors.New("no executable") }
	t.Cleanup(func() { hooksDir = old })
	var out, errb bytes.Buffer
	if code := Main([]string{"hook", "claude", "session_start"}, strings.NewReader("{}"), &out, &errb); code != 0 || out.Len() != 0 {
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
	if code := Main([]string{"hook"}, strings.NewReader(""), &out, &errb); code != 0 || out.Len() != 0 {
		t.Errorf("code %d stdout %q", code, out.String())
	}
	if raw, _ := os.ReadFile(logPath); !strings.Contains(string(raw), `"stage":"entry"`) {
		t.Errorf("log %s", raw)
	}
}

// The build sets cli.Version (-X); the two logs read it through their own variable (they cannot
// import cli), so the cli package hands it over at start.
func TestLogsShareTheBuildVersion(t *testing.T) {
	if hooklog.Version != Version || instlog.Version != Version {
		t.Errorf("hooklog %q, instlog %q, cli %q", hooklog.Version, instlog.Version, Version)
	}
}

func TestExplainHelpIsPlainTextExitZero(t *testing.T) {
	for _, args := range [][]string{{"explain", "--help"}, {"explain", "claude", "post_edit", "-h"}} {
		var out, errb bytes.Buffer
		if code := Main(args, strings.NewReader(""), &out, &errb); code != 0 || errb.Len() != 0 ||
			!strings.Contains(out.String(), "usage: buenzli explain <harness> <event>") {
			t.Errorf("%v: code %d, stdout %q, stderr %q", args, code, out.String(), errb.String())
		}
	}
}

func TestExplainUsageErrorsExitTwo(t *testing.T) {
	for _, args := range [][]string{{"explain"}, {"explain", "claude"}, {"explain", "claude", "post_edit", "x"},
		{"explain", "vim", "post_edit"}, {"explain", "claude", "bogus"}, {"explain", "codex", "instructions_loaded"}} {
		var out, errb bytes.Buffer
		if code := Main(args, strings.NewReader("{}"), &out, &errb); code != 2 || out.Len() != 0 ||
			!strings.Contains(errb.String(), "usage: buenzli explain") {
			t.Errorf("%v: code %d, stdout %q, stderr %q", args, code, out.String(), errb.String())
		}
	}
}

// A payload the hooks could not read is a line of the report (INPUT-01), the exit stays 0, nothing
// is logged and the logs are unmuted again afterwards.
func TestExplainUnreadablePayloadIsReportedAndLogsNothing(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	for _, payload := range []string{"", "not json", "[1]", `{"cwd": 5} trailing`} {
		var out, errb bytes.Buffer
		if code := Main([]string{"explain", "claude", "session_start"}, strings.NewReader(payload), &out, &errb); code != 0 || errb.Len() != 0 ||
			!strings.Contains(out.String(), "buenzli explain claude session_start") || !strings.Contains(out.String(), "the hooks would skip this event") {
			t.Errorf("%q: code %d, stdout %q, stderr %q", payload, code, out.String(), errb.String())
		}
	}
	if _, err := os.Stat(logPath); err == nil {
		t.Error("explain wrote the hook log")
	}
	if hooklog.Muted {
		t.Error("the logs stay muted after explain")
	}
}

func TestExplainReportsAFieldItCouldNotRead(t *testing.T) {
	var out, errb bytes.Buffer
	payload := `{"cwd": 42, "session_id": ["x"], "source": "startup"}`
	if code := Main([]string{"explain", "codex", "session_start"}, strings.NewReader(payload), &out, &errb); code != 0 {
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
		var out, errb bytes.Buffer
		code := Main(args, strings.NewReader(""), &out, &errb)
		if code != 0 || errb.Len() != 0 || !strings.Contains(out.String(), "buenzli fetch-rules") {
			t.Errorf("args %v: code %d, stdout %q, stderr %q", args, code, out.String(), errb.String())
		}
	}
}
