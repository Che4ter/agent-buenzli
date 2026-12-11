package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// The characterization of the payload reading, written before the typed payloads replaced
// map[string]any so the refactor could not change what a handler gets: for both harnesses
// and every event of harnesses/hook-events.json, each field the mappings read with its right type,
// an empty string, a wrong type (number, bool, list, object, null) and absent; the top-level shapes
// a payload can have; and the payload fixtures of harnesses/test/fixtures/. Each case runs through
// Run (the event a handler gets, or the skip record of the log) and Explain (the payload section of
// the report). The snapshot in testdata was written on the code before the typed payloads and pins
// what that code did; regenerate it only for a change a task names: go test -run
// TestPayloadCharacterization ./core/go/adapter -update.

var update = flag.Bool("update", false, "rewrite the payload characterization snapshot")

const characterizationGolden = "testdata/payload_characterization.golden.json"

// captured is the event the capture handler got in the last Run.
var captured *model.Event

// captureHandlers is the handler table of the capture handler.
var captureHandlers = map[string]model.Handler{
	"test.payloadcapture": func(_ context.Context, ev model.Event, _ model.HookEnv) (model.Decision, error) {
		captured = &ev
		return model.Decision{}, nil
	},
}

// payloadCase is one payload for one harness event.
type payloadCase struct {
	name    string
	harness model.Harness
	kind    model.EventKind
	raw     string // the payload; "$TMP" stands for the JSON-escaped temp folder
}

// caseResult is what the snapshot holds for one case: the event a handler got (nil: none ran), the
// adapter's log records and the payload section of the explain report.
type caseResult struct {
	Event   *eventView       `json:"event,omitempty"`
	Log     []map[string]any `json:"log,omitempty"`
	Explain []string         `json:"explain"`
}

// eventView is a model.Event with its empty strings left out; Edits keeps nil (absent) apart from
// an empty list.
type eventView struct {
	Kind      model.EventKind     `json:"kind"`
	Harness   model.Harness       `json:"harness"`
	Cwd       string              `json:"cwd,omitempty"`
	Start     string              `json:"start,omitempty"`
	Root      string              `json:"root,omitempty"`
	SessionID string              `json:"session_id,omitempty"`
	AgentID   string              `json:"agent_id,omitempty"`
	AgentType string              `json:"agent_type,omitempty"`
	ToolUseID string              `json:"tool_use_id,omitempty"`
	Source    string              `json:"source,omitempty"`
	Edits     *[]model.EditedFile `json:"edits,omitempty"`
	Record    map[string]any      `json:"record"`
}

func viewOf(ev *model.Event) *eventView {
	if ev == nil {
		return nil
	}
	v := &eventView{Kind: ev.Kind, Harness: ev.Harness, Cwd: ev.Cwd, Start: ev.Start, Root: ev.Root, SessionID: ev.SessionID,
		AgentID: ev.AgentID, AgentType: ev.AgentType, ToolUseID: ev.ToolUseID, Source: ev.Source, Record: ev.Record}
	if ev.Edits != nil {
		v.Edits = &ev.Edits
	}
	return v
}

// characterizationBase is one harness event with the tool it is called for.
type characterizationBase struct {
	harness model.Harness
	kind    model.EventKind
	tool    string
}

func characterizationBases() []characterizationBase {
	return []characterizationBase{
		{model.Claude, model.SessionStart, "Bash"},
		{model.Claude, model.SubagentStart, "Bash"},
		{model.Claude, model.InstructionsLoaded, "Bash"},
		{model.Claude, model.PreShell, "Bash"},
		{model.Claude, model.PostShell, "PowerShell"},
		{model.Claude, model.PostEdit, "Edit"},
		{model.Claude, model.PostEdit, "MultiEdit"},
		{model.Claude, model.PostEdit, "Write"},
		{model.Codex, model.SessionStart, "Bash"},
		{model.Codex, model.SubagentStart, "Bash"},
		{model.Codex, model.PreShell, "exec_command"},
		{model.Codex, model.PostShell, "Bash"},
		{model.Codex, model.PostEdit, "apply_patch"},
	}
}

// basePayload holds every field any mapping reads, each with its right type.
func basePayload(tool string) map[string]any {
	return map[string]any{
		"cwd": "$TMP", "session_id": "s1", "tool_use_id": "u1", "source": "resume",
		"agent_id": "a1", "agent_type": "Explore", "tool_name": tool, "hook_event_name": "X",
		"extra": map[string]any{"float": json.Number("1.50"), "big": json.Number("12345678901234567890"), "esc": "<&>é"},
		"tool_input": map[string]any{
			"file_path":  "f.ex",
			"new_string": "n1",
			"edits":      []any{map[string]any{"new_string": "e1"}, map[string]any{"new_string": "e2"}},
			"command":    "*** Begin Patch\n*** Update File: p.ex\n@@\n*** Add File: q.ex\n+x\n*** End Patch\n",
			"workdir":    "sub",
		},
	}
}

