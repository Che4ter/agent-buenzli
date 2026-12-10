package adapter

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/dispatch"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

func TestRespond(t *testing.T) {
	post := model.Event{Kind: "post_edit", Harness: "codex"}
	start := model.Event{Kind: "session_start", Harness: "claude"}
	shell := model.Event{Kind: "post_shell", Harness: "codex"}
	cases := []struct {
		name     string
		ev       model.Event
		d        model.Decision
		out      string
		err      string
		code     int
		contains string
	}{
		{"nothing", post, model.Decision{}, "", "", 0, ""},
		{"context", start, model.Decision{Context: []string{"a", "b"}}, "", "", 0,
			`{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"a\n\nb"}}`},
		{"codex context", shell, model.Decision{Context: []string{"a<b>"}}, "", "", 0,
			`"hookEventName":"PostToolUse","additionalContext":"a<b>"`},
		{"post_edit block", post, model.Decision{Block: []string{"no"}, Context: []string{"ctx"}}, "", "no\n\nctx\n", 2, ""},
		{"block off post_edit folds into context", shell, model.Decision{Block: []string{"no"}, Context: []string{"ctx"}}, "", "", 0,
			`"additionalContext":"no\n\nctx"`},
		{"context dropped", model.Event{Kind: "instructions_loaded", Harness: "claude"}, model.Decision{Context: []string{"x"}}, "", "", 0, ""},
	}
	t.Setenv("BUENZLI_CREDO_LOG", "")
	for _, c := range cases {
		out, errOut, code := Respond(c.ev, c.d, model.Budget{})
		if code != c.code || errOut != c.err || (c.contains == "") != (out == "") || !strings.Contains(out, c.contains) {
			t.Errorf("%s: out %q err %q code %d", c.name, out, errOut, code)
		}
		if out != "" && !strings.HasSuffix(out, "}\n") {
			t.Errorf("%s: response is not one line: %q", c.name, out)
		}
	}
}

