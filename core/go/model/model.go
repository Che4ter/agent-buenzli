// Package model is the neutral hook model: events, the hook environment and decisions.
// The tables mirror harnesses/hook-events.json (pinned by a test).
package model

import (
	"context"
	"strconv"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
)

// Events are the neutral event kinds.
var Events = []string{"session_start", "subagent_start", "instructions_loaded", "pre_shell", "post_edit", "post_shell"}

// Harnesses are the supported harnesses.
var Harnesses = []string{"claude", "codex"}

// SessionSources are the session_start sources of both harnesses, in the order a registration's matcher lists them.
var SessionSources = []string{"startup", "resume", "clear", "compact", "fork"}

// ContextEvents are the events whose harness events take additionalContext.
var ContextEvents = []string{"session_start", "subagent_start", "pre_shell", "post_edit", "post_shell"}

// HarnessEvent is a harness's event name and tool matcher ("" = none).
type HarnessEvent struct {
	Name    string
	Matcher string
}

// HarnessEvents maps neutral event -> harness -> harness event. Codex has no instructions_loaded.
var HarnessEvents = map[string]map[string]HarnessEvent{
	"session_start":       {"claude": {"SessionStart", ""}, "codex": {"SessionStart", ""}},
	"subagent_start":      {"claude": {"SubagentStart", ""}, "codex": {"SubagentStart", ""}},
	"instructions_loaded": {"claude": {"InstructionsLoaded", ""}},
	"pre_shell":           {"claude": {"PreToolUse", "Bash|PowerShell"}, "codex": {"PreToolUse", "^(Bash|exec_command)$"}},
	"post_edit":           {"claude": {"PostToolUse", "Edit|Write|MultiEdit"}, "codex": {"PostToolUse", "^apply_patch$"}},
	"post_shell":          {"claude": {"PostToolUse", "Bash|PowerShell"}, "codex": {"PostToolUse", "^(Bash|exec_command)$"}},
}

// EditedFile is one file an edit or a shell call changed.
type EditedFile struct {
	Path     string   // absolute, resolved
	NewTexts []string // Claude Edit/MultiEdit new_string values
	ByDiff   bool     // true = scope by the diff against HEAD (0.4.0 new_texts=None)
}

// Event is one neutral event, built by the adapter from a payload. An empty string stands for Python's None.
type Event struct {
	Kind, Harness, Cwd, Start, Root, SessionID, AgentID, AgentType, ToolUseID, Source string // Root "" = no Git root
	Edits                                                                             []EditedFile
	Record                                                                            map[string]any
}

// HookEnv is what a hook gets besides the event.
type HookEnv struct {
	PluginRoot string // the tree's hooks/ folder
	DataDir    string
	Options    map[string]any
	Budget     Budget // the output budget of this harness event (Max 0 = no cap)
	Room       int    // what is left of Budget.Max in Budget.Unit for this hook's output; ignored when Budget.Max is 0
	// Stacks are the names of the stacks present for this event, in dispatch.json order (core is not
	// listed: it always runs). nil when the file declares no stacks; a handler then uses its own check.
	Stacks []string
	// StackRoots maps a present stack's name to the root its detector found (the setup check reads
	// the opt-out file there); nil when no detection ran.
	StackRoots map[string]string
	// Explain is set only by `buenzli explain`: a handler then appends what it would do to the report
	// and returns an empty decision without acting (no log record, no state file, no tool that
	// writes). nil in a real hook run; a nil report is inert, so a handler may call it unguarded.
	Explain *explain.Report
}

// Budget is the output budget of one harness event. Unit says what Max counts: "utf16" (UTF-16
// code units, Claude Code's characters) or "bytes" (UTF-8 bytes, Codex's 4 per approximate token).
// Max 0 means no cap.
type Budget struct {
	Unit string // "utf16" or "bytes"
	Max  int    // in Unit; 0 = no cap
}

// Len is the length of s in the budget's unit (bytes unless Unit is "utf16").
func (b Budget) Len(s string) int {
	if b.Unit != "utf16" {
		return len(s)
	}
	n := 0
	for _, r := range s {
		n++
		if r >= 0x10000 {
			n++
		}
	}
	return n
}

// UnitName is the budget's unit in words: "characters" (UTF-16 code units) or "bytes".
func (b Budget) UnitName() string {
	if b.Unit == "utf16" {
		return "characters"
	}
	return "bytes"
}

// MaxNoteDropped is the largest count of dropped hook outputs the note reserve allows for
// (digits: 5 -> 99,999).
const MaxNoteDropped = 99999

// Note is the closing line of a cut output: dropped counts the later hook outputs left out.
func (b Budget) Note(dropped int) string {
	who, unit := "Codex", "bytes"
	if b.Unit == "utf16" {
		who, unit = "Claude Code", "characters"
	}
	note := "[buenzli: output cut to the " + who + " limit of " + strconv.Itoa(b.Max) + " " + unit
	if dropped > 0 {
		note += "; " + strconv.Itoa(dropped) + " later hook outputs dropped"
	}
	return note + "]"
}

// NoteReserve is the room a cut output keeps free for its note and the line break before it, in
// the budget's unit (the longest note, MaxNoteDropped dropped outputs).
func (b Budget) NoteReserve() int {
	return b.Len("\n" + b.Note(MaxNoteDropped))
}

// Decision is what a hook asks the harness to do.
type Decision struct {
	Context []string // advisory text, in hook order
	Block   []string // blocking feedback (post_edit only blocks)
}

// Merge makes one decision from many, context and block each kept in hook order.
func Merge(ds []Decision) Decision {
	var out Decision
	for _, d := range ds {
		out.Context = append(out.Context, d.Context...)
		out.Block = append(out.Block, d.Block...)
	}
	return out
}

// Handler is one hook.
type Handler func(ctx context.Context, ev Event, env HookEnv) Decision
