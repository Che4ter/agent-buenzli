package adapter

import (
	"context"
	"regexp"

	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// patchFile matches the headers of an apply_patch text: "*** Add File:" and "*** Update File:"
// name the edited files, "*** Move to:" the destination (deleted files are not edits).
var patchFile = regexp.MustCompile(`(?m)^\*\*\* (?:Add File: |Update File: )([^\r\n]+)(?:\r?\n\*\*\* Move to: ([^\r\n]+))?`)

// patchedFiles is one path per added or updated file of the patch; a move gives its destination.
// Codex edits are scoped by the diff against HEAD.
func patchedFiles(patch string) []pathTexts {
	var out []pathTexts
	for _, m := range patchFile.FindAllStringSubmatch(patch, -1) {
		path := m[2]
		if path == "" {
			path = m[1]
		}
		out = append(out, pathTexts{path: path})
	}
	return out
}

// codexEvent is the neutral Event of a Codex payload. Fields read, each a fact row of
// harnesses/codex/README.md: cwd, session_id, source (C2, C3), tool_name and the apply_patch text
// in tool_input.command (C4, no other key), shell calls as Bash or exec_command (C5), tool_use_id
// (C6), tool_input.workdir when it names a directory (C7, fallback). The payload stays a map: each
// field is read leniently (a wrong-typed field reads as absent, the golden adapter cases pin it),
// where decoding into a struct would drop the whole event on one wrong type.
func codexEvent(ctx context.Context, kind model.EventKind, payload map[string]any) (model.Event, bool) {
	if !toolMatches(kind, model.Codex, payload) {
		return model.Event{}, false
	}
	cwd := payloadCwd(payload)
	switch kind {
	case model.PostEdit:
		// relative patch paths resolve against the tool's cwd; hooks bound them by the root
		edits := edited(patchedFiles(text(toolInput(payload), "command")), cwd)
		return newEvent(ctx, kind, model.Codex, payload, cwd, edits, "", "", nil), true
	case model.PreShell, model.PostShell:
		// a shell call runs in its workdir when it names one
		workdir := directoryOr(toolInput(payload)["workdir"], cwd)
		return newEvent(ctx, kind, model.Codex, payload, workdir, nil, "", "", nil), true
	}
	return newEvent(ctx, kind, model.Codex, payload, cwd, nil, "", "", nil), true
}
