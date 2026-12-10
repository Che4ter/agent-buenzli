package adapter

import "github.com/Che4ter/agent-buenzli/core/go/model"

// claudeNewTexts: Edit gives (new_string); MultiEdit every edits[].new_string; nil (scope by the
// diff against HEAD) for Write and when the fields are missing.
func claudeNewTexts(tool any, args map[string]any) []string {
	switch tool {
	case "Edit":
		if s, ok := args["new_string"].(string); ok {
			return []string{s}
		}
	case "MultiEdit":
		list, ok := args["edits"].([]any)
		if !ok {
			return nil
		}
		texts := []string{}
		for _, item := range list {
			if obj, ok := item.(map[string]any); ok {
				if s, ok := obj["new_string"].(string); ok {
					texts = append(texts, s)
				}
			}
		}
		return texts
	}
	return nil
}

// claudeEvent is the neutral Event of a Claude Code payload. Fields read, each a fact row of
// harnesses/claude/README.md: cwd and session_id (K2), tool_use_id (K4), source (K1), agent_id and
// agent_type (K2), the whole InstructionsLoaded payload (K3), tool_name, tool_input.file_path,
// tool_input.new_string (K5), tool_input.edits[].new_string (K7, fallback).
func claudeEvent(kind string, payload map[string]any) (model.Event, bool) {
	if !toolMatches(kind, "claude", payload) {
		return model.Event{}, false
	}
	cwd := payloadCwd(payload)
	switch kind {
	case "post_edit":
		args := toolInput(payload)
		path := text(args, "file_path")
		if path == "" {
			return model.Event{}, false
		}
		edits := edited([]pathTexts{{path, claudeNewTexts(payload["tool_name"], args)}}, cwd)
		return newEvent(kind, "claude", payload, cwd, edits, "", "", nil), true
	case "subagent_start":
		return newEvent(kind, "claude", payload, cwd, nil, text(payload, "agent_id"), text(payload, "agent_type"), nil), true
	case "instructions_loaded":
		return newEvent(kind, "claude", payload, cwd, nil, "", "", payload), true
	}
	return newEvent(kind, "claude", payload, cwd, nil, "", "", nil), true
}
