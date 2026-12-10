// Package dispatch runs the hooks a tree declares for an event: hooks/dispatch.json, written by
// the build.
//
//	{"plugin": "<name>", "harness": "claude|codex",
//	 "stacks": [{"name": "elixir", "detect": "elixir.mix_root", "markers": ["mix.exs"]}],
//	 "hooks": [{"name": "...", "call": "<handler>", "stack": "core", "events": ["post_edit", ...],
//	            "shell": false, "suffixes": [".ex", ".exs"], "options": {...}, "harnesses": [...],
//	            "sources": ["startup", ...], "guidance": true}]}
//
// A call is a registered handler name (`^[a-z][a-z0-9]*\.[a-z][a-z0-9_]*$`, for example
// core.digest); a name nothing registered is refused at load. The top-level "harness" (an unknown
// one makes the file malformed) and an entry's optional "harnesses" limit where an entry runs. A
// shell entry ("shell": true, "post_shell" in its events) gets a snapshot on pre_shell, and on
// post_shell is called with the files of its suffixes the call changed (not called when there are
// none or the check was skipped). A malformed file or entry, a refused call and a hook that
// panics are logged to BUENZLI_CREDO_LOG and skipped: dispatch never fails. An entry's optional
// "sources" limits it on session_start to those sources; an event without a source runs it. An entry
// with "guidance": true (a boolean; anything else refuses the entry) runs before the others
// declared for the event and its output comes first in the merged context; within each group the
// file order holds.
//
// Stacks (ADR 0006): an entry's "stack" is "core" (always runs; the default of an entry without
// one) or the name of a stack declared in the top-level "stacks" list, whose hooks run only where
// the stack is present: package stacks runs the stack's detector from the event's start folder
// (and, for post_edit, the folder of every edited file), and the entries then run in file order
// (stack.toml order, core first) inside the one output budget. A file without a "stacks" list
// means core only, and its handlers get HookEnv.Stacks nil. An entry naming an undeclared stack is
// refused at load; a malformed stack is skipped (logged). Shell events detect from the start folder
// only: the files a shell call changed are not known before the snapshot is taken.
//
// The file is decoded with json.Number, so an option keeps its exact digits; a handler converts.
package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/oldplugins"
	"github.com/Che4ter/agent-buenzli/core/go/shell"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
)

// File is the dispatch document's name inside the hooks folder.
const File = "dispatch.json"

// MaxBytes is the largest dispatch.json read (unit: bytes).
const MaxBytes = 1 << 20

var callPattern = regexp.MustCompile(`^[a-z][a-z0-9]*\.[a-z][a-z0-9_]*$`)

// Core is the stack name of the hooks that always run.
const Core = "core"

// Entry is one hook of dispatch.json (0.4.0 HookEntry).
type Entry struct {
	Name      string
	Call      string
	Stack     string // "core" or a declared stack's name
	Events    []string
	Harnesses []string
	Shell     bool
	Suffixes  []string
	Options   map[string]any
	Sources   []string // session_start sources; nil = every source
	// Guidance marks an entry whose output tells the user or the agent what to do (a setup
	// message), not what the rules are. Run places its output before every other entry's, so the
	// output budget cuts rule text first.
	Guidance bool
}

// RunsOn reports whether the entry is declared for the event's kind and, on session_start, its source.
func (e Entry) RunsOn(ev model.Event) bool {
	if !slices.Contains(e.Events, ev.Kind) {
		return false
	}
	return ev.Kind != "session_start" || e.Sources == nil || ev.Source == "" || slices.Contains(e.Sources, ev.Source)
}

// The shell-entry plumbing, called directly (GO-29: function variables cmd/buenzli had to set):
// snapshot records the files of the suffixes before a shell call (pre_shell), changed returns the
// files of the suffixes the call changed (post_shell). Variables only as test seams.
var (
	snapshot = shell.Snapshot
	changed  = shell.Changed
)

var (
	registryMu sync.RWMutex
	registry   = map[string]model.Handler{}
)

// Register makes a handler callable by name from dispatch.json.
func Register(name string, h model.Handler) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[name] = h
}

func handler(name string) (model.Handler, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	h, ok := registry[name]
	return h, ok
}

type refused string

func (r refused) Error() string { return string(r) }

func log(record map[string]any) { hooklog.Event(record, "dispatch") }

