// Package dispatch runs the hooks a tree declares for an event: hooks/dispatch.json, written by
// the build.
//
//	{"plugin": "<name>", "harness": "claude|codex",
//	 "stacks": [{"name": "elixir", "detect": "elixir.mix_root", "markers": ["mix.exs"]}],
//	 "hooks": [{"name": "...", "call": "<handler>", "stack": "core", "events": ["post_edit", ...],
//	            "shell": false, "suffixes": [".ex", ".exs"], "options": {...}, "harnesses": [...],
//	            "sources": ["startup", ...], "guidance": true}]}
//
// A call is a handler name of Options.Handlers (`^[a-z][a-z0-9]*\.[a-z][a-z0-9_]*$`, for example
// core.digest); a name of another shape or without a handler is refused at load. The top-level "harness" (an unknown
// one makes the file malformed) and an entry's optional "harnesses" limit where an entry runs. A
// shell entry ("shell": true, "post_shell" in its events) gets a snapshot on pre_shell, and on
// post_shell is called with the files of its suffixes the call changed (not called when there are
// none or the check was skipped). A malformed file or entry, a refused call and a hook that
// fails (an error or a panic) are logged to BUENZLI_CREDO_LOG and skipped: dispatch never fails.
// An entry's optional "sources" limits it on session_start to those sources; an event without a
// source runs it. An entry with "guidance": true (a boolean; anything else refuses the entry) runs
// before the others declared for the event and its output comes first in the merged context; within
// each group the file order holds.
//
// Stacks (ADR 0006): an entry's "stack" is "core" (always runs; the default of an entry without
// one) or the name of a stack declared in the top-level "stacks" list, whose hooks run only where
// the stack is present: package stacks runs the stack's detector from the event's start folder
// (and, for post_edit, the folder of every edited file), and the entries then run in file order
// (stack.toml order, core first) inside the one output budget. A file without a "stacks" list
// means core only, and its handlers get HookEnv.Stacks nil. An entry naming an undeclared stack is
// refused at load; a malformed stack is skipped (logged). Shell events detect from the start folder:
// the files a shell call changed are not known before the snapshot is taken. Only the pre_shell
// entries of a stack are also looked for in the folder of each `git commit` of the command.
//
// The file is decoded with json.Number, so an option keeps its exact digits; a handler reads its
// options through model.Options, whose accessors coerce them.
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
	"time"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitcmd"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/oldplugins"
	"github.com/Che4ter/agent-buenzli/core/go/project"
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

// Entry is one hook of dispatch.json.
type Entry struct {
	Name      string
	Call      string
	Stack     string // "core" or a declared stack's name
	Events    []model.EventKind
	Harnesses []model.Harness
	Shell     bool
	Suffixes  []string
	Options   model.Options // the entry's "options" object; no options when absent
	Sources   []string      // session_start sources; nil = every source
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
	return ev.Kind != model.SessionStart || e.Sources == nil || ev.Source == "" || slices.Contains(e.Sources, ev.Source)
}

// Options are the tables a run looks names up in, built by the binary's wiring (core imports no
// stack, so cli.Wiring carries every stack's handlers and detectors here): Handlers by the `call`
// names of dispatch.json, StackDetectors by the `detect` names of its stacks.
type Options struct {
	Handlers       map[string]model.Handler
	StackDetectors map[string]stacks.Detector

	// The shell-entry plumbing, nil outside tests (then shell.Snapshot and shell.Changed):
	// snapshot records the files of the suffixes before a shell call (pre_shell), changed returns
	// the files of the suffixes the call changed (post_shell).
	snapshot func(ctx context.Context, ev model.Event, env model.HookEnv, suffixes []string)
	changed  func(ctx context.Context, ev model.Event, env model.HookEnv, suffixes []string) []string
}

type refused string

func (r refused) Error() string { return string(r) }

func log(ctx context.Context, record map[string]any) { hooklog.Event(ctx, record, "dispatch") }

func stringList[T ~string](value any, allowed []T) ([]T, error) {
	list, ok := value.([]any)
	if !ok || len(list) == 0 {
		return nil, refused("not a list of names")
	}
	out := make([]T, len(list))
	names := make([]string, len(list))
	for i, item := range list {
		s, ok := item.(string)
		if !ok || s == "" {
			return nil, refused("not a list of names")
		}
		out[i], names[i] = T(s), s
	}
	if allowed != nil {
		for _, s := range out {
			if !slices.Contains(allowed, s) {
				return nil, refused("unknown name in " + strings.Join(names, ", "))
			}
		}
	}
	return out, nil
}

