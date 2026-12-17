package adapter

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// The typed payloads (a typed struct per payload instead of map[string]any, so each field the
// mappings read is named once with its type). A payload is decoded once, into a jsonObject: its fields with
// their values still JSON. Each mapping then reads the fields it knows into its payload struct
// (claudePayload, codexPayload), each field into a lenient type whose UnmarshalJSON never fails: a
// field of the wrong type reads as absent, as the golden adapter cases and
// TestPayloadCharacterization pin, where decoding straight into a struct would drop the whole
// event on one wrong type. Keys match exactly: encoding/json's struct decoding would also take
// "CWD" for "cwd".

// payloadProblem is why a payload is not one the mappings read.
type payloadProblem int

const (
	payloadOK    payloadProblem = iota
	notJSON                     // the text does not parse as JSON
	trailingData                // more follows the first JSON value
	notObject                   // the value is JSON but no object (null included)
)

// decodePayload is the one decode of a payload: the object of its fields, or why it is none.
func decodePayload(raw []byte) (jsonObject, payloadProblem) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var fields map[string]json.RawMessage
	err := dec.Decode(&fields)
	var typeErr *json.UnmarshalTypeError
	if err != nil && !errors.As(err, &typeErr) { // a type error is a whole, valid value of another type
		return nil, notJSON
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, trailingData
	}
	if typeErr != nil || fields == nil {
		return nil, notObject
	}
	return fields, payloadOK
}

// jsonObject is a JSON object with its values undecoded; reading it decodes only the fields asked for.
type jsonObject map[string]json.RawMessage

// UnmarshalJSON keeps an object; any other value reads as no object (nil), without an error.
func (o *jsonObject) UnmarshalJSON(b []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(b, &fields) != nil {
		fields = nil
	}
	*o = fields
	return nil
}

// read decodes the field key into v, a lenient type; an absent field leaves v at its zero value.
func (o jsonObject) read(key string, v json.Unmarshaler) {
	if raw, ok := o[key]; ok {
		_ = v.UnmarshalJSON(raw) // a lenient type never fails
	}
}

// value is the field key as a generic value (numbers as json.Number), ok false when it is absent:
// the form the log record and the explain report take.
func (o jsonObject) value(key string) (any, bool) {
	raw, ok := o[key]
	if !ok {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	_ = dec.Decode(&v) // raw is one value of a payload that decoded whole, so it decodes again
	return v, true
}

// record is the whole object as a generic map: the log record of an instructions_loaded event.
func (o jsonObject) record() map[string]any {
	out := make(map[string]any, len(o))
	for key := range o {
		out[key], _ = o.value(key)
	}
	return out
}

// jsonText is a string field: a JSON string keeps its text, any other value reads as "".
type jsonText string

// UnmarshalJSON never fails.
func (t *jsonText) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) != nil {
		s = ""
	}
	*t = jsonText(s)
	return nil
}

// jsonOptText is a string field whose absence differs from "": ok is false when the field is
// absent or not a string (tool_name, whose matcher needs a string; new_string, where "" is a text).
type jsonOptText struct {
	text string
	ok   bool
}

// UnmarshalJSON never fails.
func (t *jsonOptText) UnmarshalJSON(b []byte) error {
	var s *string
	if json.Unmarshal(b, &s) != nil || s == nil {
		*t = jsonOptText{}
		return nil
	}
	*t = jsonOptText{text: *s, ok: true}
	return nil
}

// jsonList is a list field with its items undecoded: nil when the field is absent or not a list,
// empty (not nil) for [].
type jsonList []json.RawMessage

// UnmarshalJSON never fails.
func (l *jsonList) UnmarshalJSON(b []byte) error {
	var items []json.RawMessage
	if json.Unmarshal(b, &items) != nil {
		items = nil
	}
	*l = items
	return nil
}

// commonPayload holds the fields both harnesses read.
type commonPayload struct {
	cwd, sessionID, toolUseID, source jsonText
	toolName                          jsonOptText
}

func readCommon(o jsonObject) commonPayload {
	var p commonPayload
	o.read("cwd", &p.cwd)
	o.read("session_id", &p.sessionID)
	o.read("tool_use_id", &p.toolUseID)
	o.read("source", &p.source)
	o.read("tool_name", &p.toolName)
	return p
}

// claudePayload is what claudeEvent reads of a Claude Code payload.
type claudePayload struct {
	commonPayload
	agentID, agentType jsonText
	toolInput          claudeToolInput
}

type claudeToolInput struct {
	filePath  jsonText
	command   jsonText    // Bash, PowerShell
	newString jsonOptText // Edit
	edits     jsonList    // MultiEdit: objects with a new_string
}

func readClaude(o jsonObject) claudePayload {
	p := claudePayload{commonPayload: readCommon(o)}
	o.read("agent_id", &p.agentID)
	o.read("agent_type", &p.agentType)
	var in jsonObject // not an object: no field is read
	o.read("tool_input", &in)
	in.read("file_path", &p.toolInput.filePath)
	in.read("command", &p.toolInput.command)
	in.read("new_string", &p.toolInput.newString)
	in.read("edits", &p.toolInput.edits)
	return p
}

// codexPayload is what codexEvent reads of a Codex payload.
type codexPayload struct {
	commonPayload
	toolInput codexToolInput
}

type codexToolInput struct {
	command jsonText  // the apply_patch text
	shell   jsonShell // the shell call's command
	workdir jsonText  // the shell call's folder
}

func readCodex(o jsonObject) codexPayload {
	p := codexPayload{commonPayload: readCommon(o)}
	var in jsonObject
	o.read("tool_input", &in)
	in.read("command", &p.toolInput.command)
	in.read("command", &p.toolInput.shell)
	in.read("workdir", &p.toolInput.workdir)
	return p
}

// jsonShell is a shell call's command: a string, or an argv list whose string items are joined with
// spaces (items of another type are skipped); any other value reads as "".
type jsonShell string

// UnmarshalJSON never fails.
func (t *jsonShell) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = jsonShell(s)
		return nil
	}
	var items []json.RawMessage
	if json.Unmarshal(b, &items) != nil {
		*t = ""
		return nil
	}
	var words []string
	for _, raw := range items {
		var w string
		if json.Unmarshal(raw, &w) == nil {
			words = append(words, w)
		}
	}
	*t = jsonShell(strings.Join(words, " "))
	return nil
}