func strings_(value any, allowed []string) ([]string, error) {
	list, ok := value.([]any)
	if !ok || len(list) == 0 {
		return nil, refused("not a list of names")
	}
	out := make([]string, len(list))
	for i, item := range list {
		s, ok := item.(string)
		if !ok || s == "" {
			return nil, refused("not a list of names")
		}
		out[i] = s
	}
	if allowed != nil {
		for _, s := range out {
			if !slices.Contains(allowed, s) {
				return nil, refused("unknown name in " + strings.Join(out, ", "))
			}
		}
	}
	return out, nil
}

func parseEntry(rawValue any, harnesses []string, declared []stacks.Def) (Entry, error) {
	raw, ok := rawValue.(map[string]any)
	if !ok {
		return Entry{}, refused("entry is not an object")
	}
	name, nameOK := raw["name"].(string)
	call, callOK := raw["call"].(string)
	if !(nameOK && name != "" && callOK) {
		return Entry{}, refused("entry without name or call")
	}
	if !callPattern.MatchString(call) {
		return Entry{}, refused("call is not a handler name like core.digest")
	}
	stack := Core
	if own, has := raw["stack"]; has {
		var isString bool
		if stack, isString = own.(string); !isString || (stack != Core && !hasStack(declared, stack)) {
			return Entry{}, refused("stack is not core or a declared stack")
		}
	}
	events, err := strings_(raw["events"], model.Events)
	if err != nil {
		return Entry{}, err
	}
	if own, has := raw["harnesses"]; has {
		allowed, err := strings_(own, model.Harnesses)
		if err != nil {
			return Entry{}, err
		}
		var kept []string
		for _, h := range harnesses {
			if slices.Contains(allowed, h) {
				kept = append(kept, h)
			}
		}
		harnesses = kept
	}
	isShell, hasShell := raw["shell"]
	if !hasShell {
		isShell = false
	}
	suffixes := raw["suffixes"]
	options, hasOptions := raw["options"]
	if !hasOptions {
		options = map[string]any{}
	}
	var sources []string
	if own, has := raw["sources"]; has {
		if sources, err = strings_(own, model.SessionSources); err != nil {
			return Entry{}, err
		}
	}
	guidance := false
	if own, has := raw["guidance"]; has {
		var isBool bool
		if guidance, isBool = own.(bool); !isBool {
			return Entry{}, refused("guidance is not a boolean")
		}
	}
	shellFlag, shellOK := isShell.(bool)
	optionMap, optionsOK := options.(map[string]any)
	if !shellOK || !optionsOK {
		return Entry{}, refused("shell is not a boolean or options not an object")
	}
	var suffixList []string
	if list, isList := suffixes.([]any); suffixes != nil && (!isList || len(list) > 0) {
		if suffixList, err = strings_(suffixes, nil); err != nil {
			return Entry{}, err
		}
		for _, s := range suffixList {
			if !strings.HasPrefix(s, ".") || len(s) < 2 {
				return Entry{}, refused("a suffix does not start with '.'")
			}
		}
	}
	if _, ok := handler(call); !ok {
		return Entry{}, refused("unknown handler")
	}
	return Entry{Name: name, Call: call, Stack: stack, Events: events, Harnesses: harnesses, Shell: shellFlag,
		Suffixes: suffixList, Options: optionMap, Sources: sources, Guidance: guidance}, nil
}

func hasStack(defs []stacks.Def, name string) bool {
	return slices.ContainsFunc(defs, func(d stacks.Def) bool { return d.Name == name })
}

// parseStack is one element of the top-level "stacks" list: a name that is not "core" and not
// taken, an optional detector name (a handler-style name), a list of non-empty marker names.
func parseStack(rawValue any, taken []stacks.Def) (stacks.Def, error) {
	raw, ok := rawValue.(map[string]any)
	if !ok {
		return stacks.Def{}, refused("stack is not an object")
	}
	name, _ := raw["name"].(string)
	if name == "" || name == Core || hasStack(taken, name) {
		return stacks.Def{}, refused("stack name is empty, core or repeated")
	}
	def := stacks.Def{Name: name}
	if own, has := raw["detect"]; has {
		detect, isString := own.(string)
		if !isString || !callPattern.MatchString(detect) {
			return stacks.Def{}, refused("detect is not a detector name like elixir.mix_root")
		}
		def.Detect = detect
	}
	if own, has := raw["markers"]; has {
		markers, err := strings_(own, nil)
		if err != nil {
			return stacks.Def{}, err
		}
		def.Markers = markers
	}
	return def, nil
}