func TestRespondLogsADroppedContext(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	Respond(model.Event{Kind: "instructions_loaded", Harness: "claude"}, model.Decision{Context: []string{"x"}}, model.Budget{})
	raw, _ := os.ReadFile(logPath)
	if !strings.Contains(string(raw), `"hook":"claude_entry"`) || !strings.Contains(string(raw), `"outcome":"dropped"`) {
		t.Errorf("log %s", raw)
	}
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestRunRecoversFromAFailingStage(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	var out, errOut strings.Builder
	code := Run("claude", "session_start", brokenReader{}, t.TempDir(), "", &out, &errOut)
	raw, _ := os.ReadFile(logPath)
	if code != 0 || out.Len() != 0 || errOut.Len() != 0 {
		t.Errorf("code %d stdout %q stderr %q", code, out.String(), errOut.String())
	}
	for _, want := range []string{`"hook":"claude_entry"`, `"outcome":"error"`, `"stage":"adapter"`, `"event":"session_start"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("log lacks %s: %s", want, raw)
		}
	}
}

func TestRunSkipsAnUnknownEventAndNonObjects(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	for _, c := range []struct{ harness, kind, stdin string }{
		{"codex", "instructions_loaded", `{}`}, {"claude", "nope", `{}`}, {"claude", "session_start", ``},
		{"claude", "session_start", `[]`}, {"claude", "session_start", `{} {}`}, {"claude", "post_edit", `{"tool_name":"Bash"}`},
	} {
		var out, errOut strings.Builder
		if code := Run(c.harness, c.kind, strings.NewReader(c.stdin), t.TempDir(), "", &out, &errOut); code != 0 || out.Len()+errOut.Len() != 0 {
			t.Errorf("%v: code %d out %q err %q", c, code, out.String(), errOut.String())
		}
	}
	raw, _ := os.ReadFile(logPath)
	if n := strings.Count(string(raw), `"outcome":"skipped"`); n != 6 {
		t.Errorf("%d skipped lines:\n%s", n, raw)
	}
}

// endless is a stdin that never ends: an uncapped read would never return.
type endless struct{}

func (endless) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = ' '
	}
	return len(b), nil
}

// TestReadPayloadBoundary: exactly MaxPayloadBytes is read whole; one byte more is
// errPayloadTooLarge (M4: an off-by-one at the cap).
func TestReadPayloadBoundary(t *testing.T) {
	old := MaxPayloadBytes
	MaxPayloadBytes = 64
	t.Cleanup(func() { MaxPayloadBytes = old })
	at := strings.Repeat("x", 64)
	got, err := readPayload(strings.NewReader(at))
	if err != nil || string(got) != at {
		t.Errorf("at the cap: %q, %v", got, err)
	}
	got, err = readPayload(strings.NewReader(at + "y"))
	if !errors.Is(err, errPayloadTooLarge) || got != nil {
		t.Errorf("one byte over: %q, %v", got, err)
	}
}

// TestRunSkipsAPayloadOverTheCap: stdin is read up to MaxPayloadBytes; a larger payload (here one
// that never ends) is skipped with one log line and no output, failing open; explain says the same.
func TestRunSkipsAPayloadOverTheCap(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	old := MaxPayloadBytes
	MaxPayloadBytes = 64
	t.Cleanup(func() { MaxPayloadBytes = old })
	var out, errOut strings.Builder
	if code := Run("claude", "session_start", endless{}, t.TempDir(), "", &out, &errOut); code != 0 || out.Len()+errOut.Len() != 0 {
		t.Fatalf("code %d out %q err %q", code, out.String(), errOut.String())
	}
	raw, _ := os.ReadFile(logPath)
	if n := strings.Count(string(raw), `"reason":"payload is larger than 64 bytes"`); n != 1 {
		t.Errorf("%d log lines for the cap:\n%s", n, raw)
	}
	padded := `{"session_id":"s"}` + strings.Repeat(" ", 64-18)
	out.Reset()
	before, _ := os.ReadFile(logPath)
	if code := Run("claude", "session_start", strings.NewReader(padded), t.TempDir(), "", &out, &errOut); code != 0 {
		t.Fatalf("a payload of exactly the cap: code %d", code)
	}
	// the event ran: the only line of this call is the dispatch step's (no dispatch.json in the
	// temp hooks folder), never a skip for the size, the JSON or the shape of the payload
	after, _ := os.ReadFile(logPath)
	if !bytes.HasPrefix(after, before) {
		t.Fatalf("the log was rewritten:\n%s", after)
	}
	added := strings.Split(strings.TrimSpace(string(after[len(before):])), "\n")
	if len(added) != 1 || !strings.Contains(added[0], `"hook":"dispatch"`) || strings.Contains(added[0], "payload") {
		t.Errorf("a payload of exactly the cap did not reach dispatch:\n%s", after[len(before):])
	}
	var rep strings.Builder
	Explain("claude", "session_start", endless{}, t.TempDir(), "", &rep)
	if !strings.Contains(rep.String(), "larger than 64 bytes: the hooks would skip this event") {
		t.Errorf("explain:\n%s", rep.String())
	}
}

// stdoutProbe is a handler that records what os.Stdout is while it runs and writes a stray line.
var stdoutProbe struct {
	onStderr bool
	ran      bool
}

func init() {
	dispatch.Register("test.stdoutprobe", func(_ context.Context, _ model.Event, _ model.HookEnv) model.Decision {
		stdoutProbe.ran = true
		stdoutProbe.onStderr = os.Stdout == os.Stderr
		_, _ = os.Stdout.WriteString("")
		return model.Decision{Context: []string{"probe"}}
	})
}

func TestRunPointsOsStdoutAtStderrWhileAHandlerRuns(t *testing.T) {
	hooks := t.TempDir()
	dispatchJSON := `{"plugin":"golden","hooks":[{"name":"p","call":"test.stdoutprobe","events":["session_start"]}]}`
	if err := os.WriteFile(filepath.Join(hooks, "dispatch.json"), []byte(dispatchJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	stdoutProbe.ran, stdoutProbe.onStderr = false, false
	before := os.Stdout
	var out, errOut strings.Builder
	Run("claude", "session_start", strings.NewReader(`{}`), hooks, "", &out, &errOut)
	if !stdoutProbe.ran {
		t.Fatal("the probe handler did not run")
	}
	if !stdoutProbe.onStderr {
		t.Error("os.Stdout was not os.Stderr while the handler ran")
	}
	if os.Stdout != before {
		t.Error("os.Stdout was not restored")
	}
	if !strings.Contains(out.String(), `"additionalContext":"probe"`) {
		t.Errorf("response %q", out.String())
	}
}

func TestToolMatcherIsAnchored(t *testing.T) {
	for _, c := range []struct {
		kind, harness, tool string
		want                bool
	}{
		{"post_edit", "codex", "apply_patch", true},
		{"post_edit", "codex", "apply_patch_x", false},
		{"post_edit", "codex", "xapply_patch", false},
		{"pre_shell", "claude", "Bash", true},
		{"pre_shell", "claude", "PowerShell", true},
		{"post_shell", "claude", "PowerShell", true},
		{"post_edit", "claude", "PowerShell", false},
		{"pre_shell", "codex", "PowerShell", false},
		{"pre_shell", "claude", "xPowerShell", false},
		{"pre_shell", "claude", "xBash", false},
		{"pre_shell", "claude", "Bashful", false},
		{"pre_shell", "codex", "Bash", true},
		{"pre_shell", "codex", "exec_command", true},
		{"pre_shell", "codex", "exec_command2", false},
		{"pre_shell", "codex", "xBash", false},
		{"post_edit", "claude", "Edit", true},
		{"post_edit", "claude", "Write", true},
		{"post_edit", "claude", "MultiEdit", true},
		{"post_edit", "claude", "MultiEditor", false},
		{"post_edit", "claude", "Writes", false},
		{"post_edit", "claude", "xEdit", false},
		{"post_edit", "claude", "", false},
	} {
		got := toolMatches(c.kind, c.harness, map[string]any{"tool_name": c.tool})
		if got != c.want {
			t.Errorf("%s/%s tool %q: matches %v, want %v", c.harness, c.kind, c.tool, got, c.want)
		}
	}
	if toolMatches("post_edit", "claude", map[string]any{}) || toolMatches("post_edit", "claude", map[string]any{"tool_name": 5}) {
		t.Error("a payload without a string tool_name matches")
	}
	if !toolMatches("session_start", "claude", map[string]any{}) {
		t.Error("an event without a matcher takes every payload")
	}
}

func TestAbsoluteUsesFilepathIsAbs(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	if err := os.Symlink(base, filepath.Join(base, "link")); err != nil {
		t.Skip("no symlinks:", err)
	}
	abs := filepath.Join(base, "x.ex")
	if got := absolute(abs, "/elsewhere"); got != abs {
		t.Errorf("absolute path taken against the base: %q", got)
	}
	if got := absolute("x.ex", base); got != abs {
		t.Errorf("relative path: %q", got)
	}
	// ".." is applied after the links are followed (Lenient), not lexically before
	if got := absolute("link"+string(filepath.Separator)+".."+string(filepath.Separator)+"x.ex", base); got != filepath.Join(filepath.Dir(base), "x.ex") {
		t.Errorf("link/..: %q", got)
	}
}

func TestToEventCodexPatchHeaders(t *testing.T) {
	cwd := t.TempDir()
	cwd, _ = filepath.EvalSymlinks(cwd)
	patch := "*** Begin Patch\n*** Add File: a.ex\n+x\n*** Update File: old.ex\n*** Move to: new.ex\n*** Delete File: gone.ex\n*** Update File: a.ex\n*** End Patch\n"
	ev, ok := ToEvent("codex", "post_edit", map[string]any{"cwd": cwd, "tool_name": "apply_patch", "tool_input": map[string]any{"command": patch}})
	if !ok || len(ev.Edits) != 2 || ev.Edits[0].Path != filepath.Join(cwd, "a.ex") || ev.Edits[1].Path != filepath.Join(cwd, "new.ex") || !ev.Edits[0].ByDiff {
		t.Errorf("ok %v edits %+v", ok, ev.Edits)
	}
}

func TestToEventClaudeNewTexts(t *testing.T) {
	cwd, _ := filepath.EvalSymlinks(t.TempDir())
	of := func(tool string, input map[string]any) model.EditedFile {
		input["file_path"] = "f.ex"
		ev, ok := ToEvent("claude", "post_edit", map[string]any{"cwd": cwd, "tool_name": tool, "tool_input": input})
		if !ok || len(ev.Edits) != 1 {
			t.Fatalf("%s: ok %v edits %v", tool, ok, ev.Edits)
		}
		return ev.Edits[0]
	}
	if e := of("Edit", map[string]any{"new_string": "n"}); e.ByDiff || len(e.NewTexts) != 1 || e.NewTexts[0] != "n" {
		t.Errorf("Edit %+v", e)
	}
	if e := of("Edit", map[string]any{"new_string": 3}); !e.ByDiff {
		t.Errorf("Edit with a non-string %+v", e)
	}
	if e := of("MultiEdit", map[string]any{"edits": []any{map[string]any{"new_string": "a"}, 5, map[string]any{"new_string": "b"}}}); e.ByDiff || len(e.NewTexts) != 2 {
		t.Errorf("MultiEdit %+v", e)
	}
	if e := of("MultiEdit", map[string]any{"edits": []any{}}); e.ByDiff || e.NewTexts == nil || len(e.NewTexts) != 0 {
		t.Errorf("MultiEdit without edits %+v", e)
	}
	if e := of("Write", map[string]any{"content": "c"}); !e.ByDiff {
		t.Errorf("Write %+v", e)
	}
}
