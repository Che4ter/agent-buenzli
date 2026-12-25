// Package adapter is the shared half of the harness mappings (claude.go, codex.go): the payload
// fields both read, the one response mapping and the run of one event. No decision logic: a
// mapping turns its payload into a neutral Event, dispatch decides, Respond maps the Decision back.
//
// Responses (both harnesses): context -> stdout {"hookSpecificOutput": {"hookEventName": <harness
// event>, "additionalContext": "\n\n".join(context)}}, exit 0, cut to the output budget (budget.go). A block on post_edit ->
// stderr (the block text, then the context), stdout empty, exit 2 (exit 2 drops stdout JSON). A block on any
// other event is folded into the context before it, exit 0 (a PostToolUse block on a shell call
// would replace the command's output). On an event whose harness event takes no additionalContext
// (instructions_loaded) context is dropped and logged. While an event runs, os.Stdout points at
// stderr (so a handler's child process inheriting it writes to stderr): the binary's stdout
// carries nothing but the response, which Codex would otherwise add to the context.
package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/dispatch"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
)

func logEntry(ctx context.Context, harness model.Harness, record map[string]any) {
	hooklog.Event(ctx, record, string(harness)+"_entry")
}

// toolMatches: the payload's tool_name (a string) matches the event's tool matcher
// (model.HarnessEventOf), as a full match; an event without a matcher takes every payload.
func toolMatches(kind model.EventKind, harness model.Harness, toolName jsonOptText) bool {
	he, _ := model.HarnessEventOf(kind, harness)
	if he.Tool == nil {
		return true
	}
	return toolName.ok && he.Tool.MatchString(toolName.text)
}

// absolute is path (relative to base unless absolute), resolved leniently.
func absolute(path, base string) string {
	if !filepath.IsAbs(path) {
		path = base + string(filepath.Separator) + path // joined unclean: Lenient follows links before ".."
	}
	return fileio.Lenient(path)
}

// payloadCwd is the payload's cwd resolved leniently; "." (the process's folder) when it is absent.
func payloadCwd(p commonPayload) string {
	cwd := string(p.cwd)
	if cwd == "" {
		cwd = "."
	}
	return fileio.Lenient(cwd)
}

// directoryOr is path resolved against base when it names a directory, else base.
func directoryOr(path, base string) string {
	if path != "" {
		candidate := absolute(path, base)
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
	}
	return base
}

// edited is the EditedFiles of (path, new_texts) pairs, paths resolved against base, the first of
// each path kept. A nil newTexts means "scope by the diff against HEAD".
type pathTexts struct {
	path     string
	newTexts []string // nil = by diff
}

func edited(items []pathTexts, base string) []model.EditedFile {
	seen := map[string]bool{}
	out := []model.EditedFile{}
	for _, it := range items {
		p := absolute(it.path, base)
		if seen[p] {
			continue
		}
		seen[p] = true
		if it.newTexts == nil {
			out = append(out, model.EditedFile{Path: p, ByDiff: true})
		} else {
			out = append(out, model.EditedFile{Path: p, NewTexts: it.newTexts})
		}
	}
	return out
}

// newEvent is the neutral Event in the working folder cwd: start and root from
// project.Resolve(cwd) (not for instructions_loaded, which only logs), the ids and the
// session_start source from the payload, an empty Record. A mapping adds the fields only it reads
// (Edits, the agent, the Record of instructions_loaded).
func newEvent(ctx context.Context, kind model.EventKind, harness model.Harness, p commonPayload, cwd string) model.Event {
	start, root := cwd, ""
	if kind != model.InstructionsLoaded {
		start, root = project.Resolve(ctx, cwd)
	}
	source := ""
	if kind == model.SessionStart {
		source = string(p.source)
	}
	return model.Event{Kind: kind, Harness: harness, Cwd: cwd, Start: start, Root: root,
		SessionID: string(p.sessionID), ToolUseID: string(p.toolUseID), Source: source, Record: map[string]any{}}
}