// Doc is a loaded dispatch.json: its valid entries in file order and its declared stacks.
// Declared is false when the file has no (usable) "stacks" list: core only.
type Doc struct {
	Entries  []Entry
	Stacks   []stacks.Def
	Declared bool
}

// Loaded is <hooksDir>/dispatch.json read and decoded once for an event: the adapter takes the
// context limits from it and Run the entries, so the file (up to 1 MiB) is not read and parsed
// twice on every event (GO-16).
type Loaded struct {
	dir string
	doc map[string]any
	err error
}

// Read reads and decodes <hooksDir>/dispatch.json; an error is kept for Doc to log.
func Read(hooksDir string) *Loaded {
	doc, err := readDoc(filepath.Join(hooksDir, File))
	return &Loaded{dir: hooksDir, doc: doc, err: err}
}

// Doc returns the valid entries in file order (none when the file is missing or malformed, logged;
// a malformed entry skipped, logged) and the declared stacks.
func (l *Loaded) Doc() Doc {
	hooksDir, doc, err := l.dir, l.doc, l.err
	if err != nil {
		log(map[string]any{"outcome": "skipped", "reason": File + " not readable",
			"error": errorName(err), "dir": hooksDir})
		return Doc{}
	}
	hooks, ok := doc["hooks"].([]any)
	if !ok {
		log(map[string]any{"outcome": "skipped", "reason": File + " has no hooks list", "dir": hooksDir})
		return Doc{}
	}
	harnesses := slices.Clone(model.Harnesses)
	if own := doc["harness"]; own != nil {
		name, _ := own.(string)
		if !slices.Contains(model.Harnesses, name) {
			log(map[string]any{"outcome": "skipped", "reason": File + " has an unknown harness", "dir": hooksDir})
			return Doc{}
		}
		harnesses = []string{name}
	}
	out := Doc{}
	if own, has := doc["stacks"]; has {
		if list, isList := own.([]any); isList {
			out.Declared = true
			for index, raw := range list {
				def, err := parseStack(raw, out.Stacks)
				if err != nil {
					log(map[string]any{"outcome": "skipped", "reason": "bad stack", "error": err.Error(), "index": index})
					continue
				}
				out.Stacks = append(out.Stacks, def)
			}
		} else {
			log(map[string]any{"outcome": "skipped", "reason": File + " stacks is not a list", "dir": hooksDir})
		}
	}
	for index, raw := range hooks {
		entry, err := parseEntry(raw, harnesses, out.Stacks)
		if err != nil {
			var name any
			if obj, ok := raw.(map[string]any); ok {
				name = obj["name"]
			}
			log(map[string]any{"outcome": "skipped", "reason": err.Error(), "name": name, "index": index})
			continue
		}
		out.Entries = append(out.Entries, entry)
	}
	return out
}

// readDoc reads and decodes the document; a non-object document is returned as an empty map.
func readDoc(path string) (map[string]any, error) {
	data, err := fileio.Read(path, MaxBytes)
	var big *fileio.TooLargeError
	if errors.As(err, &big) {
		return nil, errors.New("over 1 MiB")
	}
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(data) {
		return nil, errors.New("not UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data")
	}
	obj, _ := doc.(map[string]any)
	if obj == nil {
		obj = map[string]any{}
	}
	return obj, nil
}

func errorName(err error) string { return fmt.Sprintf("%T", err) }

// call runs one handler; a panic is logged and answers nothing.
func call(ctx context.Context, entry Entry, ev model.Event, env model.HookEnv) (decision model.Decision, ok bool) {
	h, found := handler(entry.Call)
	if !found {
		log(map[string]any{"outcome": "skipped", "reason": "unknown handler", "name": entry.Name})
		return model.Decision{}, false
	}
	defer func() {
		if r := recover(); r != nil {
			log(map[string]any{"outcome": "error", "name": entry.Name, "event": ev.Kind,
				"error": fmt.Sprintf("%T", r)})
			decision, ok = model.Decision{}, false
		}
	}()
	return h(ctx, ev, env), true
}

