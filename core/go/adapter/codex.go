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

// codexEvent is the neutral Event of a Codex payload p. Fields read, each a fact row of
// harnesses/codex/README.md: cwd, session_id, source (C2, C3), tool_name and the apply_patch text
// in tool_input.command (C4, no other key), shell calls as Bash or exec_command (C5), tool_use_id
// (C6), tool_input.workdir when it names a directory (C7, fallback). Each field is read leniently
// (payload.go): a wrong-typed field reads as absent.
func codexEvent(ctx context.Context, kind model.EventKind, p codexPayload) (model.Event, bool) {
	if !toolMatches(kind, model.Codex, p.toolName) {
		return model.Event{}, false
	}
	cwd := payloadCwd(p.commonPayload)
	switch kind {
	case model.PostEdit:
		// relative patch paths resolve against the tool's cwd; hooks bound them by the root
		ev := newEvent(ctx, kind, model.Codex, p.commonPayload, cwd)
		ev.Edits = edited(patchedFiles(string(p.toolInput.command)), cwd)
		return ev, true
	case model.PreShell, model.PostShell:
		// a shell call runs in its workdir when it names one
		ev := newEvent(ctx, kind, model.Codex, p.commonPayload, directoryOr(string(p.toolInput.workdir), cwd))
		ev.Command = shellCommand(ctx, model.Codex, kind, string(p.toolInput.shell))
		return ev, true
	}
	return newEvent(ctx, kind, model.Codex, p.commonPayload, cwd), true
}