// fieldValues are the values each field takes besides its right one ("absent" removes it).
var fieldValues = []struct {
	name  string
	value any
}{
	{"empty", ""}, {"number", json.Number("5")}, {"bool", true}, {"list", []any{"x"}},
	{"object", map[string]any{"x": "y"}}, {"null", nil}, {"absent", absentValue{}},
}

type absentValue struct{}

var topFields = []string{"cwd", "session_id", "tool_use_id", "source", "agent_id", "agent_type", "tool_name", "tool_input"}

// toolInputFields are varied on the events that read tool_input.
var toolInputFields = []string{"file_path", "new_string", "edits", "command", "workdir"}

func encodePayload(t *testing.T, m map[string]any) string {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		t.Fatalf("encode %v: %v", m, err)
	}
	return strings.TrimSpace(buf.String())
}

func withField(m map[string]any, path []string, value any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	if len(path) > 1 {
		inner, _ := out[path[0]].(map[string]any)
		out[path[0]] = withField(inner, path[1:], value)
		return out
	}
	if _, absent := value.(absentValue); absent {
		delete(out, path[0])
	} else {
		out[path[0]] = value
	}
	return out
}

func characterizationCases(t *testing.T) []payloadCase {
	t.Helper()
	var cases []payloadCase
	for _, b := range characterizationBases() {
		prefix := string(b.harness) + "/" + string(b.kind) + "/" + b.tool
		base := basePayload(b.tool)
		cases = append(cases, payloadCase{prefix + "/right", b.harness, b.kind, encodePayload(t, base)})
		fields := slicesOf(topFields)
		if b.kind == model.PostEdit || b.kind == model.PreShell || b.kind == model.PostShell {
			for _, f := range toolInputFields {
				fields = append(fields, "tool_input."+f)
			}
		}
		for _, f := range fields {
			for _, v := range fieldValues {
				p := withField(base, strings.Split(f, "."), v.value)
				cases = append(cases, payloadCase{prefix + "/" + f + "=" + v.name, b.harness, b.kind, encodePayload(t, p)})
			}
		}
	}
	// the items of a MultiEdit edits list, and the patch headers of an apply_patch text
	multi := basePayload("MultiEdit")
	for name, edits := range map[string]any{
		"mixed items": []any{map[string]any{"new_string": "a"}, json.Number("5"), map[string]any{"new_string": json.Number("7")},
			map[string]any{"x": "1"}, "s", nil, []any{"new_string"}, map[string]any{"new_string": ""}, map[string]any{"new_string": "b"}},
		"only wrong items": []any{json.Number("5"), map[string]any{"new_string": nil}},
		"no new_string":    []any{map[string]any{"old_string": "o"}},
	} {
		cases = append(cases, payloadCase{"claude/post_edit/MultiEdit/tool_input.edits=" + name, model.Claude, model.PostEdit,
			encodePayload(t, withField(multi, []string{"tool_input", "edits"}, edits))})
	}
	patch := basePayload("apply_patch")
	for name, cmd := range map[string]string{
		"move and delete": "*** Begin Patch\n*** Update File: old.ex\n*** Move to: new.ex\n*** Delete File: gone.ex\n*** Update File: p.ex\n*** End Patch\n",
		"crlf":            "*** Begin Patch\r\n*** Add File: c.ex\r\n+x\r\n*** End Patch\r\n",
		"no headers":      "echo hi",
		"absolute":        "*** Begin Patch\n*** Add File: $TMP/abs.ex\n*** End Patch\n",
	} {
		cases = append(cases, payloadCase{"codex/post_edit/apply_patch/tool_input.command=" + name, model.Codex, model.PostEdit,
			encodePayload(t, withField(patch, []string{"tool_input", "command"}, cmd))})
	}
	shell := basePayload("Bash")
	for name, wd := range map[string]string{"absolute folder": "$TMP/sub", "not a folder": "nope", "a file": "file.txt", "dot": "."} {
		cases = append(cases, payloadCase{"codex/post_shell/Bash/tool_input.workdir=" + name, model.Codex, model.PostShell,
			encodePayload(t, withField(shell, []string{"tool_input", "workdir"}, wd))})
	}
	// top-level shapes and key spelling, on one event per harness
	for _, h := range []model.Harness{model.Claude, model.Codex} {
		for name, raw := range map[string]string{
			"empty":            ``,
			"blank":            " \n",
			"not json":         `{"cwd":`,
			"two values":       `{} {}`,
			"trailing garbage": `{"cwd":"$TMP"} x`,
			"list":             `[]`,
			"null":             `null`,
			"string":           `"s"`,
			"number":           `5`,
			"bool":             `true`,
			"empty object":     `{}`,
			"padded object":    " \t{\"cwd\":\"$TMP\",\"session_id\":\"s\"}\n ",
			"duplicate key":    `{"cwd":5,"cwd":"$TMP","session_id":"a","session_id":7}`,
			"key case":         `{"CWD":"$TMP","Session_ID":"s","SOURCE":"startup","Tool_Use_Id":"u"}`,
			"escaped key":      `{"cwd":"$TMP","session_id":"sé"}`,
			"bad utf8":         "{\"cwd\":\"$TMP\",\"session_id\":\"a\xffb\"}",
		} {
			cases = append(cases, payloadCase{string(h) + "/session_start/shape=" + name, h, model.SessionStart, raw})
		}
		cases = append(cases, payloadCase{string(h) + "/post_edit/shape=key case tool_name", h, model.PostEdit,
			`{"cwd":"$TMP","Tool_Name":"Edit","tool_input":{"file_path":"f.ex"}}`})
	}
	cases = append(cases, payloadCase{"claude/post_edit/Edit/shape=key case file_path", model.Claude, model.PostEdit,
		`{"cwd":"$TMP","tool_name":"Edit","tool_input":{"File_Path":"f.ex","file_path":5}}`})
	cases = append(cases, payloadCase{"claude/instructions_loaded/shape=numbers", model.Claude, model.InstructionsLoaded,
		`{"cwd":"$TMP","n":1e400,"m":-0.0,"l":[1,2.50,{"x":null}],"s":"<"}`})
	return cases
}