// shellFiles: pre_shell takes one snapshot for every shell entry (the union of their suffixes, so
// two shell hooks of one tree share the one snapshot of the call); post_shell returns the changed files.
func shellFiles(ev model.Event, env model.HookEnv, entries []Entry) (files []string) {
	set := map[string]bool{}
	for _, e := range entries {
		for _, s := range e.Suffixes {
			set[s] = true
		}
	}
	if len(set) == 0 {
		return nil
	}
	suffixes := make([]string, 0, len(set))
	for s := range set {
		suffixes = append(suffixes, s)
	}
	slices.Sort(suffixes)
	defer func() {
		if r := recover(); r != nil {
			log(map[string]any{"outcome": "error", "reason": "shell snapshot", "error": fmt.Sprintf("%T", r)})
			files = nil
		}
	}()
	if ev.Kind == "pre_shell" {
		snapshot(ev, env, suffixes)
		return nil
	}
	return changed(ev, env, suffixes)
}

// Run runs every entry declared for (ev.Kind, ev.Harness), guidance entries first, then in file
// order, and merges the decisions.
// b is the event's output budget: each handler gets it in HookEnv.Budget and what is left of it as
// HookEnv.Room (b.Max minus the output of the earlier hooks, the separator before this hook's
// output and the room the cut note reserves; never below 0).
// The hooks folder is loaded's (Read).
func Run(ctx context.Context, ev model.Event, loaded *Loaded, dataDir string, b model.Budget) model.Decision {
	return run(ctx, ev, loaded, dataDir, b, nil)
}

// Explain is Run for `buenzli explain` (ADR 0006): the same entries in the same order
// with the same stack detection (the one function both use), but each handler gets rep in
// HookEnv.Explain and only reports what it would do; the shell snapshot is not taken. rep gets
// the sections "stacks", "hooks" and "output budget".
func Explain(ctx context.Context, ev model.Event, loaded *Loaded, dataDir string, b model.Budget, rep *explain.Report) {
	run(ctx, ev, loaded, dataDir, b, rep)
}

