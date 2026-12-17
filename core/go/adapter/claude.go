package adapter

import (
	"context"

	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// claudeNewTexts: Edit gives its new_string; MultiEdit the new_string of every edits item that is
// an object with a string new_string (other items are skipped), [] for a list without one; nil
// (scope by the diff against HEAD) for Write and when the field is missing or of the wrong type.
func claudeNewTexts(tool string, in claudeToolInput) []string {
	switch tool {
	case "Edit":
		if in.newString.ok {
			return []string{in.newString.text}
		}
	case "MultiEdit":
		if in.edits == nil {
			return nil
		}
		texts := []string{}
		for _, raw := range in.edits {
			var item jsonObject
			_ = item.UnmarshalJSON(raw) // never fails: a non-object item has no new_string
			var s jsonOptText
			item.read("new_string", &s)
			if s.ok {
				texts = append(texts, s.text)
			}
		}
		return texts
	}
	return nil
}

// claudeEvent is the neutral Event of a Claude Code payload p (decoded from the object payload).
// Fields read, each a fact row of harnesses/claude/README.md: cwd and session_id (K2), tool_use_id
// (K4), source (K1), agent_id and agent_type (K2; subagent start and the tool events), the whole InstructionsLoaded payload (K3),
// tool_name, tool_input.file_path, tool_input.new_string (K5), tool_input.edits[].new_string (K7,
// fallback). Each field is read leniently (payload.go): a wrong-typed field reads as absent.
func claudeEvent(ctx context.Context, kind model.EventKind, p claudePayload, payload jsonObject) (model.Event, bool) {
	if !toolMatches(kind, model.Claude, p.toolName) || (kind == model.PostEdit && p.toolInput.filePath == "") {
		return model.Event{}, false
	}
	cwd := payloadCwd(p.commonPayload)
	ev := newEvent(ctx, kind, model.Claude, p.commonPayload, cwd)
	ev.Command = shellCommand(ctx, model.Claude, kind, string(p.toolInput.command))
	switch kind {
	case model.SubagentStart, model.PostEdit, model.PreShell, model.PostShell:
		// agent_id and agent_type name the subagent a tool hook fired in (absent in the main
		// agent); the reported set of the finding hooks is kept per agent.
		ev.AgentID, ev.AgentType = string(p.agentID), string(p.agentType)
	}
	switch kind {
	case model.PostEdit:
		path := string(p.toolInput.filePath)
		ev.Edits = edited([]pathTexts{{path, claudeNewTexts(p.toolName.text, p.toolInput)}}, cwd)
	case model.InstructionsLoaded:
		ev.Record = payload.record()
	}
	return ev, true
}