func slicesOf(s []string) []string { return append([]string(nil), s...) }

// fixtureCases are the payload fixtures, each on the event its file name says, with its
// /tmp/demo_app paths moved into the temp folder.
func fixtureCases(t *testing.T) []payloadCase {
	t.Helper()
	events := map[string]model.EventKind{
		"instructions_loaded": model.InstructionsLoaded, "session_start": model.SessionStart,
		"subagent_start": model.SubagentStart, "pre_tool_use": model.PreShell,
		"post_tool_use_bash": model.PostShell, "post_tool_use_exec_command": model.PostShell,
		"post_tool_use": model.PostEdit,
	}
	prefixes := make([]string, 0, len(events))
	for p := range events {
		prefixes = append(prefixes, p)
	}
	sort.Slice(prefixes, func(i, j int) bool { return len(prefixes[i]) > len(prefixes[j]) })
	var cases []payloadCase
	for _, h := range []model.Harness{model.Claude, model.Codex} {
		dir := filepath.Join("..", "..", "..", "harnesses", "test", "fixtures", string(h))
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("ReadDir(%q): %v", dir, err)
		}
		for _, e := range entries {
			name := strings.TrimSuffix(e.Name(), ".json")
			raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				t.Fatalf("ReadFile(%q): %v", e.Name(), err)
			}
			for _, p := range prefixes {
				if strings.HasPrefix(name, p) {
					cases = append(cases, payloadCase{string(h) + "/fixture/" + name, h, events[p],
						strings.ReplaceAll(string(raw), "/tmp/demo_app", "$TMP")})
					break
				}
			}
		}
	}
	return cases
}