func run(ctx context.Context, ev model.Event, loaded *Loaded, dataDir string, b model.Budget, rep *explain.Report) model.Decision {
	hooksDir := loaded.dir
	// Migration (ADR 0007): no session runs both generations. While a 0.4 plugin is installed, nothing else
	// runs (not even stack detection), and session start says how to remove it.
	if d, silent := silence(ev, rep); silent {
		return d
	}
	doc := loaded.Doc()
	// Detection runs only when an entry of this harness and event needs it (a stack's hook, or the
	// core digest, which reads options.bundle_stacks), so an event nobody asks about stats nothing
	// and logs nothing. nil = no stacks declared or none needed (a handler falls back on its own check).
	var present []string
	var stackRoots map[string]string
	var findings []stacks.Finding
	detected := doc.Declared && slices.ContainsFunc(doc.Entries, func(e Entry) bool {
		_, wantsStacks := e.Options["bundle_stacks"]
		_, wantsItems := e.Options["setup_items"] // the setup check also looks at stack roots
		wantsStacks = wantsStacks || wantsItems
		return slices.Contains(e.Harnesses, ev.Harness) && (slices.Contains(e.Events, ev.Kind) || (e.Shell && ev.Kind == "pre_shell")) &&
			(e.Stack != Core || wantsStacks)
	})
	if detected {
		findings = stacks.Detect(startFolders(ev), ev.Root, doc.Stacks)
		present = []string{}
		stackRoots = map[string]string{}
		for _, f := range findings {
			if f.Present {
				present = append(present, f.Name)
				if f.Root != "" {
					stackRoots[f.Name] = f.Root
				}
			}
		}
	}
	if rep.Enabled() {
		explainStacks(rep, doc, detected, findings, startFolders(ev))
	}
	var entries, shellEntries []Entry
	var notRun []string
	for _, e := range doc.Entries {
		if !slices.Contains(e.Harnesses, ev.Harness) {
			continue
		}
		if e.Stack != Core && !slices.Contains(present, e.Stack) {
			if rep.Enabled() && e.RunsOn(ev) {
				notRun = append(notRun, fmt.Sprintf("%s (%s): stack %s is not present", e.Name, e.Call, e.Stack))
			}
			continue
		}
		entries = append(entries, e)
		if e.Shell && slices.Contains(e.Events, "post_shell") {
			shellEntries = append(shellEntries, e)
		}
	}
	// Guidance first, the file order inside each group (a stable sort, so the order is the same
	// on every run).
	slices.SortStableFunc(entries, func(a, b Entry) int {
		switch {
		case a.Guidance && !b.Guidance:
			return -1
		case !a.Guidance && b.Guidance:
			return 1
		}
		return 0
	})
	rep.Section("hooks (in the order they run)")
	rep.Line(1, "declared in %s", filepath.Join(hooksDir, File))
	var changed []string
	if (ev.Kind == "pre_shell" || ev.Kind == "post_shell") && len(shellEntries) > 0 {
		if rep.Enabled() {
			explainShell(rep, ev, shellEntries)
		} else {
			changed = shellFiles(ev, model.HookEnv{PluginRoot: hooksDir, DataDir: dataDir, Options: map[string]any{}}, shellEntries)
		}
	}
	var decisions []model.Decision
	var pieces []string // the output so far, in the order the adapter joins it
	ran := 0
	for _, e := range entries {
		if !e.RunsOn(ev) {
			if rep.Enabled() && slices.Contains(e.Events, ev.Kind) {
				notRun = append(notRun, fmt.Sprintf("%s (%s): source %q is not one of %s", e.Name, e.Call, ev.Source, strings.Join(e.Sources, ", ")))
			}
			continue
		}
		target := ev
		if e.Shell && ev.Kind == "post_shell" {
			if rep.Enabled() {
				ran++
				rep.Hook(ran, e.Name, e.Call, e.Stack)
				rep.Line(2, "files the call changed: not known without the pre_shell snapshot (explain takes none)")
				rep.Line(2, "decision: check the %s files the call changed, if any", strings.Join(e.Suffixes, " "))
				continue
			}
			var edits []model.EditedFile
			for _, p := range changed {
				for _, s := range e.Suffixes {
					if strings.HasSuffix(filepath.Base(p), s) {
						edits = append(edits, model.EditedFile{Path: p, ByDiff: true})
						break
					}
				}
			}
			if len(edits) == 0 {
				continue
			}
			target.Edits = edits
		}
		env := model.HookEnv{PluginRoot: hooksDir, DataDir: dataDir, Options: e.Options, Budget: b, Room: room(b, pieces), Stacks: present, StackRoots: stackRoots, Explain: rep}
		if rep.Enabled() {
			ran++
			rep.Hook(ran, e.Name, e.Call, e.Stack)
			env.Room = roomFor(b, explainedLen(rep), len(rep.Pieces()))
		}
		if d, ok := call(ctx, e, target, env); ok {
			decisions = append(decisions, d)
			pieces = append(pieces, d.Block...)
			pieces = append(pieces, d.Context...)
		}
	}
	if rep.Enabled() {
		if ran == 0 {
			rep.Line(1, "no hook would run for this event")
		}
		for _, line := range notRun {
			rep.Line(1, "not run: %s", line)
		}
		explainBudget(rep, ev, b)
	}
	return model.Merge(decisions)
}

// silence is the migration check (ADR 0007): the 0.4 plugins installed for this project make
// every hook silent except one line on session start. The explain report states the decision in
// its "migration" section whether or not it silences.
func silence(ev model.Event, rep *explain.Report) (model.Decision, bool) {
	root := ev.Root
	if root == "" {
		root = ev.Cwd
	}
	found := oldplugins.Find(ev.Harness, root)
	notice := oldplugins.NoticeFor(ev.Harness, found)
	if rep.Enabled() {
		rep.Section("migration")
		if notice == "" {
			rep.Line(1, "no old plugin installed: not silent")
		} else {
			rep.Line(1, "silent: %s", notice)
		}
	}
	if notice == "" {
		return model.Decision{}, false
	}
	if ev.Kind == "session_start" && !rep.Enabled() {
		return model.Decision{Context: []string{notice}}, true
	}
	return model.Decision{}, true
}

// explainedLen is the length of the output the hooks reported so far, joined with the separator.
func explainedLen(rep *explain.Report) int {
	total := 0
	for _, p := range rep.Pieces() {
		total += p.Size
	}
	if n := len(rep.Pieces()); n > 1 {
		total += 2 * (n - 1)
	}
	return total
}

