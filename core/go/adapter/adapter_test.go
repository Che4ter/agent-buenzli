package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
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
		t.Run(c.name, func(t *testing.T) {
			out, errOut, code := Respond(context.Background(), c.ev, c.d, model.Budget{})
			if code != c.code || errOut != c.err || (c.contains == "") != (out == "") || !strings.Contains(out, c.contains) {
				t.Errorf("out %q err %q code %d", out, errOut, code)
			}
			if out != "" && !strings.HasSuffix(out, "}\n") {
				t.Errorf("response is not one line: %q", out)
			}
		})
	}
}

func TestRespondLogsADroppedContext(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	Respond(context.Background(), model.Event{Kind: "instructions_loaded", Harness: "claude"}, model.Decision{Context: []string{"x"}}, model.Budget{})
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
	code := Run(t.Context(), Request{Harness: "claude", Kind: "session_start", Stdin: brokenReader{}, HooksDir: t.TempDir(), Stdout: &out, Stderr: &errOut})
	raw, _ := os.ReadFile(logPath)
	if code != 0 || out.Len() != 0 || errOut.Len() != 0 {
		t.Errorf("code %d stdout %q stderr %q", code, out.String(), errOut.String())
	}
	for _, want := range []string{`"hook":"claude_entry"`, `"outcome":"error"`, `"stage":"adapter"`, `"event":"session_start"`, `"error":"other"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("log lacks %s: %s", want, raw)
		}
	}
}

// TestExplainNamesTheReadFailureByKind: explain prints the kind of a stdin read failure, never a Go
// type name.
func TestExplainNamesTheReadFailureByKind(t *testing.T) {
	var rep strings.Builder
	Explain(t.Context(), Request{Harness: "claude", Kind: "session_start", Stdin: brokenReader{}, HooksDir: t.TempDir(), Stdout: &rep})
	if !strings.Contains(rep.String(), "stdin cannot be read (other): the hooks would skip this event") {
		t.Errorf("explain:\n%s", rep.String())
	}
	rep.Reset()
	Explain(t.Context(), Request{Harness: "claude", Kind: "session_start", Stdin: iotest.ErrReader(os.ErrDeadlineExceeded), HooksDir: t.TempDir(), Stdout: &rep})
	if !strings.Contains(rep.String(), "stdin cannot be read (timeout): the hooks would skip this event") {
		t.Errorf("explain:\n%s", rep.String())
	}
}

// TestRunSkipsNonObjectPayloads: a payload that is no JSON object, or a tool the event does not
// match, is skipped. An unknown event string is TestRunUnknownEventLogsNoSuchEvent.
func TestRunSkipsNonObjectPayloads(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	for _, c := range []struct {
		harness     model.Harness
		kind, stdin string
	}{
		{"claude", "session_start", ``},
		{"claude", "session_start", `[]`}, {"claude", "session_start", `{} {}`}, {"claude", "post_edit", `{"tool_name":"Bash"}`},
	} {
		t.Run(string(c.harness)+" "+c.kind+" "+c.stdin, func(t *testing.T) {
			var out, errOut strings.Builder
			if code := Run(t.Context(), Request{Harness: c.harness, Kind: c.kind, Stdin: strings.NewReader(c.stdin), HooksDir: t.TempDir(), Stdout: &out, Stderr: &errOut}); code != 0 || out.Len()+errOut.Len() != 0 {
				t.Errorf("%v: code %d out %q err %q", c, code, out.String(), errOut.String())
			}
		})
	}
	raw, _ := os.ReadFile(logPath)
	if n := strings.Count(string(raw), `"outcome":"skipped"`); n != 4 {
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

// TestReadPayloadBoundary: exactly the cap is read whole; one byte more is errPayloadTooLarge (M4:
// an off-by-one at the cap).
func TestReadPayloadBoundary(t *testing.T) {
	at := strings.Repeat("x", 64)
	got, err := readPayload(strings.NewReader(at), 64)
	if err != nil || string(got) != at {
		t.Errorf("at the cap: %q, %v", got, err)
	}
	got, err = readPayload(strings.NewReader(at+"y"), 64)
	if !errors.Is(err, errPayloadTooLarge) || got != nil {
		t.Errorf("one byte over: %q, %v", got, err)
	}
}

// TestRunSkipsAPayloadOverTheCap: stdin is read up to the payload cap (lowered to 64 through the
// options); a larger payload (here one that never ends) is skipped with one log line and no output,
// failing open; explain says the same.
func TestRunSkipsAPayloadOverTheCap(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	small := options{maxPayload: 64}
	var out, errOut strings.Builder
	if code := small.run(t.Context(), Request{Harness: "claude", Kind: "session_start", Stdin: endless{}, HooksDir: t.TempDir(), Stdout: &out, Stderr: &errOut}); code != 0 || out.Len()+errOut.Len() != 0 {
		t.Fatalf("code %d out %q err %q", code, out.String(), errOut.String())
	}
	raw, _ := os.ReadFile(logPath)
	if n := strings.Count(string(raw), `"reason":"payload is larger than 64 bytes"`); n != 1 {
		t.Errorf("%d log lines for the cap:\n%s", n, raw)
	}
	padded := `{"session_id":"s"}` + strings.Repeat(" ", 64-18)
	out.Reset()
	before, _ := os.ReadFile(logPath)
	if code := small.run(t.Context(), Request{Harness: "claude", Kind: "session_start", Stdin: strings.NewReader(padded), HooksDir: t.TempDir(), Stdout: &out, Stderr: &errOut}); code != 0 {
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
	small.explain(t.Context(), Request{Harness: "claude", Kind: "session_start", Stdin: endless{}, HooksDir: t.TempDir(), Stdout: &rep})
	if !strings.Contains(rep.String(), "larger than 64 bytes: the hooks would skip this event") {
		t.Errorf("explain:\n%s", rep.String())
	}
}

// stdoutProbe is a handler that records what os.Stdout is while it runs and writes a stray line.
var stdoutProbe struct {
	onStderr bool
	ran      bool
}

// probeHandlers is the handler table of the stdout probe.
var probeHandlers = map[string]model.Handler{
	"test.stdoutprobe": func(_ context.Context, _ model.Event, _ model.HookEnv) (model.Decision, error) {
		stdoutProbe.ran = true
		stdoutProbe.onStderr = os.Stdout == os.Stderr
		_, _ = os.Stdout.WriteString("")
		return model.Decision{Context: []string{"probe"}}, nil
	},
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
	Run(t.Context(), Request{Harness: "claude", Kind: "session_start", Stdin: strings.NewReader(`{}`), HooksDir: hooks, Stdout: &out, Stderr: &errOut,
		Handlers: probeHandlers})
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
		kind    model.EventKind
		harness model.Harness
		tool    string
		want    bool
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
		t.Run(string(c.harness)+"/"+string(c.kind)+"/"+c.tool, func(t *testing.T) {
			got := toolMatches(c.kind, c.harness, jsonOptText{text: c.tool, ok: true})
			if got != c.want {
				t.Errorf("%s/%s tool %q: matches %v, want %v", c.harness, c.kind, c.tool, got, c.want)
			}
		})
	}
	if toolMatches("post_edit", "claude", jsonOptText{}) || toolMatches("post_edit", "claude", readCommon(payloadOf(t, map[string]any{"tool_name": 5})).toolName) {
		t.Error("a payload without a string tool_name matches")
	}
	if !toolMatches("session_start", "claude", jsonOptText{}) {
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
	ev, ok := toEvent(t.Context(), "codex", "post_edit", payloadOf(t, map[string]any{"cwd": cwd, "tool_name": "apply_patch", "tool_input": map[string]any{"command": patch}}))
	if !ok || len(ev.Edits) != 2 || ev.Edits[0].Path != filepath.Join(cwd, "a.ex") || ev.Edits[1].Path != filepath.Join(cwd, "new.ex") || !ev.Edits[0].ByDiff {
		t.Errorf("ok %v edits %+v", ok, ev.Edits)
	}
}

func TestToEventClaudeNewTexts(t *testing.T) {
	cwd, _ := filepath.EvalSymlinks(t.TempDir())
	of := func(tool string, input map[string]any) model.EditedFile {
		input["file_path"] = "f.ex"
		ev, ok := toEvent(t.Context(), "claude", "post_edit", payloadOf(t, map[string]any{"cwd": cwd, "tool_name": tool, "tool_input": input}))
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

// TestRunUnknownEventLogsNoSuchEvent: an event string that is no event kind, or one the harness
// lacks, is skipped with the same log line as before the kinds were typed.
func TestRunUnknownEventLogsNoSuchEvent(t *testing.T) {
	for _, c := range []struct{ harness, kind string }{
		{"claude", "nope"}, {"claude", ""}, {"claude", "Post_edit"}, {"codex", "instructions_loaded"},
	} {
		t.Run(c.harness+" "+c.kind, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "hook.log")
			t.Setenv("BUENZLI_CREDO_LOG", logPath)
			var out, errOut strings.Builder
			if code := Run(t.Context(), Request{Harness: model.Harness(c.harness), Kind: c.kind, Stdin: strings.NewReader(`{}`), HooksDir: t.TempDir(), Stdout: &out, Stderr: &errOut}); code != 0 || out.Len()+errOut.Len() != 0 {
				t.Errorf("code %d out %q err %q", code, out.String(), errOut.String())
			}
			raw, _ := os.ReadFile(logPath)
			for _, want := range []string{`"hook":"` + c.harness + `_entry"`, `"outcome":"skipped"`, `"reason":"no such event"`, `"event":"` + c.kind + `"`} {
				if !strings.Contains(string(raw), want) {
					t.Errorf("log lacks %s: %s", want, raw)
				}
			}
		})
	}
}

// TestExplainLogsNothingWhereRunLogs: the same payload and hooks folder (no dispatch.json, which a
// run logs as not readable) log a line under Run and none under Explain, whose run carries a muted
// logger; the instruction log stays empty too.
func TestExplainLogsNothingWhereRunLogs(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", filepath.Join(t.TempDir(), "inst.log"))
	payload := `{"cwd":"` + filepath.ToSlash(t.TempDir()) + `","session_id":"s","source":"startup"}`
	var out strings.Builder
	Explain(t.Context(), Request{Harness: "claude", Kind: "session_start", Stdin: strings.NewReader(payload), HooksDir: t.TempDir(), Stdout: &out})
	if _, err := os.Stat(logPath); err == nil {
		raw, _ := os.ReadFile(logPath)
		t.Fatalf("explain wrote the hook log:\n%s", raw)
	}
	var errOut strings.Builder
	out.Reset()
	if code := Run(t.Context(), Request{Harness: "claude", Kind: "session_start", Stdin: strings.NewReader(payload), HooksDir: t.TempDir(), Stdout: &out, Stderr: &errOut}); code != 0 {
		t.Fatalf("run: code %d", code)
	}
	if raw, _ := os.ReadFile(logPath); !strings.Contains(string(raw), "not readable") {
		t.Errorf("the run logged no dispatch line, so the explain half proves nothing: %q", raw)
	}
}

// The binary's payload cap is 16 MiB (rule INPUT-03); the zero options carry it.
func TestDefaultPayloadCap(t *testing.T) {
	if got := (options{}).payloadCap(); got != 16<<20 {
		t.Errorf("payload cap %d, want %d", got, 16<<20)
	}
}

// payloadOf is v as the one decode of a payload gives it.
func payloadOf(t *testing.T, v map[string]any) jsonObject {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("Marshal(%v): %v", v, err)
	}
	o, problem := decodePayload(raw)
	if problem != payloadOK {
		t.Fatalf("decodePayload(%s): problem %d", raw, problem)
	}
	return o
}

// TestLenientPayloadTypes: each lenient type keeps its own JSON type and reads every other value
// (null included) as absent, never as an error.
func TestLenientPayloadTypes(t *testing.T) {
	values := []string{`"s"`, `""`, `5`, `1.5`, `true`, `null`, `[]`, `["s"]`, `{}`, `{"a":"b"}`}
	for _, in := range values {
		var text jsonText
		var opt jsonOptText
		var list jsonList
		var obj jsonObject
		for _, u := range []json.Unmarshaler{&text, &opt, &list, &obj} {
			if err := u.UnmarshalJSON([]byte(in)); err != nil {
				t.Errorf("%T.UnmarshalJSON(%s) = %v, want nil", u, in, err)
			}
		}
		wantText := map[string]jsonText{`"s"`: "s"}[in]
		wantOpt := map[string]jsonOptText{`"s"`: {"s", true}, `""`: {"", true}}[in]
		wantList := map[string]jsonList{`[]`: {}, `["s"]`: {json.RawMessage(`"s"`)}}[in]
		wantObj := map[string]jsonObject{`{}`: {}, `{"a":"b"}`: {"a": json.RawMessage(`"b"`)}}[in]
		if text != wantText || opt != wantOpt {
			t.Errorf("UnmarshalJSON(%s): jsonText %q, jsonOptText %+v; want %q, %+v", in, text, opt, wantText, wantOpt)
		}
		if diff := cmp.Diff(wantList, list); diff != "" || (wantList == nil) != (list == nil) {
			t.Errorf("jsonList.UnmarshalJSON(%s) = %#v (-want +got):\n%s", in, list, diff)
		}
		if diff := cmp.Diff(wantObj, obj); diff != "" || (wantObj == nil) != (obj == nil) {
			t.Errorf("jsonObject.UnmarshalJSON(%s) = %#v (-want +got):\n%s", in, obj, diff)
		}
	}
}

// TestDecodePayloadProblems: the one decode tells a payload that is no JSON, one with data after
// its value and one that is no object apart, in the order Run and Explain report them.
func TestDecodePayloadProblems(t *testing.T) {
	for in, want := range map[string]payloadProblem{
		``: notJSON, `{`: notJSON, `{"a":}`: notJSON, `{} {}`: trailingData, `[] {}`: trailingData, `{} x`: trailingData,
		`[]`: notObject, `null`: notObject, `"s"`: notObject, `5`: notObject, `true`: notObject, `[1,{"a":2}]`: notObject,
		`{}`: payloadOK, " {\"a\":[1]} \n": payloadOK,
	} {
		if _, got := decodePayload([]byte(in)); got != want {
			t.Errorf("decodePayload(%q) = problem %d, want %d", in, got, want)
		}
	}
}

func TestClaudePreShellCommand(t *testing.T) {
	for _, tool := range []string{"Bash", "PowerShell"} {
		t.Run(tool, func(t *testing.T) {
			ev, ok := toEvent(t.Context(), "claude", "pre_shell", payloadOf(t, map[string]any{"cwd": t.TempDir(), "tool_name": tool, "tool_input": map[string]any{"command": "git commit -m x"}}))
			if !ok || ev.Command != "git commit -m x" {
				t.Errorf("toEvent = %q, %v, want Command %q", ev.Command, ok, "git commit -m x")
			}
		})
	}
}

func TestCodexShellCommand(t *testing.T) {
	cases := []struct {
		name    string
		tool    string
		command any
		want    string
	}{
		{"string", "Bash", "git commit -m x", "git commit -m x"},
		{"argv", "exec_command", []any{"git", "commit", "-m", "x"}, "git commit -m x"},
		{"argv with a non-string item", "exec_command", []any{"git", 1, "x"}, "git x"},
		{"wrong type", "exec_command", 7, ""},
		{"oversized", "Bash", strings.Repeat("a", maxCommandBytes+10), strings.Repeat("a", maxCommandBytes)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ev, ok := toEvent(t.Context(), "codex", "post_shell", payloadOf(t, map[string]any{"cwd": t.TempDir(), "tool_name": c.tool, "tool_input": map[string]any{"command": c.command}}))
			if !ok || ev.Command != c.want {
				t.Errorf("toEvent Command = %d bytes (ok %v), want %d bytes", len(ev.Command), ok, len(c.want))
			}
		})
	}
}

func TestEditHasNoCommand(t *testing.T) {
	cwd := t.TempDir()
	ev, ok := toEvent(t.Context(), "claude", "post_edit", payloadOf(t, map[string]any{"cwd": cwd, "tool_name": "Edit", "tool_input": map[string]any{"file_path": "a.go", "command": "x"}}))
	if !ok || ev.Command != "" {
		t.Errorf("claude edit Command = %q, want empty", ev.Command)
	}
	ev, ok = toEvent(t.Context(), "codex", "post_edit", payloadOf(t, map[string]any{"cwd": cwd, "tool_name": "apply_patch", "tool_input": map[string]any{"command": "*** Add File: a.go\n"}}))
	if !ok || ev.Command != "" {
		t.Errorf("codex patch Command = %q, want empty", ev.Command)
	}
}

func TestShellCommandCutLogsAndKeepsRunes(t *testing.T) {
	big := strings.Repeat("a", maxCommandBytes-1) + "é" + "tail" // é straddles the cap
	cases := []struct {
		harness, tool string
		command       any
	}{
		{"claude", "Bash", big},
		{"codex", "Bash", big},
		{"codex", "exec_command", []any{big}},
	}
	for _, c := range cases {
		t.Run(c.harness+"/"+c.tool, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "hook.log")
			t.Setenv("BUENZLI_CREDO_LOG", logPath)
			ev, ok := toEvent(t.Context(), model.Harness(c.harness), "pre_shell", payloadOf(t, map[string]any{"cwd": t.TempDir(), "tool_name": c.tool, "tool_input": map[string]any{"command": c.command}}))
			if want := strings.Repeat("a", maxCommandBytes-1); !ok || ev.Command != want {
				t.Errorf("toEvent Command = %d bytes (valid UTF-8 %v, ok %v), want %d bytes", len(ev.Command), utf8.ValidString(ev.Command), ok, len(want))
			}
			raw, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatalf("read log: %v", err)
			}
			var rec map[string]any
			if err := json.Unmarshal(raw, &rec); err != nil {
				t.Fatalf("log %q: %v", raw, err)
			}
			want := map[string]any{"hook": c.harness + "_entry", "event": "pre_shell", "skipped": "command truncated", "bytes": float64(len(big))}
			for k, v := range want {
				if rec[k] != v {
					t.Errorf("log %s = %v, want %v", k, rec[k], v)
				}
			}
		})
	}
}

func TestCutAtRune(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"abc", 5, "abc"},
		{"abc", 2, "ab"},
		{"aé", 2, "a"},
		{"a€b", 3, "a"},
		{"a€b", 4, "a€"},
		{"€", 1, ""},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%q/%d", c.in, c.n), func(t *testing.T) {
			if got := cutAtRune(c.in, c.n); got != c.want {
				t.Errorf("cutAtRune(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
			}
		})
	}
}

func TestExplainShellCommandField(t *testing.T) {
	big := strings.Repeat("a", maxCommandBytes+1)
	note := fmt.Sprintf("; the hooks see the first %d bytes", maxCommandBytes)
	cases := []struct {
		name    string
		harness model.Harness
		command any
		want    string
	}{
		{"claude list is not read", model.Claude, []any{"git", "commit"}, "  tool_input.command: not a string (a list), ignored; no command text for the hooks"},
		{"codex list", model.Codex, []any{"git", "commit"}, "  tool_input.command: argv list (2 items)"},
		{"codex list cut", model.Codex, []any{big}, "  tool_input.command: argv list (1 items)" + note},
		{"claude string cut", model.Claude, big, fmt.Sprintf("  tool_input.command: shell command (%d bytes)", len(big)) + note},
		{"codex string", model.Codex, "git commit", "  tool_input.command: shell command (10 bytes)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			payload := payloadOf(t, map[string]any{"tool_input": map[string]any{"command": c.command}})
			for _, f := range payloadFields(c.harness, model.PreShell) {
				if f.path != "tool_input.command" {
					continue
				}
				rep := explain.New()
				f.report(rep, payload)
				if got := strings.TrimRight(rep.String(), "\n"); got != c.want {
					t.Errorf("report = %q, want %q", got, c.want)
				}
			}
		})
	}
}