func TestPayloadCharacterization(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the snapshot holds POSIX paths; the golden cases skip Windows too")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"sub"} {
		_ = os.MkdirAll(filepath.Join(tmp, d), 0o755)
	}
	if err := os.WriteFile(filepath.Join(tmp, "file.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	pkg, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	pkg, _ = filepath.EvalSymlinks(pkg)
	_, repo := resolvedRoot(t, pkg)
	logPath := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", filepath.Join(t.TempDir(), "inst.log"))
	t.Setenv("BUENZLI_PROJECT_ROOT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	hooks := t.TempDir()
	var all []string
	for _, k := range model.Events() {
		all = append(all, string(k))
	}
	doc, _ := json.Marshal(map[string]any{"plugin": "golden", "hooks": []any{
		map[string]any{"name": "capture", "call": "test.payloadcapture", "events": all}}})
	if err := os.WriteFile(filepath.Join(hooks, "dispatch.json"), doc, 0o644); err != nil {
		t.Fatal(err)
	}
	escapedTmp, _ := json.Marshal(tmp)
	placeholders := strings.NewReplacer(tmp, "$TMP", pkg, "$PKG", repo, "$REPO")

	got := map[string]json.RawMessage{}
	cases := append(characterizationCases(t), fixtureCases(t)...)
	for _, c := range cases {
		raw := strings.ReplaceAll(c.raw, "$TMP", strings.Trim(string(escapedTmp), `"`))
		before, _ := os.ReadFile(logPath)
		captured = nil
		var out, errOut strings.Builder
		Run(t.Context(), Request{Harness: c.harness, Kind: string(c.kind), Stdin: strings.NewReader(raw), HooksDir: hooks, Stdout: &out, Stderr: &errOut,
			Handlers: captureHandlers})
		after, _ := os.ReadFile(logPath)
		res := caseResult{Event: viewOf(captured)}
		for _, line := range strings.Split(strings.TrimSpace(string(after[len(before):])), "\n") {
			var rec map[string]any
			if line == "" || json.Unmarshal([]byte(line), &rec) != nil || rec["hook"] != string(c.harness)+"_entry" {
				continue
			}
			delete(rec, "version")
			res.Log = append(res.Log, rec)
		}
		var rep strings.Builder
		Explain(t.Context(), Request{Harness: c.harness, Kind: string(c.kind), Stdin: strings.NewReader(raw), HooksDir: t.TempDir(), Stdout: &rep})
		// explain counts the bytes of an apply_patch text, which holds the temp folder: count it
		// as "$TMP", so the snapshot does not depend on the folder's length (t.TempDir's random suffix)
		shift := strings.Count(patchCommand(c.raw), "$TMP") * (len(strings.Trim(string(escapedTmp), `"`)) - len("$TMP"))
		res.Explain = payloadSection(patchBytes.ReplaceAllStringFunc(rep.String(), func(m string) string {
			n, _ := strconv.Atoi(patchBytes.FindStringSubmatch(m)[1])
			return fmt.Sprintf("apply_patch text (%d bytes", n-shift)
		}))
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(res); err != nil {
			t.Fatalf("%s: encode: %v", c.name, err)
		}
		if _, dup := got[c.name]; dup {
			t.Fatalf("duplicate case name %q", c.name)
		}
		got[c.name] = json.RawMessage(strings.TrimSpace(placeholders.Replace(buf.String())))
	}

	if *update {
		writeSnapshot(t, got)
		return
	}
	wantRaw, err := os.ReadFile(characterizationGolden)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", characterizationGolden, err)
	}
	var want map[string]json.RawMessage
	if err := json.Unmarshal(wantRaw, &want); err != nil {
		t.Fatalf("Unmarshal(%q): %v", characterizationGolden, err)
	}
	names := make([]string, 0, len(want)+len(got))
	for name := range want {
		names = append(names, name)
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if diff := cmp.Diff(indented(t, want[name]), indented(t, got[name])); diff != "" {
			t.Errorf("payload %s: Run/Explain result mismatch (-want +got):\n%s", name, diff)
		}
	}
}

// resolvedRoot is project.Resolve's answer for the package folder (the working folder of a payload
// without a usable cwd): it lies in this repo's worktree.
func resolvedRoot(t *testing.T, pkg string) (string, string) {
	t.Helper()
	dir := pkg
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return pkg, dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no git worktree above %q", pkg)
		}
		dir = parent
	}
}

// indented is a snapshot entry re-indented, so a diff compares lines; "" for a missing entry.
func indented(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	if raw == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		t.Fatalf("Indent: %v", err)
	}
	return buf.String()
}

// patchCommand is the tool_input.command string of a payload ("" when it has none).
func patchCommand(raw string) string {
	var p struct {
		ToolInput struct {
			Command any `json:"command"`
		} `json:"tool_input"`
	}
	if json.Unmarshal([]byte(raw), &p) != nil {
		return ""
	}
	s, _ := p.ToolInput.Command.(string)
	return s
}

// patchBytes is the byte count explain gives an apply_patch text.
var patchBytes = regexp.MustCompile(`apply_patch text \((\d+) bytes`)

// payloadSection is the "payload" section of an explain report.
func payloadSection(report string) []string {
	lines := strings.Split(report, "\n")
	for i, l := range lines {
		if l != "payload" {
			continue
		}
		var out []string
		for _, l := range lines[i+1:] {
			if l == "" {
				break
			}
			out = append(out, l)
		}
		return out
	}
	return nil
}

// writeSnapshot writes the cases one per line, sorted by name, so a change shows as a changed line.
func writeSnapshot(t *testing.T, got map[string]json.RawMessage) {
	t.Helper()
	names := make([]string, 0, len(got))
	for name := range got {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	buf.WriteString("{\n")
	for i, name := range names {
		key, _ := json.Marshal(name)
		buf.Write(key)
		buf.WriteString(": ")
		buf.Write(got[name])
		if i < len(names)-1 {
			buf.WriteString(",")
		}
		buf.WriteString("\n")
	}
	buf.WriteString("}\n")
	if err := os.WriteFile(characterizationGolden, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