func explainStacks(rep *explain.Report, doc Doc, detected bool, findings []stacks.Finding, starts []string) {
	rep.Section("stacks")
	switch {
	case !doc.Declared:
		rep.Line(1, "none declared: core hooks only")
	case !detected:
		rep.Line(1, "no hook of this event needs a stack: no detection run")
	default:
		var from []string
		for _, s := range starts {
			if s != "" && !slices.Contains(from, s) {
				from = append(from, s)
			}
		}
		for _, f := range findings {
			switch {
			case f.Present && f.Detect == "":
				rep.Line(1, "%s: present (no detector: always)", f.Name)
			case f.Present:
				rep.Line(1, "%s: present (%s at %s; detector %s from %s)", f.Name, strings.Join(f.Markers, ", "), f.Root, f.Detect, f.Start)
			case f.Err != nil:
				rep.Line(1, "%s: absent (detector %s could not tell: %T)", f.Name, f.Detect, f.Err)
			default:
				rep.Line(1, "%s: absent (detector %s found nothing from %s)", f.Name, f.Detect, strings.Join(from, ", "))
			}
		}
	}
}

// explainShell reports the shell plumbing of a shell event; explain takes no snapshot.
func explainShell(rep *explain.Report, ev model.Event, entries []Entry) {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name
	}
	if ev.Kind == "pre_shell" {
		rep.Line(1, "shell snapshot: explain takes none; before the call the hooks (%s) record which of their files are dirty", strings.Join(names, ", "))
	}
}

// explainBudget reports the output budget, what the hooks would send and what would be cut (the
// cut follows adapter.Shorten: whole outputs in order, the first that does not fit is cut, the
// rest dropped).
func explainBudget(rep *explain.Report, ev model.Event, b model.Budget) {
	rep.Section("output budget")
	switch {
	case b.Max <= 0:
		rep.Line(1, "limit: none")
	case b.Unit == "utf16":
		rep.Line(1, "limit: %d characters (UTF-16 code units)", b.Max)
	default:
		rep.Line(1, "limit: %d bytes (UTF-8, %d tokens x 4)", b.Max, b.Max/4)
	}
	unit := b.UnitName()
	pieces := rep.Pieces()
	if len(pieces) == 0 {
		rep.Line(1, "would send: nothing")
		rep.Line(1, "cut: nothing")
		return
	}
	total := explainedLen(rep)
	rep.Line(1, "would send: %d %s in %d hook output(s)", total, unit, len(pieces))
	if b.Max <= 0 || total <= b.Max {
		rep.Line(1, "cut: nothing")
		return
	}
	used := 0
	for i, p := range pieces {
		dropped := len(pieces) - i - 1
		cost := p.Size
		if i > 0 {
			cost += 2
		}
		if used+cost+b.Len("\n"+b.Note(dropped)) <= b.Max {
			used += cost
			continue
		}
		rep.Line(1, "cut: yes, %d %s over the limit; the output of %s is cut there and %d later hook output(s) dropped", total-b.Max, unit, p.Hook, dropped)
		return
	}
}

// startFolders are the folders a stack detector starts from: the event's start (and the cwd it came
// from) and, for post_edit, the folder of every edited file, so a session at a monorepo root that
// edits backend/lib/x.ex still reaches the stack that owns backend/.
func startFolders(ev model.Event) []string {
	dirs := []string{ev.Start, ev.Cwd}
	if ev.Kind == "post_edit" {
		for _, e := range ev.Edits {
			dirs = append(dirs, filepath.Dir(e.Path))
		}
	}
	return dirs
}

// room is what is left of b for the next hook's output after pieces (joined with "\n\n"), the
// separator the next piece needs and the note reserve; 0 when b has no cap (Room is then ignored).
func room(b model.Budget, pieces []string) int {
	return roomFor(b, b.Len(strings.Join(pieces, "\n\n")), len(pieces))
}

// roomFor is room for pieces already joined to used units, count pieces.
func roomFor(b model.Budget, used, count int) int {
	if b.Max <= 0 {
		return 0
	}
	if count > 0 {
		used += 2
	}
	return max(0, b.Max-used-b.NoteReserve())
}

// ContextLimits is the optional top-level "context_limits" of dispatch.json: neutral event ->
// additionalContextLimit in tokens (Codex packages only; the build writes it). A missing file, a
// missing key or a malformed value gives nothing for that event.
func (l *Loaded) ContextLimits() map[string]int {
	if l.err != nil {
		return nil
	}
	raw, _ := l.doc["context_limits"].(map[string]any)
	limits := map[string]int{}
	for kind, v := range raw {
		n, ok := v.(json.Number)
		if !ok {
			continue
		}
		i, err := n.Int64()
		if err != nil || i < 0 || i > 1<<31 {
			continue
		}
		limits[kind] = int(i)
	}
	return limits
}