// maxCommandBytes caps Event.Command.
const maxCommandBytes = 64 << 10

// shellCommand is the command text for an event, cut at maxCommandBytes or the rune boundary
// before it (logged when cut).
func shellCommand(ctx context.Context, harness model.Harness, kind model.EventKind, text string) string {
	if kind != model.PreShell && kind != model.PostShell {
		return ""
	}
	if len(text) > maxCommandBytes {
		logEntry(ctx, harness, map[string]any{"event": string(kind), "skipped": "command truncated", "bytes": len(text)})
		text = cutAtRune(text, maxCommandBytes)
	}
	return text
}

// cutAtRune is text cut to at most n bytes, never inside a UTF-8 sequence.
func cutAtRune(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n]
}

// DataDir is the data folder of the harness: the first of its env vars that is set and not empty.
func DataDir(harness model.Harness) string {
	names := []string{"CLAUDE_PLUGIN_DATA"}
	if harness == model.Codex {
		names = []string{"PLUGIN_DATA", "CLAUDE_PLUGIN_DATA"}
	}
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}

// toEvent maps a payload to the neutral Event of kind, or reports false when the payload is not
// this event's.
func toEvent(ctx context.Context, harness model.Harness, kind model.EventKind, payload jsonObject) (model.Event, bool) {
	if harness == model.Codex {
		return codexEvent(ctx, kind, readCodex(payload))
	}
	return claudeEvent(ctx, kind, readClaude(payload), payload)
}

type contextOut struct {
	HookEventName     string `json:"hookEventName"`
	AdditionalContext string `json:"additionalContext"`
}

// Respond is the harness response (stdout, stderr, exit code) for a Decision. The context (and a
// post_edit block's stderr text) is cut to b with Shorten; b.Max 0 = no cap.
func Respond(ctx context.Context, ev model.Event, d model.Decision, b model.Budget) (out, errOut string, code int) {
	if len(d.Block) > 0 && ev.Kind == model.PostEdit {
		return "", Shorten(append(slices.Clone(d.Block), d.Context...), pieceSeparator, b) + "\n", 2
	}
	pieces := append(slices.Clone(d.Block), d.Context...)
	if len(pieces) == 0 {
		return "", "", 0
	}
	if !slices.Contains(model.ContextEvents(), ev.Kind) {
		logEntry(ctx, ev.Harness, map[string]any{"outcome": "dropped", "event": ev.Kind,
			"reason": "harness event takes no additionalContext"})
		return "", "", 0
	}
	harnessEvent, _ := model.HarnessEventOf(ev.Kind, ev.Harness)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]any{"hookSpecificOutput": contextOut{harnessEvent.Name, Shorten(pieces, pieceSeparator, b)}}) // encoding a map of strings to a struct of strings into a buffer cannot fail
	return buf.String(), "", 0
}

// Request is one hook call: the harness and event kind as the harness names them, the payload on
// Stdin, the folders of the hook files and the plugin data, and where the response goes. Handlers
// and StackDetectors are the binary's wiring (cli.Wiring): the handlers by the `call` names of
// dispatch.json and the stack detectors by its `detect` names.
type Request struct {
	Harness           model.Harness
	Kind              string
	Stdin             io.Reader
	HooksDir, DataDir string
	Stdout, Stderr    io.Writer
	Handlers          map[string]model.Handler
	StackDetectors    map[string]stacks.Detector
}

// dispatchOptions are the dispatch options of req: its tables.
func (req Request) dispatchOptions() dispatch.Options {
	return dispatch.Options{Handlers: req.Handlers, StackDetectors: req.StackDetectors}
}

// Run is one event from payload to response, under ctx (the binary's signal context); every
// failure is logged and silent (exit 0). A kind that names no event of the harness is skipped and
// logged as "no such event". Nothing reaches the binary's stdout while it runs (see the package
// doc): the response is written to req.Stdout afterwards, the block text to req.Stderr.
func Run(ctx context.Context, req Request) int {
	return options{}.run(ctx, req)
}

