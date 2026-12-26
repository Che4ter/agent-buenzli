// Package model is the neutral hook model: events, the hook environment and decisions.
// The tables mirror harnesses/hook-events.json (pinned by a test).
package model

import (
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
)

// EventKind is a neutral event kind, the name hook-events.json and dispatch.json use for it.
type EventKind string

// The neutral event kinds, in the order of hook-events.json.
const (
	SessionStart       EventKind = "session_start"
	SubagentStart      EventKind = "subagent_start"
	InstructionsLoaded EventKind = "instructions_loaded"
	PreShell           EventKind = "pre_shell"
	PostEdit           EventKind = "post_edit"
	PostShell          EventKind = "post_shell"
)

// Harness is a supported harness, by the name the hook command and dispatch.json use for it.
type Harness string

// The supported harnesses.
const (
	Claude Harness = "claude"
	Codex  Harness = "codex"
)

var events = []EventKind{SessionStart, SubagentStart, InstructionsLoaded, PreShell, PostEdit, PostShell}

var harnesses = []Harness{Claude, Codex}

var sessionSources = []string{"startup", "resume", "clear", "compact", "fork"}

var contextEvents = []EventKind{SessionStart, SubagentStart, PreShell, PostEdit, PostShell}

// Events returns the neutral event kinds, in table order (a new slice).
func Events() []EventKind { return slices.Clone(events) }

// Harnesses returns the supported harnesses, in table order (a new slice).
func Harnesses() []Harness { return slices.Clone(harnesses) }

// SessionSources returns the session_start sources of both harnesses, in the order a
// registration's matcher lists them (a new slice).
func SessionSources() []string { return slices.Clone(sessionSources) }

// ContextEvents returns the events whose harness events take additionalContext (a new slice).
func ContextEvents() []EventKind { return slices.Clone(contextEvents) }

// ParseEventKind is the event kind named s; false (and "") when s names none.
func ParseEventKind(s string) (EventKind, bool) {
	if k := EventKind(s); slices.Contains(events, k) {
		return k, true
	}
	return "", false
}

// ParseHarness is the harness named s; false (and "") when s names none.
func ParseHarness(s string) (Harness, bool) {
	if h := Harness(s); slices.Contains(harnesses, h) {
		return h, true
	}
	return "", false
}

// HarnessEvent is a harness's event name and tool matcher ("" = none).
type HarnessEvent struct {
	Name    string
	Matcher string
	// Tool is Matcher as a full match, compiled once where the table is built; nil when there is
	// no matcher (every tool name matches).
	Tool *regexp.Regexp
}

// harnessEvent builds a table entry; a matcher that does not compile is a mistake in the table
// below, so it panics at start-up and the first test run shows it.
func harnessEvent(name, matcher string) HarnessEvent {
	e := HarnessEvent{Name: name, Matcher: matcher}
	if matcher != "" {
		e.Tool = regexp.MustCompile(`^(?:` + matcher + `)$`)
	}
	return e
}

// harnessEvents maps neutral event -> harness -> harness event. Codex has no instructions_loaded.
var harnessEvents = map[EventKind]map[Harness]HarnessEvent{
	SessionStart:       {Claude: harnessEvent("SessionStart", ""), Codex: harnessEvent("SessionStart", "")},
	SubagentStart:      {Claude: harnessEvent("SubagentStart", ""), Codex: harnessEvent("SubagentStart", "")},
	InstructionsLoaded: {Claude: harnessEvent("InstructionsLoaded", "")},
	PreShell:           {Claude: harnessEvent("PreToolUse", "Bash|PowerShell"), Codex: harnessEvent("PreToolUse", "^(Bash|exec_command)$")},
	PostEdit:           {Claude: harnessEvent("PostToolUse", "Edit|Write|MultiEdit"), Codex: harnessEvent("PostToolUse", "^apply_patch$")},
	PostShell:          {Claude: harnessEvent("PostToolUse", "Bash|PowerShell"), Codex: harnessEvent("PostToolUse", "^(Bash|exec_command)$")},
}

// HarnessEventOf is the harness event of kind on harness; false when the harness has no such event.
func HarnessEventOf(kind EventKind, harness Harness) (HarnessEvent, bool) {
	e, ok := harnessEvents[kind][harness]
	return e, ok
}

