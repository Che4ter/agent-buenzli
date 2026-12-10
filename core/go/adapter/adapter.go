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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"

	"github.com/Che4ter/agent-buenzli/core/go/dispatch"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

func logEntry(harness string, record map[string]any) {
	hooklog.Event(record, harness+"_entry")
}

// text is a non-empty string field, else "".
func text(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func toolInput(payload map[string]any) map[string]any {
	if args, ok := payload["tool_input"].(map[string]any); ok {
		return args
	}
	return map[string]any{}
}

// toolMatches: the payload's tool_name matches the event's tool matcher (model.HarnessEvents), as
// a full match; an event without a matcher takes every payload.
func toolMatches(kind, harness string, payload map[string]any) bool {
	matcher := model.HarnessEvents[kind][harness].Matcher
	if matcher == "" {
		return true
	}
	name, ok := payload["tool_name"].(string)
	return ok && regexp.MustCompile(`^(?:`+matcher+`)$`).MatchString(name)
}

// absolute is path (relative to base unless absolute), resolved leniently.
func absolute(path, base string) string {
	if !filepath.IsAbs(path) {
		path = base + string(filepath.Separator) + path // joined unclean: Lenient follows links before ".."
	}
	return project.Lenient(path)
}

func payloadCwd(payload map[string]any) string {
	cwd := text(payload, "cwd")
	if cwd == "" {
		cwd = "."
	}
	return project.Lenient(cwd)
}

// directoryOr is value resolved against base when it is a string naming a directory, else base.
func directoryOr(value any, base string) string {
	if s, ok := value.(string); ok && s != "" {
		candidate := absolute(s, base)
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

// newEvent is the neutral Event: start and root from project.Resolve(cwd) (not for
// instructions_loaded, which only logs), ids and the session_start source from the payload.
func newEvent(kind, harness string, payload map[string]any, cwd string, edits []model.EditedFile, agentID, agentType string, record map[string]any) model.Event {
	start, root := cwd, ""
	if kind != "instructions_loaded" {
		start, root = project.Resolve(cwd)
	}
	source := ""
	if kind == "session_start" {
		source = text(payload, "source")
	}
	if record == nil {
		record = map[string]any{}
	}
	return model.Event{Kind: kind, Harness: harness, Cwd: cwd, Start: start, Root: root,
		SessionID: text(payload, "session_id"), AgentID: agentID, AgentType: agentType,
		ToolUseID: text(payload, "tool_use_id"), Source: source, Edits: edits, Record: record}
}

// DataDir is the data folder of the harness: the first of its env vars that is set and not empty.
func DataDir(harness string) string {
	names := []string{"CLAUDE_PLUGIN_DATA"}
	if harness == "codex" {
		names = []string{"PLUGIN_DATA", "CLAUDE_PLUGIN_DATA"}
	}
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}

// ToEvent maps a payload to the neutral Event of kind, or reports false when the payload is not
// this event's.
func ToEvent(harness, kind string, payload map[string]any) (model.Event, bool) {
	if harness == "codex" {
		return codexEvent(kind, payload)
	}
	return claudeEvent(kind, payload)
}

type contextOut struct {
	HookEventName     string `json:"hookEventName"`
	AdditionalContext string `json:"additionalContext"`
}

// Respond is the harness response (stdout, stderr, exit code) for a Decision. The context (and a
// post_edit block's stderr text) is cut to b with Shorten; b.Max 0 = no cap.
func Respond(ev model.Event, d model.Decision, b model.Budget) (out, errOut string, code int) {
	if len(d.Block) > 0 && ev.Kind == "post_edit" {
		return "", Shorten(append(slices.Clone(d.Block), d.Context...), pieceSeparator, b) + "\n", 2
	}
	context := append(slices.Clone(d.Block), d.Context...)
	if len(context) == 0 {
		return "", "", 0
	}
	if !slices.Contains(model.ContextEvents, ev.Kind) {
		logEntry(ev.Harness, map[string]any{"outcome": "dropped", "event": ev.Kind,
			"reason": "harness event takes no additionalContext"})
		return "", "", 0
	}
	harnessEvent := model.HarnessEvents[ev.Kind][ev.Harness].Name
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]any{"hookSpecificOutput": contextOut{harnessEvent, Shorten(context, pieceSeparator, b)}})
	return buf.String(), "", 0
}

// Run is one event from payload to response; every failure is logged and silent (exit 0). Nothing
// reaches the binary's stdout while it runs (see the package doc): the response is written to
// stdout afterwards, the block text to stderr.
func Run(harness, kind string, stdin io.Reader, hooksDir, dataDir string, stdout, stderr io.Writer) int {
	savedStdout := os.Stdout
	os.Stdout = os.Stderr
	out, errOut, code := runSilent(harness, kind, stdin, hooksDir, dataDir)
	os.Stdout = savedStdout
	_, _ = io.WriteString(stdout, out)
	_, _ = io.WriteString(stderr, errOut)
	return code
}

// MaxPayloadBytes caps the hook payload read from stdin (INPUT-03): a harness payload is a few KiB
// (an edit's text included); one over the cap is skipped with one log line, failing open like any
// unusable payload. A variable for tests.
var MaxPayloadBytes = 16 << 20

var errPayloadTooLarge = errors.New("payload over the cap")

// readPayload reads stdin up to MaxPayloadBytes; more is errPayloadTooLarge.
func readPayload(stdin io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(stdin, int64(MaxPayloadBytes)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxPayloadBytes {
		return nil, errPayloadTooLarge
	}
	return raw, nil
}

func runSilent(harness, kind string, stdin io.Reader, hooksDir, dataDir string) (out, errOut string, code int) {
	defer func() {
		if r := recover(); r != nil {
			logEntry(harness, map[string]any{"outcome": "error", "event": kind,
				"error": fmt.Sprintf("%T", r), "stage": "adapter"})
			out, errOut, code = "", "", 0
		}
	}()
	return run(harness, kind, stdin, hooksDir, dataDir)
}

func run(harness, kind string, stdin io.Reader, hooksDir, dataDir string) (string, string, int) {
	if _, ok := model.HarnessEvents[kind][harness]; !ok {
		logEntry(harness, map[string]any{"outcome": "skipped", "reason": "no such event", "event": kind})
		return "", "", 0
	}
	raw, err := readPayload(stdin)
	if errors.Is(err, errPayloadTooLarge) {
		return skipped(harness, kind, "payload is larger than "+strconv.Itoa(MaxPayloadBytes)+" bytes", nil)
	}
	if err != nil {
		panic(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return skipped(harness, kind, "payload is not JSON", nil)
	}
	if _, err := dec.Token(); err != io.EOF {
		return skipped(harness, kind, "payload is not JSON", nil)
	}
	payload, ok := doc.(map[string]any)
	if !ok {
		return skipped(harness, kind, "payload is not a JSON object", nil)
	}
	ev, ok := ToEvent(harness, kind, payload)
	if !ok {
		return skipped(harness, kind, "payload is not this event", map[string]any{"tool_name": payload["tool_name"]})
	}
	loaded := dispatch.Read(hooksDir) // read once: the limits and the entries (GO-16)
	b := BudgetFor(harness, kind, loaded.ContextLimits())
	return Respond(ev, dispatch.Run(context.Background(), ev, loaded, dataDir, b), b)
}

func skipped(harness, kind, reason string, extra map[string]any) (string, string, int) {
	record := map[string]any{"outcome": "skipped", "reason": reason, "event": kind}
	for k, v := range extra {
		record[k] = v
	}
	logEntry(harness, record)
	return "", "", 0
}