// options are the limits of one Run or Explain; the zero options are the binary's (tests lower them).
type options struct {
	maxPayload int // the payload cap in bytes; 0 = maxPayloadBytes
}

func (o options) payloadCap() int {
	if o.maxPayload > 0 {
		return o.maxPayload
	}
	return maxPayloadBytes
}

func (o options) run(ctx context.Context, req Request) int {
	savedStdout := os.Stdout
	os.Stdout = os.Stderr
	out, errOut, code := o.runSilent(ctx, req)
	os.Stdout = savedStdout
	_, _ = io.WriteString(req.Stdout, out)    // the harness reads or closes its pipe on its own time; a hook has no one to tell
	_, _ = io.WriteString(req.Stderr, errOut) // same: a write the harness no longer reads has no one to tell
	return code
}

// maxPayloadBytes caps the hook payload read from stdin (rule INPUT-03): a harness payload is a few KiB
// (an edit's text included); one over the cap is skipped with one log line, failing open like any
// unusable payload.
const maxPayloadBytes = 16 << 20

var errPayloadTooLarge = errors.New("payload over the cap")

// readPayload reads stdin up to limit bytes; more is errPayloadTooLarge.
func readPayload(stdin io.Reader, limit int) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(stdin, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > limit {
		return nil, errPayloadTooLarge
	}
	return raw, nil
}

func (o options) runSilent(ctx context.Context, req Request) (out, errOut string, code int) {
	defer func() {
		if r := recover(); r != nil { // the entry's crash guard: a hook never fails the session
			out, errOut, code = failed(ctx, req.Harness, req.Kind, errkind.Panic)
		}
	}()
	return o.runEvent(ctx, req)
}

// failed logs a failure of the run (stage "adapter", the error's kind) and answers nothing.
func failed(ctx context.Context, harness model.Harness, kind string, errKind errkind.Kind) (string, string, int) {
	logEntry(ctx, harness, map[string]any{"outcome": "error", "event": kind, "error": string(errKind), "stage": "adapter"})
	return "", "", 0
}

func (o options) runEvent(ctx context.Context, req Request) (string, string, int) {
	harness := req.Harness
	kind, _ := model.ParseEventKind(req.Kind)
	if _, ok := model.HarnessEventOf(kind, harness); !ok {
		logEntry(ctx, harness, map[string]any{"outcome": "skipped", "reason": "no such event", "event": req.Kind})
		return "", "", 0
	}
	raw, err := readPayload(req.Stdin, o.payloadCap())
	if errors.Is(err, errPayloadTooLarge) {
		return skipped(ctx, harness, kind, "payload is larger than "+strconv.Itoa(o.payloadCap())+" bytes", nil)
	}
	if err != nil {
		return failed(ctx, harness, req.Kind, errkind.Of(err))
	}
	payload, problem := decodePayload(raw)
	switch problem {
	case notJSON, trailingData:
		return skipped(ctx, harness, kind, "payload is not JSON", nil)
	case notObject:
		return skipped(ctx, harness, kind, "payload is not a JSON object", nil)
	}
	ev, ok := toEvent(ctx, harness, kind, payload)
	if !ok {
		toolName, _ := payload.value("tool_name") // the raw value, nil when absent
		return skipped(ctx, harness, kind, "payload is not this event", map[string]any{"tool_name": toolName})
	}
	loaded := dispatch.Read(req.HooksDir) // read once: the limits and the entries
	b := BudgetFor(harness, kind, loaded.ContextLimits())
	return Respond(ctx, ev, req.dispatchOptions().Run(ctx, ev, loaded, req.DataDir, b), b)
}

func skipped(ctx context.Context, harness model.Harness, kind model.EventKind, reason string, extra map[string]any) (string, string, int) {
	record := map[string]any{"outcome": "skipped", "reason": reason, "event": kind}
	for k, v := range extra {
		record[k] = v
	}
	logEntry(ctx, harness, record)
	return "", "", 0
}