// parseEntry is one element of "hooks", read into the typed Entry. Its checks run in a fixed order
// and the first refusal is the logged reason. The JSON object is read key by key, not decoded into
// the struct: the reasons, their order and the leniency (a null "suffixes", an absent "shell" or
// "options") are what the hook log and the golden cases pin, and encoding/json would word them
// itself and match keys without regard to case.
func parseEntry(rawValue any, handlers map[string]model.Handler, harnesses []model.Harness, declared []stacks.Def) (Entry, error) {
	raw, ok := rawValue.(map[string]any)
	if !ok {
		return Entry{}, refused("entry is not an object")
	}
	name, call, err := entryNameAndCall(raw)
	if err != nil {
		return Entry{}, err
	}
	stack, err := entryStack(raw, declared)
	if err != nil {
		return Entry{}, err
	}
	events, err := stringList(raw["events"], model.Events())
	if err != nil {
		return Entry{}, err
	}
	if harnesses, err = entryHarnesses(raw, harnesses); err != nil {
		return Entry{}, err
	}
	var sources []string
	if own, has := raw["sources"]; has {
		if sources, err = stringList(own, model.SessionSources()); err != nil {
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
	shellFlag, options, err := entryShellAndOptions(raw)
	if err != nil {
		return Entry{}, err
	}
	suffixes, err := entrySuffixes(raw)
	if err != nil {
		return Entry{}, err
	}
	if _, ok := handlers[call]; !ok {
		return Entry{}, refused("unknown handler")
	}
	return Entry{Name: name, Call: call, Stack: stack, Events: events, Harnesses: harnesses, Shell: shellFlag,
		Suffixes: suffixes, Options: options, Sources: sources, Guidance: guidance}, nil
}

// entryNameAndCall is the entry's non-empty name and its handler-shaped call.
func entryNameAndCall(raw map[string]any) (name, call string, err error) {
	name, nameOK := raw["name"].(string)
	call, callOK := raw["call"].(string)
	if !(nameOK && name != "" && callOK) {
		return "", "", refused("entry without name or call")
	}
	if !callPattern.MatchString(call) {
		return "", "", refused("call is not a handler name like core.digest")
	}
	return name, call, nil
}

// entryStack is the entry's stack: core when absent, else core or a declared stack.
func entryStack(raw map[string]any, declared []stacks.Def) (string, error) {
	own, has := raw["stack"]
	if !has {
		return Core, nil
	}
	stack, isString := own.(string)
	if !isString || (stack != Core && !hasStack(declared, stack)) {
		return "", refused("stack is not core or a declared stack")
	}
	return stack, nil
}

// entryHarnesses is harnesses limited to the entry's own "harnesses" list, when it has one.
func entryHarnesses(raw map[string]any, harnesses []model.Harness) ([]model.Harness, error) {
	own, has := raw["harnesses"]
	if !has {
		return harnesses, nil
	}
	allowed, err := stringList(own, model.Harnesses())
	if err != nil {
		return nil, err
	}
	var kept []model.Harness
	for _, h := range harnesses {
		if slices.Contains(allowed, h) {
			kept = append(kept, h)
		}
	}
	return kept, nil
}

// entryShellAndOptions is the entry's "shell" (false when absent) and "options" (no options when
// absent); one reason covers both. The options are read by each handler through the coercion of
// model.Options.
func entryShellAndOptions(raw map[string]any) (bool, model.Options, error) {
	isShell, hasShell := raw["shell"]
	if !hasShell {
		isShell = false
	}
	options, hasOptions := raw["options"]
	if !hasOptions {
		options = map[string]any{}
	}
	shellFlag, shellOK := isShell.(bool)
	optionMap, optionsOK := options.(map[string]any)
	if !shellOK || !optionsOK {
		return false, model.Options{}, refused("shell is not a boolean or options not an object")
	}
	return shellFlag, model.NewOptions(optionMap), nil
}

// entrySuffixes is the entry's "suffixes": nil when absent, null or an empty list, else names
// that start with '.' and have one more character.
func entrySuffixes(raw map[string]any) ([]string, error) {
	suffixes := raw["suffixes"]
	if list, isList := suffixes.([]any); suffixes == nil || (isList && len(list) == 0) {
		return nil, nil
	}
	suffixList, err := stringList[string](suffixes, nil)
	if err != nil {
		return nil, err
	}
	for _, s := range suffixList {
		if !strings.HasPrefix(s, ".") || len(s) < 2 {
			return nil, refused("a suffix does not start with '.'")
		}
	}
	return suffixList, nil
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
		markers, err := stringList[string](own, nil)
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
// twice on every event.
type Loaded struct {
	dir string
	doc document
	err error
}

// document is the top level of dispatch.json, taken from the decoded object. Its values stay JSON
// values for Doc and ContextLimits to check (their log reasons are pinned); a document that is not
// an object is an empty one.
type document struct {
	hooks         any            // "hooks"
	harness       any            // "harness"; nil when absent or null
	stacks        any            // "stacks"
	hasStacks     bool           // "stacks" is present (null too)
	contextLimits map[string]any // "context_limits" when it is an object
}

// newDocument takes the top-level keys of the decoded object obj.
func newDocument(obj map[string]any) document {
	limits, _ := obj["context_limits"].(map[string]any)
	stacks, hasStacks := obj["stacks"]
	return document{hooks: obj["hooks"], harness: obj["harness"], stacks: stacks, hasStacks: hasStacks, contextLimits: limits}
}

// Read reads and decodes <hooksDir>/dispatch.json; an error is kept for Doc to log.
func Read(hooksDir string) *Loaded {
	doc, err := readDoc(filepath.Join(hooksDir, File))
	return &Loaded{dir: hooksDir, doc: doc, err: err}
}

// Doc returns the valid entries in file order (none when the file is missing or malformed, logged;
// a malformed entry and one whose call has no handler in handlers skipped, logged through the
// hooklog.Logger of ctx) and the declared stacks.
func (l *Loaded) Doc(ctx context.Context, handlers map[string]model.Handler) Doc {
	hooksDir, doc, err := l.dir, l.doc, l.err
	if err != nil {
		log(ctx, map[string]any{"outcome": "skipped", "reason": File + " not readable",
			"error": string(errkind.Of(err)), "dir": hooksDir})
		return Doc{}
	}
	hooks, ok := doc.hooks.([]any)
	if !ok {
		log(ctx, map[string]any{"outcome": "skipped", "reason": File + " has no hooks list", "dir": hooksDir})
		return Doc{}
	}
	harnesses := model.Harnesses()
	if own := doc.harness; own != nil {
		name, _ := own.(string)
		h, known := model.ParseHarness(name)
		if !known {
			log(ctx, map[string]any{"outcome": "skipped", "reason": File + " has an unknown harness", "dir": hooksDir})
			return Doc{}
		}
		harnesses = []model.Harness{h}
	}
	out := Doc{}
	if own, has := doc.stacks, doc.hasStacks; has {
		if list, isList := own.([]any); isList {
			out.Declared = true
			for index, raw := range list {
				def, err := parseStack(raw, out.Stacks)
				if err != nil {
					log(ctx, map[string]any{"outcome": "skipped", "reason": "bad stack", "error": err.Error(), "index": index})
					continue
				}
				out.Stacks = append(out.Stacks, def)
			}
		} else {
			log(ctx, map[string]any{"outcome": "skipped", "reason": File + " stacks is not a list", "dir": hooksDir})
		}
	}
	for index, raw := range hooks {
		entry, err := parseEntry(raw, handlers, harnesses, out.Stacks)
		if err != nil {
			var name any
			if obj, ok := raw.(map[string]any); ok {
				name = obj["name"]
			}
			log(ctx, map[string]any{"outcome": "skipped", "reason": err.Error(), "name": name, "index": index})
			continue
		}
		out.Entries = append(out.Entries, entry)
	}
	return out
}

// readDoc reads and decodes the document; a non-object document is an empty one.
func readDoc(path string) (document, error) {
	data, err := fileio.Read(path, MaxBytes)
	var big *fileio.TooLargeError
	if errors.As(err, &big) {
		return document{}, errkind.New(errkind.TooLarge, "over 1 MiB")
	}
	if err != nil {
		return document{}, fmt.Errorf("read %s: %w", File, err)
	}
	if !utf8.Valid(data) {
		return document{}, errkind.New(errkind.Decode, "not UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return document{}, fmt.Errorf("decode %s: %w", File, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return document{}, errkind.New(errkind.Decode, "trailing data")
	}
	obj, _ := doc.(map[string]any)
	return newDocument(obj), nil
}

// call runs one handler; its error or panic is logged and answers nothing.
func call(ctx context.Context, h model.Handler, entry Entry, ev model.Event, env model.HookEnv) (decision model.Decision, ok bool) {
	if h == nil {
		log(ctx, map[string]any{"outcome": "skipped", "reason": "unknown handler", "name": entry.Name})
		return model.Decision{}, false
	}
	failed := func(kind errkind.Kind) {
		log(ctx, map[string]any{"outcome": "error", "name": entry.Name, "event": ev.Kind, "error": string(kind)})
	}
	defer func() {
		if r := recover(); r != nil { // fail-open isolation: one handler's crash never breaks the other hooks
			failed(errkind.Panic)
			decision, ok = model.Decision{}, false
		}
	}()
	d, err := h(ctx, ev, env)
	if err != nil {
		failed(errkind.Of(err))
		return model.Decision{}, false
	}
	return d, true
}

// shellFiles: pre_shell takes one snapshot for every shell entry (the union of their suffixes, so
// two shell hooks of one tree share the one snapshot of the call); post_shell returns the changed files.
func (o Options) shellFiles(ctx context.Context, ev model.Event, env model.HookEnv, entries []Entry) (files []string) {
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
		if r := recover(); r != nil { // fail-open isolation: a failing shell snapshot never breaks the hooks
			log(ctx, map[string]any{"outcome": "error", "reason": "shell snapshot", "error": string(errkind.Panic)})
			files = nil
		}
	}()
	snapshot, changed := shell.Snapshot, shell.Changed
	if o.snapshot != nil {
		snapshot = o.snapshot
	}
	if o.changed != nil {
		changed = o.changed
	}
	if ev.Kind == model.PreShell {
		snapshot(ctx, ev, env, suffixes)
		return nil
	}
	return changed(ctx, ev, env, suffixes)
}

// Run runs every entry declared for (ev.Kind, ev.Harness), guidance entries first, then in file
// order, and merges the decisions.
// b is the event's output budget: each handler gets it in HookEnv.Budget and what is left of it as
// HookEnv.Room (b.Max minus the output of the earlier hooks, the separator before this hook's
// output and the room the cut note reserves; never below 0).
// The hooks folder is loaded's (Read).
func (o Options) Run(ctx context.Context, ev model.Event, loaded *Loaded, dataDir string, b model.Budget) model.Decision {
	return o.run(ctx, ev, loaded, dataDir, b, nil)
}

// Explain is Run for `buenzli explain` (ADR 0006): the same entries in the same order
// with the same stack detection (the one function both use), but each handler gets rep in
// HookEnv.Explain and only reports what it would do; the shell snapshot is not taken. rep gets
// the sections "stacks", "hooks" and "output budget".
func (o Options) Explain(ctx context.Context, ev model.Event, loaded *Loaded, dataDir string, b model.Budget, rep *explain.Report) {
	o.run(ctx, ev, loaded, dataDir, b, rep)
}

func (o Options) run(ctx context.Context, ev model.Event, loaded *Loaded, dataDir string, b model.Budget, rep *explain.Report) model.Decision {
	hooksDir := loaded.dir
	// Migration (ADR 0007): no session runs both generations. While a 0.4 plugin is installed, nothing else
	// runs (not even stack detection), and session start says how to remove it.
	if d, silent := silence(ctx, ev, rep); silent {
		return d
	}
	doc := loaded.Doc(ctx, o.Handlers)
	det := detect(ctx, o.StackDetectors, ev, doc)
	if rep.Enabled() {
		explainStacks(rep, doc, det.ran, det.findings, startFolders(ev), det.commitDirs)
	}
	entries, shellEntries, notRun := selectEntries(ev, doc, det, rep)
	rep.Section("hooks (in the order they run)")
	rep.Line(1, "declared in %s", filepath.Join(hooksDir, File))
	var changed []string
	if (ev.Kind == model.PreShell || ev.Kind == model.PostShell) && len(shellEntries) > 0 {
		if rep.Enabled() {
			explainShell(rep, ev, shellEntries)
		} else {
			changed = o.shellFiles(ctx, ev, model.HookEnv{PluginRoot: hooksDir, DataDir: dataDir}, shellEntries)
		}
	}
	env := model.HookEnv{PluginRoot: hooksDir, DataDir: dataDir, Budget: b, Stacks: det.present, StackRoots: det.roots, OffStacks: det.offStacks(), Explain: rep}
	decisions, ran, skipped := runEntries(ctx, o.Handlers, ev, entries, changed, env, o.offTest(ctx, ev, doc), det)
	notRun = append(notRun, skipped...)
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

// detection is the outcome of the stack detection of one event.
type detection struct {
	ran      bool              // the detection ran
	present  []string          // the present stacks; nil when the detection did not run
	roots    map[string]string // stack name -> its root, for the present stacks that have one
	findings []stacks.Finding

	commitDirs map[string][]string // stack name -> the folders of the command's commits it was looked for in
	byCommit   []string            // the present stacks found only in one of them
}

// detect runs the stack detection only when an entry of this harness and event needs it (a stack's
// hook, or the core digest, which reads options.bundle_stacks), so an event nobody asks about
// stats nothing and logs nothing. Without it, present is nil: no stacks declared or none needed (a
// handler falls back on its own check).
func detect(ctx context.Context, detectors map[string]stacks.Detector, ev model.Event, doc Doc) detection {
	needed := doc.Declared && slices.ContainsFunc(doc.Entries, func(e Entry) bool {
		// the presence of the key decides, whatever its value; the setup check also looks at stack roots
		wantsStacks := e.Options.Has("bundle_stacks") || e.Options.Has("setup_items")
		return slices.Contains(e.Harnesses, ev.Harness) && (slices.Contains(e.Events, ev.Kind) || (e.Shell && ev.Kind == model.PreShell)) &&
			(e.Stack != Core || wantsStacks)
	})
	if !needed {
		return detection{}
	}
	out := detection{ran: true, present: []string{}, roots: map[string]string{}}
	out.findings = stacks.Detect(ctx, detectors, startFolders(ev), ev.Root, doc.Stacks)
	if ev.Kind == model.PreShell {
		out.detectCommits(ctx, detectors, ev, doc)
	}
	for _, f := range out.findings {
		if f.Present {
			out.present = append(out.present, f.Name)
			if f.Root != "" {
				out.roots[f.Name] = f.Root
			}
		}
	}
	return out
}

// offTest returns, for a stack and a folder, the config that switches the stack's hooks off in the
// project of that folder ("" when none does). It asks once per stack and folder. top is the Git root
// of the folder where the caller knows it, else "".
func (o Options) offTest(ctx context.Context, ev model.Event, doc Doc) func(stack, dir, top string) string {
	type key struct{ stack, dir string }
	asked := map[key]string{}
	return func(stack, dir, top string) string {
		k := key{stack, dir}
		if config, ok := asked[k]; ok {
			return config
		}
		i := slices.IndexFunc(doc.Stacks, func(d stacks.Def) bool { return d.Name == stack })
		if i < 0 {
			return ""
		}
		switch {
		case top != "":
		case ev.Kind == model.PreShell || !project.Inside(ev.Root, dir):
			top = project.GitRoot(ctx, dir, commitRootTimeout) // of the commit's own repository, or of a file elsewhere
			if top == "" && project.Inside(ev.Root, dir) {
				top = ev.Root
			}
		default:
			top = ev.Root
		}
		asked[k] = stacks.SwitchedOff(ctx, o.StackDetectors, doc.Stacks[i], dir, top)
		return asked[k]
	}
}

// commitRootTimeout bounds the lookup of the Git root of a commit's folder (unit: time.Duration).
const commitRootTimeout = 3 * time.Second

// detectCommits looks for the absent stacks that have a pre_shell entry in the folder of each `git
// commit` of the event's command: `cd <repo> && git commit` concerns the project in <repo>, wherever
// the session is. The bound is the root of the commit's own repository, which can lie in the
// session's; Git is asked for it only when the command commits in another folder than the session's.
func (d *detection) detectCommits(ctx context.Context, detectors map[string]stacks.Detector, ev model.Event, doc Doc) {
	starts := startFolders(ev)
	d.commitDirs = map[string][]string{}
	for _, dir := range gitcmd.CommitDirs(ev.Command, ev.Cwd) {
		if slices.Contains(starts, dir) {
			continue
		}
		var missing []stacks.Def
		for i, f := range d.findings { // a finding for each def, in the same order
			if !f.Present && slices.ContainsFunc(doc.Entries, func(e Entry) bool {
				return e.Stack == f.Name && slices.Contains(e.Harnesses, ev.Harness) && slices.Contains(e.Events, model.PreShell)
			}) {
				missing = append(missing, doc.Stacks[i])
				d.commitDirs[f.Name] = append(d.commitDirs[f.Name], dir)
			}
		}
		if len(missing) == 0 {
			return
		}
		top := project.GitRoot(ctx, dir, commitRootTimeout)
		if top == "" && project.Inside(ev.Root, dir) {
			top = ev.Root // a folder that is not there yet, or a git that did not answer
		}
		for _, found := range stacks.Detect(ctx, detectors, []string{dir}, top, missing) {
			if !found.Present {
				continue
			}
			d.byCommit = append(d.byCommit, found.Name)
			d.findings[slices.IndexFunc(d.findings, func(f stacks.Finding) bool { return f.Name == found.Name })] = found
		}
	}
}

// selectEntries is the entries of the event's harness whose stack is present, guidance entries
// first and the file order inside each group (a stable sort, so the order is the same on every
// run), and the shell entries among them: not those of a stack found only by a commit's folder,
// since post_shell would not find it and leave the snapshot unused. For explain, notRun lists the
// entries of the event left out for their stack.
func selectEntries(ev model.Event, doc Doc, det detection, rep *explain.Report) (entries, shellEntries []Entry, notRun []string) {
	for _, e := range doc.Entries {
		if !slices.Contains(e.Harnesses, ev.Harness) {
			continue
		}
		if e.Stack != Core && !slices.Contains(det.present, e.Stack) {
			if rep.Enabled() && e.RunsOn(ev) {
				notRun = append(notRun, fmt.Sprintf("%s (%s): stack %s is not present", e.Name, e.Call, e.Stack))
			}
			continue
		}
		entries = append(entries, e)
		if e.Shell && slices.Contains(e.Events, model.PostShell) && !slices.Contains(det.byCommit, e.Stack) {
			shellEntries = append(shellEntries, e)
		}
	}
	slices.SortStableFunc(entries, func(a, b Entry) int {
		switch {
		case a.Guidance && !b.Guidance:
			return -1
		case !a.Guidance && b.Guidance:
			return 1
		}
		return 0
	})
	return entries, shellEntries, notRun
}

// runEntries calls every entry that runs on ev, in order, each with base plus its options and the
// room left of the budget; a shell entry on post_shell gets the changed files of its suffixes
// (and is not called when there are none). It returns the decisions, the count of hooks explain
// reported and, for explain, the entries of the event left out for their source or by a config. A
// stack's entry gets only the files of projects that do not switch the stack off; without files,
// what the session's own project says decides.
func runEntries(ctx context.Context, handlers map[string]model.Handler, ev model.Event, entries []Entry, changed []string, base model.HookEnv, off func(stack, dir, top string) string, det detection) (decisions []model.Decision, ran int, notRun []string) {
	rep := base.Explain
	var pieces []string // the output so far, in the order the adapter joins it
	for _, e := range entries {
		if !e.RunsOn(ev) {
			if rep.Enabled() && slices.Contains(e.Events, ev.Kind) {
				notRun = append(notRun, fmt.Sprintf("%s (%s): source %q is not one of %s", e.Name, e.Call, ev.Source, strings.Join(e.Sources, ", ")))
			}
			continue
		}
		target := ev
		if e.Shell && ev.Kind == model.PostShell {
			if rep.Enabled() {
				ran++
				rep.Hook(ran, e.Name, e.Call, e.Stack)
				rep.Line(2, "files the call changed: not known without the pre_shell snapshot (explain takes none)")
				rep.Line(2, "decision: check the %s files the call changed, if any", strings.Join(e.Suffixes, " "))
				continue
			}
			target.Edits = editsOfSuffixes(changed, e.Suffixes)
			if len(target.Edits) == 0 {
				continue
			}
		}
		env := base
		if e.Stack != Core {
			env.SwitchedOff = func(dir, top string) bool { return off(e.Stack, dir, top) != "" }
			if config := filterOff(&target, e.Stack, off, det); config != "" {
				if rep.Enabled() {
					notRun = append(notRun, fmt.Sprintf("%s (%s): `stacks = []` in %s switches the hooks of %s off", e.Name, e.Call, config, e.Stack))
				}
				continue
			}
		}
		env.Options, env.Room = e.Options, room(base.Budget, pieces)
		if rep.Enabled() {
			ran++
			rep.Hook(ran, e.Name, e.Call, e.Stack)
			env.Room = roomFor(base.Budget, explainedLen(rep), len(rep.Pieces()))
		}
		if d, ok := call(ctx, handlers[e.Call], e, target, env); ok {
			decisions = append(decisions, d)
			pieces = append(pieces, d.Block...)
			pieces = append(pieces, d.Context...)
		}
	}
	return decisions, ran, notRun
}

// filterOff takes the files out of ev whose project switches the stack off. It returns the config
// that does when the entry has nothing left to do: every file is out, or the event has no files and
// the project the session works in says so. A hook that reads a command asks HookEnv itself.
func filterOff(ev *model.Event, stack string, off func(stack, dir, top string) string, det detection) string {
	if len(ev.Edits) == 0 {
		if ev.Kind == model.PreShell {
			return ""
		}
		return det.off(stack)
	}
	var config string
	var on []model.EditedFile
	for _, edit := range ev.Edits {
		if c := off(stack, filepath.Dir(edit.Path), ""); c != "" {
			config = c
			continue
		}
		on = append(on, edit)
	}
	ev.Edits = on
	if len(on) > 0 {
		return ""
	}
	return config
}

// offStacks are the names of the stacks that are switched off where they were found.
func (d detection) offStacks() []string {
	var names []string
	for _, f := range d.findings {
		if f.Off != "" {
			names = append(names, f.Name)
		}
	}
	return names
}

// off is the config that switches the stack off where it was found, "" when none does.
func (d detection) off(stack string) string {
	i := slices.IndexFunc(d.findings, func(f stacks.Finding) bool { return f.Name == stack })
	if i < 0 {
		return ""
	}
	return d.findings[i].Off
}

// editsOfSuffixes is the files of changed whose name ends in one of suffixes, as diff edits.
func editsOfSuffixes(changed, suffixes []string) []model.EditedFile {
	var edits []model.EditedFile
	for _, p := range changed {
		for _, s := range suffixes {
			if strings.HasSuffix(filepath.Base(p), s) {
				edits = append(edits, model.EditedFile{Path: p, ByDiff: true})
				break
			}
		}
	}
	return edits
}

// silence is the migration check (ADR 0007): the 0.4 plugins installed for this project make
// every hook silent except one line on session start. The explain report states the decision in
// its "migration" section whether or not it silences.
func silence(ctx context.Context, ev model.Event, rep *explain.Report) (model.Decision, bool) {
	root := ev.Root
	if root == "" {
		root = ev.Cwd
	}
	found := oldplugins.Find(ctx, ev.Harness, root)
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
	if ev.Kind == model.SessionStart && !rep.Enabled() {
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

// explainStacks reports the detection: starts are the folders every stack was looked for in, more
// those of one stack by its name.
func explainStacks(rep *explain.Report, doc Doc, detected bool, findings []stacks.Finding, starts []string, more map[string][]string) {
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
				if f.Off != "" {
					rep.Line(1, "%s: hooks off: `stacks = []` in %s", f.Name, f.Off)
				}
				rep.Line(1, "%s: present (%s at %s; detector %s from %s)", f.Name, strings.Join(f.Markers, ", "), f.Root, f.Detect, f.Start)
			case f.Err != nil:
				rep.Line(1, "%s: absent (detector %s could not tell: %s)", f.Name, f.Detect, errkind.Of(f.Err))
			default:
				rep.Line(1, "%s: absent (detector %s found nothing from %s)", f.Name, f.Detect, strings.Join(slices.Concat(from, more[f.Name]), ", "))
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
	if ev.Kind == model.PreShell {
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
	case b.Unit == model.UTF16:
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
	if ev.Kind == model.PostEdit {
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
// missing key, a key that names no event kind or a malformed value gives nothing for that event.
func (l *Loaded) ContextLimits() map[model.EventKind]int {
	if l.err != nil {
		return nil
	}
	limits := map[model.EventKind]int{}
	for name, v := range l.doc.contextLimits {
		kind, known := model.ParseEventKind(name)
		if !known {
			continue
		}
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