// HarnessEventKinds are the event kinds that harness delivers under its own event name (as
// HarnessEventOf gives it, e.g. "PostToolUse"), in Events order; empty for a name it does not use.
func HarnessEventKinds(harness Harness, name string) []EventKind {
	var kinds []EventKind
	for _, kind := range events {
		if e, ok := harnessEvents[kind][harness]; ok && e.Name == name {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

// ParseHarnessEvent is the event kind harness delivers under its own event name; ok is false for
// a name that no kind has or that several share (use HarnessEventKinds to list those).
func ParseHarnessEvent(h Harness, name string) (EventKind, bool) {
	if kinds := HarnessEventKinds(h, name); len(kinds) == 1 {
		return kinds[0], true
	}
	return "", false
}

// EditedFile is one file an edit or a shell call changed.
type EditedFile struct {
	Path     string   // absolute, resolved
	NewTexts []string // Claude Edit/MultiEdit new_string values
	ByDiff   bool     // true = scope by the diff against HEAD
}

// Event is one neutral event, built by the adapter from a payload. A string field that is "" is absent: the empty
// string is the "not set" marker, and no field needs to tell an absent value from an empty one.
type Event struct {
	Kind                                                               EventKind
	Harness                                                            Harness
	Cwd, Start, Root, SessionID, AgentID, AgentType, ToolUseID, Source string // Root "" = no Git root
	Edits                                                              []EditedFile
	// Command is the shell command text of a pre_shell or post_shell event, capped at 64 KiB; "" for
	// every other event.
	Command string
	// Record is the event's log record: the whole payload for instructions_loaded (logged as it
	// came), empty otherwise. It stays a map[string]any, unlike the typed payloads it comes from,
	// because hooklog.Event takes a map and the record keeps fields no mapping reads.
	Record map[string]any
}

// HookEnv is what a hook gets besides the event.
type HookEnv struct {
	PluginRoot string // the tree's hooks/ folder
	DataDir    string
	// Options is the entry's `options` of dispatch.json. A wrong-typed or absent option gives the
	// handler's default, never an error (the coercion contract on Options); each handler reads it
	// once into its own options struct.
	Options Options
	Budget  Budget // the output budget of this harness event (Max 0 = no cap)
	Room    int    // what is left of Budget.Max in Budget.Unit for this hook's output; ignored when Budget.Max is 0
	// Stacks are the names of the stacks present for this event, in dispatch.json order (core is not
	// listed: it always runs). nil when the file declares no stacks; a handler then uses its own check.
	Stacks []string
	// StackRoots maps a present stack's name to the root its detector found (the setup check reads
	// the opt-out file there); nil when no detection ran.
	StackRoots map[string]string
	// OffStacks are the names in Stacks whose project says `stacks = []` where the session works: the
	// setup check asks nothing of them but to be listed.
	OffStacks []string
	// SwitchedOff reports whether the project of the folder dir says `stacks = []` for this hook's
	// stack (nil: none does); top is the Git root of dir, "" has it looked up. An event with files
	// arrives without those of such projects; a hook that finds its files itself (those of a commit)
	// keeps only the ones SwitchedOn names.
	SwitchedOff func(dir, top string) bool
	// Explain is set only by `buenzli explain`: a handler then appends what it would do to the report
	// and returns an empty decision without acting (no log record, no state file, no tool that
	// writes). nil in a real hook run; a nil report is inert, so a handler may call it unguarded.
	Explain *explain.Report
}

// SwitchedOn splits files, of the Git worktree top, into those whose project has this hook's stack
// switched on and those whose project switches it off. What counts is where a file lies, not where
// the command runs: a commit can hold files of several projects.
func (e HookEnv) SwitchedOn(files []string, top string) (on, off []string) {
	for _, file := range files {
		if e.OffIn(filepath.Dir(file), top) {
			off = append(off, file)
		} else {
			on = append(on, file)
		}
	}
	return on, off
}

// OffIn reports whether the project of the folder dir switches this hook's stack off.
func (e HookEnv) OffIn(dir, top string) bool {
	return e.SwitchedOff != nil && e.SwitchedOff(dir, top)
}

// Unit is what a Budget's Max counts.
type Unit string

// The budget units.
const (
	UTF16 Unit = "utf16" // UTF-16 code units, Claude Code's characters
	Bytes Unit = "bytes" // UTF-8 bytes, Codex's 4 per approximate token
)

// Budget is the output budget of one harness event. Unit says what Max counts (UTF16 or Bytes).
// Max 0 means no cap.
type Budget struct {
	Unit Unit
	Max  int // in Unit; 0 = no cap
}

// Len is the length of s in the budget's unit (bytes unless Unit is UTF16).
func (b Budget) Len(s string) int {
	if b.Unit != UTF16 {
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

// Fit is how many leading pieces, joined by sep, fit in room units of the budget (all of them when
// Max is 0; none when room is smaller than the first piece).
func (b Budget) Fit(pieces []string, sep string, room int) int {
	if b.Max == 0 {
		return len(pieces)
	}
	used := 0
	for i, p := range pieces {
		cost := b.Len(p)
		if i > 0 {
			cost += b.Len(sep)
		}
		if used+cost > room {
			return i
		}
		used += cost
	}
	return len(pieces)
}

// UnitName is the budget's unit in words: "characters" (UTF-16 code units) or "bytes".
func (b Budget) UnitName() string {
	if b.Unit == UTF16 {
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
	if b.Unit == UTF16 {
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

// Handler is one hook. A returned error fails the hook open: the dispatch logs it and drops the
// decision, as it does for a panic. ctx is the parent of every child process the hook starts (git,
// Mise, Credo); a cancelled ctx is handled like the hook's own timeout.
type Handler func(ctx context.Context, ev Event, env HookEnv) (Decision, error)
