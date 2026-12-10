package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/dispatch"
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// Explain is `buenzli explain <harness> <kind>` (ADR 0006): the report of what the hooks
// would do for the payload on stdin, written to stdout as plain text. It makes the decisions of
// Run (the same payload mapping, the same dispatch and handlers) and acts on none of them: the
// caller mutes the logs (hooklog.Muted), handlers write no state and run no tool that writes.
// It never fails: a payload it cannot read is a line of the report (INPUT-01).
func Explain(harness, kind string, stdin io.Reader, hooksDir, dataDir string, stdout io.Writer) {
	rep := explain.New()
	func() {
		defer func() {
			if r := recover(); r != nil {
				rep.Section("explain failed")
				rep.Line(1, "internal error: %T (the hooks fail open on it)", r)
			}
		}()
		explainRun(rep, harness, kind, stdin, hooksDir, dataDir)
	}()
	_, _ = io.WriteString(stdout, rep.String())
}

func explainRun(rep *explain.Report, harness, kind string, stdin io.Reader, hooksDir, dataDir string) {
	rep.Line(0, "buenzli explain %s %s", harness, kind)
	rep.Section("payload")
	raw, err := readPayload(stdin)
	if errors.Is(err, errPayloadTooLarge) {
		rep.Line(1, "larger than %d bytes: the hooks would skip this event", MaxPayloadBytes)
		return
	}
	if err != nil {
		rep.Line(1, "stdin cannot be read (%T): the hooks would skip this event", err)
		return
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		rep.Line(1, "not JSON: the hooks would skip this event")
		return
	}
	if _, err := dec.Token(); err != io.EOF {
		rep.Line(1, "not JSON (data after the first value): the hooks would skip this event")
		return
	}
	payload, ok := doc.(map[string]any)
	if !ok {
		rep.Line(1, "not a JSON object: the hooks would skip this event")
		return
	}
	for _, f := range payloadFields(harness, kind) {
		f.report(rep, payload)
	}
	ev, ok := ToEvent(harness, kind, payload)
	if !ok {
		rep.Line(1, "the hooks would skip this payload: %s", skipReason(harness, kind, payload))
		return
	}
	rep.Section("project")
	rep.Line(1, "working folder: %s", ev.Cwd)
	rep.Line(1, "start folder: %s", ev.Start)
	rep.Line(1, "root: %s", rootText(ev))
	loaded := dispatch.Read(hooksDir) // read once: the limits and the entries (GO-16)
	b := BudgetFor(harness, kind, loaded.ContextLimits())
	dispatch.Explain(context.Background(), ev, loaded, dataDir, b, rep)
}

// rootText says how the project root was found (project.Resolve: the Git worktree of the working
// folder, else BUENZLI_PROJECT_ROOT, else none).
func rootText(ev model.Event) string {
	switch {
	case ev.Kind == "instructions_loaded":
		return "not resolved for this event (it only logs)"
	case ev.Root != "" && ev.Start == ev.Cwd:
		return ev.Root + " (git worktree of the start folder)"
	case ev.Root != "":
		return ev.Root + " (git worktree of BUENZLI_PROJECT_ROOT)"
	case ev.Start != ev.Cwd:
		return "none (BUENZLI_PROJECT_ROOT names a folder outside any git worktree)"
	}
	return "none (not in a git worktree, and BUENZLI_PROJECT_ROOT is not set or names no folder)"
}

func skipReason(harness, kind string, payload map[string]any) string {
	if !toolMatches(kind, harness, payload) {
		matcher := model.HarnessEvents[kind][harness].Matcher
		if name, ok := payload["tool_name"].(string); ok {
			return fmt.Sprintf("tool_name %q does not match %s", name, strings.Trim(matcher, "^$()"))
		}
		return "tool_name is missing or not a string, so it matches no " + matcher
	}
	if kind == "post_edit" && harness == "claude" {
		return "no file path to check (tool_input.file_path is missing, empty or not a string)"
	}
	return "the payload is not this event's"
}

// payloadField is one payload field a harness mapping reads.
type payloadField struct {
	path string // dotted
	note string // what a missing or unusable value means
	kind string // "", "patch"
}

func payloadFields(harness, kind string) []payloadField {
	fields := []payloadField{
		{path: "cwd", note: "the hooks use the working folder"},
		{path: "session_id", note: "rules sent once per session and the logs lose their session"},
	}
	switch kind {
	case "session_start":
		fields = append(fields, payloadField{path: "source", note: "every hook declared for the event runs"})
	case "subagent_start":
		if harness == "claude" {
			fields = append(fields, payloadField{path: "agent_id"}, payloadField{path: "agent_type"})
		}
	case "post_edit":
		fields = append(fields, payloadField{path: "tool_name", note: "the tool matcher fails"}, payloadField{path: "tool_use_id"})
		if harness == "codex" {
			fields = append(fields, payloadField{path: "tool_input.command", note: "no edited file is known", kind: "patch"})
		} else {
			fields = append(fields, payloadField{path: "tool_input.file_path", note: "the payload is skipped"})
		}
	case "pre_shell", "post_shell":
		fields = append(fields, payloadField{path: "tool_name", note: "the tool matcher fails"}, payloadField{path: "tool_use_id"})
		if harness == "codex" {
			fields = append(fields, payloadField{path: "tool_input.workdir", note: "the hooks use cwd"})
		}
	}
	return fields
}

func lookup(m map[string]any, dotted string) (any, bool) {
	var cur any = m
	for _, part := range strings.Split(dotted, ".") {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = obj[part]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func typeWord(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "a boolean"
	case json.Number:
		return "a number"
	case string:
		return "a string"
	case []any:
		return "a list"
	}
	return "an object"
}

// report adds the field's line: its value when the mapping reads it, else why it is ignored
// (INPUT-01: a field that cannot be read is reported, never silently dropped).
func (f payloadField) report(rep *explain.Report, payload map[string]any) {
	v, found := lookup(payload, f.path)
	suffix := ""
	if f.note != "" {
		suffix = "; " + f.note
	}
	switch s, isString := v.(string); {
	case !found:
		rep.Line(1, "%s: missing%s", f.path, suffix)
	case !isString:
		rep.Line(1, "%s: not a string (%s), ignored%s", f.path, typeWord(v), suffix)
	case s == "":
		rep.Line(1, "%s: empty, ignored%s", f.path, suffix)
	case f.kind == "patch":
		rep.Line(1, "%s: apply_patch text (%d bytes, %d file(s) named)", f.path, len(s), len(patchedFiles(s)))
	default:
		rep.Line(1, "%s: %s", f.path, s)
	}
}
