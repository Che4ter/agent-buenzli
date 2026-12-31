// Package setup is the session-start setup check (nothing for the user to set up by hand): `core.setup_check`
// lists what is missing for the plugin to do its job, each item with the command that fixes it
// and the command that records the user's no.
//
// The items come from the stack.toml `[[setup]]` tables, merged by the build into
// options.setup_items of the hook (shape: harnesses/build_lib.py). A detector (a Go function under
// the item's `detect` name: built in for core, Options.Detectors for a stack) only reads; the hook itself writes nothing, the one
// writer is `buenzli setup decline|reset` (store.go), run by the agent after the user's answer.
//
// Fail open (rule INPUT-01): a detector that fails, panics or is late skips its item (one log line,
// event setup_check), and so do the items that require it; a broken decline file reads as no
// declines. All detectors of one event share one deadline (Options.Deadline); the hook answers when it
// is over and a detector still running is abandoned.
package setup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// DefaultDeadline is the time all detectors of one event share (the hook's own timeout is 10 s).
const DefaultDeadline = 6 * time.Second

// Options tune the setup check. The zero Options are the release binary's.
type Options struct {
	// Deadline is the time all detectors of one event share; 0 means DefaultDeadline. Only the
	// goldentest build sets it (core/go/cmd/buenzli), so a golden case can run a late detector fast.
	Deadline time.Duration
	// Detectors are the stacks' setup detectors by the `detect` names of their items (the binary's
	// wiring; core imports no stack). The core items' detectors are built in (coreDetectors) and
	// win over one of the same name here.
	Detectors map[string]Detector
	// PinnedVersions are, by stack, how a project whose buenzli.toml carries no `ref` pins its
	// agent-buenzli version at a root (the Elixir form: mix.lock): the pinned version ("" when none
	// can be read) or an error. The docs and spec offers read them.
	PinnedVersions map[string]func(root string) (string, error)
	// PinRefreshes are, by stack, what the items on such a pin take from Probe.Refresh at a root,
	// with the stack's own filters; false for no offer. For a stack whose pin PinnedVersions reads,
	// core.stacks asks it in place of Probe.Refresh and offers no refresh without it.
	PinRefreshes map[string]func(ctx context.Context, p Probe, root string) (Refresh, bool)
	// RefreshRefusal says why `buenzli refresh` would refuse the pin at root, with the steps by
	// hand; "" when it would not. Probe.Refresh asks it, so an item never names a command that is
	// sure to refuse; nil (tests) means nothing is refused.
	RefreshRefusal func(root string) (reason string, steps []string, err error)

	goos     string                            // the OS the commands are rendered for; "" = runtime.GOOS (tests)
	exePath  func() string                     // the running binary; nil = runningBinary (tests)
	readFile func(path string) ([]byte, error) // reads a root's buenzli.toml; nil = readConfigFile (tests)
	binary   string                            // the binary's version; "" = version.String() (tests)
}

func (o Options) deadline() time.Duration {
	if o.Deadline > 0 {
		return o.Deadline
	}
	return DefaultDeadline
}

func (o Options) targetOS() string {
	if o.goos != "" {
		return o.goos
	}
	return runtime.GOOS
}

func (o Options) exe() string {
	if o.exePath != nil {
		return o.exePath()
	}
	return runningBinary()
}

// Handler is the hook `core.setup_check` run with o.
func Handler(o Options) model.Handler {
	return func(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
		return o.handle(ctx, ev, env)
	}
}

// OptOutFile is the file, below .claude/ at the Git root or a stack root, that silences the check.
const OptOutFile = ".claude/buenzli-setup-check-off"

// idPattern is the item-id grammar: the handler-name grammar of core/go/dispatch (callPattern).
var idPattern = regexp.MustCompile(`^[a-z][a-z0-9]*\.[a-z][a-z0-9_]*$`)

// ValidID reports whether id follows the item-id grammar.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// KnownID reports whether id names a setup item of this version: a core item or one of the stacks'
// detectors (an item is called like its detector), or a name a no is kept under (DeclineAs).
func KnownID(id string, stacks map[string]Detector) bool {
	_, core := coreDetectors[id]
	_, stack := stacks[id]
	return core || stack || id == stacksOff
}

// Probe is what a detector gets.
type Probe struct {
	Harness    model.Harness
	Start      string            // the session's start folder
	Top        string            // the Git worktree root, "" without Git
	DataDir    string            // the plugin data folder, "" when the hook has none
	PluginRoot string            // the plugin's root (the parent of the tree's hooks/ folder)
	Stacks     []string          // the stacks present, in dispatch order
	StackRoots map[string]string // stack name -> the root its detector found
	Options    model.Options     // the item's `options`
	ItemID     string            // the id of the item being detected (for log lines)
	// Declined tells whether the item's finding at a root is declined (the decline store); nil
	// means none is. A detector that looks at several roots skips a declined root's finding.
	Declined func(id, root string) bool
	// configs is the run's one read of buenzli.toml per root (nil: each detector reads its own).
	configs *configCache
	// memo is the run's shared answers of Memo (nil: each detector computes its own).
	memo *runMemo
	// log is the run's logger, read once from the handler's context (the zero Logger writes);
	// this package's detectors log through it (packages they call log through their ctx).
	log hooklog.Logger
	// goos is the OS commands are rendered for ("" = runtime.GOOS).
	goos string
	// pinned are the run's pinned-version readers by stack (Options.PinnedVersions).
	pinned map[string]func(root string) (string, error)
	// pinRefresh are the run's pin refreshes by stack (Options.PinRefreshes).
	pinRefresh map[string]func(ctx context.Context, p Probe, root string) (Refresh, bool)
	// refreshRefusal is the run's Options.RefreshRefusal.
	refreshRefusal func(root string) (reason string, steps []string, err error)
	// binary is the binary's version ("" = version.String()).
	binary string
}

func (p Probe) targetOS() string {
	if p.goos != "" {
		return p.goos
	}
	return runtime.GOOS
}

// runMemo holds the answers detectors of one run share through Probe.Memo, each key computed once
// under its own sync.Once (the detectors run at once).
type runMemo struct {
	mu   sync.Mutex
	keys map[string]*memoEntry
}

type memoEntry struct {
	once sync.Once
	v    any
	err  error
}

// Memo is f's answer for key, computed once per setup run and shared by every detector of the run
// (a stack's detectors walk the same root and read the same files). Outside a run (a
// detector called directly) f runs every time. key should name the stack and what it caches.
func (p Probe) Memo(key string, f func() (any, error)) (any, error) {
	if p.memo == nil {
		return f()
	}
	p.memo.mu.Lock()
	e, ok := p.memo.keys[key]
	if !ok {
		e = &memoEntry{}
		p.memo.keys[key] = e
	}
	p.memo.mu.Unlock()
	e.once.Do(func() { e.v, e.err = f() })
	return e.v, e.err
}

// Result is a detector's answer.
type Result struct {
	Missing bool
	// Root is the root a project item is keyed by in the decline store and printed as --root: ""
	// means the probe's Top, or Start without Git.
	Root string
	// Vars fill the placeholders {name} of the item's message and fix; only the names listed in the
	// item's options.vars are used.
	Vars map[string]string
	// DeclineFor is the plugin's minor version ("v0.8") when a no to this finding holds only for
	// it; the printed decline command carries it. "" is a no for good.
	DeclineFor string
	// DeclineAs is the id a no to this finding is kept under, for a finding that an earlier no to
	// the item does not cover; "" is the item's own id.
	DeclineAs string
}

// Detector tells whether one item is missing. It must only read; an error means "could not tell".
// ctx is the parent of every git call it makes.
type Detector func(ctx context.Context, p Probe) (Result, error)

// detector is the detector of a setup item's `detect` name: a built-in core one first, else one of
// o.Detectors.
func (o Options) detector(name string) (Detector, bool) {
	if d, ok := coreDetectors[name]; ok {
		return d, true
	}
	d, ok := o.Detectors[name]
	return d, ok
}

// item is one parsed element of options.setup_items.
type item struct {
	ID, Stack, Detect, Scope, Message, Fix string
	Optional                               bool
	Requires                               []string
	Options                                model.Options // the item's own "options" object, for its detector
}

func logItem(l hooklog.Logger, id, outcome string, extra map[string]any) {
	rec := map[string]any{"event": "setup_check", "outcome": outcome}
	if id != "" {
		rec["item"] = id
	}
	for k, v := range extra {
		rec[k] = v
	}
	l.Event(rec, "setup_check")
}

// hookOptions are the entry options of the setup check (an unexported options struct; the name
// options would differ from the exported Options only in case).
type hookOptions struct {
	items []item // options.setup_items, the well-formed items
}

func readHookOptions(log hooklog.Logger, o model.Options) hookOptions {
	return hookOptions{items: parseItems(log, o)}
}

// parseItems reads options.setup_items (no items when it is not a list); a malformed element is
// skipped and logged through log. An item's id, stack, detect, scope and message must be JSON
// strings (fix a string or none, optional true or false, requires the string items of a list).
func parseItems(log hooklog.Logger, options model.Options) []item {
	var items []item
	for i, obj := range options.Objects("setup_items") {
		if !obj.OK {
			logItem(log, "", "skipped", map[string]any{"reason": "setup item is not an object", "error": "setup item is not an object", "index": i})
			continue
		}
		m := obj.Options
		it := item{Options: m.Sub("options")}
		var ok1, ok2, ok3, ok4, ok5 bool
		it.ID, ok1 = m.StringOK("id")
		it.Stack, ok2 = m.StringOK("stack")
		it.Detect, ok3 = m.StringOK("detect")
		it.Scope, ok4 = m.StringOK("scope")
		it.Message, ok5 = m.StringOK("message")
		it.Fix = m.String("fix", "")
		it.Optional = m.Bool("optional", false)
		it.Requires = m.Strings("requires", nil)
		if !(ok1 && ok2 && ok3 && ok4 && ok5) || !idPattern.MatchString(it.ID) || (it.Scope != "project" && it.Scope != "machine") {
			logItem(log, it.ID, "skipped", map[string]any{"reason": "malformed setup item", "error": "malformed setup item", "index": i})
			continue
		}
		items = append(items, it)
	}
	return items
}

// A late detector's error and a panic's error; their kinds tell the log line which.
type deadlineError struct{}

func (deadlineError) Error() string { return "setup detector missed the shared deadline" }

// Kind is errkind.Timeout.
func (deadlineError) Kind() errkind.Kind { return errkind.Timeout }

type panicError struct{ value any }

func (e panicError) Error() string { return fmt.Sprintf("setup detector panicked: %v", e.value) }

// Kind is errkind.Panic.
func (panicError) Kind() errkind.Kind { return errkind.Panic }

type outcome struct {
	res Result
	err error
}

// runDetector runs d in its own goroutine and sends its outcome; a panic is an error. The
// goroutine owns out's send side and sends exactly once; out is buffered, so a detector that
// misses the shared deadline is abandoned: it ends with the process or when the detector honours
// ctx, and nothing waits for it.
func runDetector(ctx context.Context, d Detector, p Probe, out chan<- outcome) {
	go func() {
		defer func() {
			if r := recover(); r != nil { // fail-open isolation: one detector's crash is its error, never the session's
				out <- outcome{err: panicError{r}}
			}
		}()
		res, err := d(ctx, p)
		out <- outcome{res: res, err: err}
	}()
}

// status is the outcome of one item's evaluation ("" while it is still being evaluated).
type status string

// The status values; the explain report prints them as they are.
const (
	stMissing   status = "missing"
	stPresent   status = "present"
	stDeclined  status = "declined"
	stSkipped   status = "skipped"
	stRequires  status = "requires"
	stAbsent    status = "absent"
	stNoProject status = "noproject"
)

type evaluated struct {
	it     item
	status status
	detail string // the error type, the blocking id, or the stack and why it does not count
	res    Result
	root   string // the root a project item is keyed by
}

// OptedOut reports whether the check is silenced for the event: BUENZLI_SETUP_CHECK=off, or an
// opt-out file at the Git root (the start folder without Git) or at a detected stack root.
func optedOut(ev model.Event, env model.HookEnv) (bool, string) {
	if os.Getenv("BUENZLI_SETUP_CHECK") == "off" {
		return true, "BUENZLI_SETUP_CHECK=off"
	}
	roots := []string{eventRoot(ev)}
	names := make([]string, 0, len(env.StackRoots))
	for name := range env.StackRoots {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		roots = append(roots, env.StackRoots[name])
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(OptOutFile))
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return true, path
		}
	}
	return false, ""
}

func eventRoot(ev model.Event) string {
	if ev.Root != "" {
		return ev.Root
	}
	return ev.Start
}

// pluginRoot is the plugin's root: the parent of the tree's hooks/ folder.
func pluginRoot(env model.HookEnv) string {
	if env.PluginRoot == "" {
		return ""
	}
	return filepath.Dir(filepath.Clean(env.PluginRoot))
}

// evaluate runs the detectors of the items whose stack is present (all at once, under the shared
// deadline derived from ctx) and settles every item's status in order. Its log lines, and the
// detectors' (Probe.log), go through log.
func (o Options) evaluate(ctx context.Context, log hooklog.Logger, ev model.Event, env model.HookEnv, items []item) []evaluated {
	present := func(it item) bool {
		return it.Stack == "core" || slices.Contains(env.Stacks, it.Stack) && !slices.Contains(env.OffStacks, it.Stack)
	}
	declines := loadAllDeclines(log, env.DataDir, eventRoot(ev))
	if v, err := versions.Parse(cmp.Or(o.binary, version.String())); err == nil {
		declines.minor = v.MinorTag()
	}
	base := Probe{Harness: ev.Harness, Start: ev.Start, Top: ev.Root, DataDir: env.DataDir, PluginRoot: pluginRoot(env),
		Stacks: env.Stacks, StackRoots: env.StackRoots, Declined: declines.Has, configs: newConfigCache(o.readFile), memo: &runMemo{keys: map[string]*memoEntry{}}, log: log, goos: o.targetOS(), pinned: o.PinnedVersions, pinRefresh: o.PinRefreshes, refreshRefusal: o.RefreshRefusal, binary: o.binary}
	dctx, cancel := context.WithTimeout(ctx, o.deadline())
	defer cancel()
	chans := o.startDetectors(dctx, base, items, present)
	st := settler{log: log, ev: ev, env: env, items: items, present: present, declines: declines,
		outs: collectOutcomes(dctx, chans), byID: map[string]int{}, memo: map[string]*evaluated{}}
	for i, it := range items {
		st.byID[it.ID] = i
	}
	out := make([]evaluated, len(items))
	for i := range items {
		out[i] = *st.eval(i)
	}
	return out
}

// startDetectors starts the detector of every item whose stack is present; the outcome comes on
// the item's channel (nil for an item that runs none). An unknown detector is an outcome at once.
func (o Options) startDetectors(dctx context.Context, base Probe, items []item, present func(item) bool) []<-chan outcome {
	chans := make([]<-chan outcome, len(items))
	for i, it := range items {
		if !present(it) {
			continue
		}
		ch := make(chan outcome, 1)
		chans[i] = ch
		d, ok := o.detector(it.Detect)
		if !ok {
			ch <- outcome{err: errors.New("unknown setup detector")}
			continue
		}
		p := base
		p.Options = it.Options
		p.ItemID = it.ID
		runDetector(dctx, d, p, ch)
	}
	return chans
}

// collectOutcomes waits for each started detector until the shared deadline; a detector that has
// not answered by then is a deadlineError.
func collectOutcomes(dctx context.Context, chans []<-chan outcome) []outcome {
	outs := make([]outcome, len(chans))
	for i := range chans {
		if chans[i] == nil {
			continue
		}
		select {
		case outs[i] = <-chans[i]:
		default:
			select {
			case outs[i] = <-chans[i]:
			case <-dctx.Done():
				select { // a result that arrived with the deadline still counts
				case outs[i] = <-chans[i]:
				default:
					outs[i] = outcome{err: deadlineError{}}
				}
			}
		}
	}
	return outs
}

// settler settles the status of each item from the detector outcomes and the requirements.
type settler struct {
	log      hooklog.Logger
	ev       model.Event
	env      model.HookEnv
	items    []item
	present  func(item) bool
	declines Declines
	outs     []outcome
	byID     map[string]int
	memo     map[string]*evaluated
}

// eval settles item i once (memoized).
func (st *settler) eval(i int) *evaluated {
	it := st.items[i]
	if e, ok := st.memo[it.ID]; ok {
		return e // an entry still in evaluation (status "") is a requires cycle: not present
	}
	// memo is set before the requirements are walked, so a cycle re-enters through the
	// in-progress entry above and ends: every item of it is "requires", none is offered
	e := &evaluated{it: it}
	st.memo[it.ID] = e
	if !st.present(it) {
		e.status, e.detail = stAbsent, it.Stack+" absent"
		if slices.Contains(st.env.OffStacks, it.Stack) {
			e.detail = it.Stack + " switched off by `stacks = []`"
		}
		return e
	}
	for _, need := range it.Requires {
		j, known := st.byID[need]
		if !known {
			continue // a required item the harness filtered out counts as satisfied
		}
		if st.eval(j).status != stPresent {
			e.status, e.detail = stRequires, need
			return e
		}
	}
	o := st.outs[i]
	if o.err != nil {
		e.status, e.detail = stSkipped, string(errkind.Of(o.err))
		logItem(st.log, it.ID, "skipped", map[string]any{"error": e.detail})
		return e
	}
	e.res = o.res
	e.root = ""
	if it.Scope == "project" {
		e.root = cmp.Or(o.res.Root, st.ev.Root, st.env.StackRoots[it.Stack])
		if e.root == "" {
			// outside any project (no Git root, no root from the detector): a project item has
			// nothing to be about, only machine items apply
			e.status = stNoProject
			return e
		}
	}
	switch {
	case !o.res.Missing:
		e.status = stPresent
	case st.declines.Has(cmp.Or(o.res.DeclineAs, it.ID), e.root):
		e.status = stDeclined
	default:
		e.status = stMissing
	}
	return e
}

func (o Options) handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	rep := env.Explain
	if off, why := optedOut(ev, env); off {
		rep.Line(2, "decision: nothing (opted out: %s)", why)
		return model.Decision{}, nil
	}
	log := hooklog.FromContext(ctx) // the one read of the run's logger; everything below takes log
	items := readHookOptions(log, env.Options).items
	if len(items) == 0 {
		rep.Line(2, "setup items: none declared")
		rep.Line(2, "decision: nothing")
		return model.Decision{}, nil
	}
	results := o.evaluate(ctx, log, ev, env, items)
	var missing []evaluated
	for _, e := range results {
		if e.status == stMissing {
			missing = append(missing, e)
		}
	}
	text := o.render(log, ev, env, missing)
	if rep.Enabled() {
		for _, e := range results {
			switch e.status {
			case stRequires:
				rep.Line(2, "%s: not run (requires %s)", e.it.ID, e.detail)
			case stAbsent:
				rep.Line(2, "%s: not run (stack %s)", e.it.ID, e.detail)
			case stNoProject:
				rep.Line(2, "%s: not run (no project)", e.it.ID)
			case stSkipped:
				rep.Line(2, "%s: skipped (%s)", e.it.ID, e.detail)
			default:
				rep.Line(2, "%s: %s", e.it.ID, e.status)
			}
		}
		if size := env.Budget.Len(text); size > 0 {
			rep.Line(2, "decision: send the setup check (%d missing, %d %s)", len(missing), size, env.Budget.UnitName())
			rep.Output(size)
		} else {
			rep.Line(2, "decision: nothing")
		}
		return model.Decision{}, nil
	}
	if text == "" {
		return model.Decision{}, nil
	}
	return model.Decision{Context: []string{text}}, nil
}

// placeholderRe matches {{ and }} (a literal brace) or a {name} placeholder (group 1), left to right;
// harnesses/build_lib.py PLACEHOLDER_RE is the same expression, so the builder and expand read a text alike.
var placeholderRe = regexp.MustCompile(`\{\{|\}\}|\{([^{}]*)\}`)

// oneLine folds every line break into a space, so an item stays one line (the budget cuts at line breaks).
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\r", " ", "\n", " ").Replace(s)), " ")
}

// expand fills {buenzli}, {root} and the item's vars; any other placeholder stays as written and is
// logged through log. {{ and }} render a literal { and }.
func expand(log hooklog.Logger, text string, e evaluated, buenzli, root string) string {
	return expandText(log, text, e, buenzli, root, true)
}

// expandText is the one scan for item text (withVars) and var values (not withVars: a var may name
// {buenzli} and {root} and use {{ }}, but no other var, so there is no recursion and no log line).
func expandText(log hooklog.Logger, text string, e evaluated, buenzli, root string, withVars bool) string {
	allowed := e.it.Options.Strings("vars", nil) // the item's options.vars: the vars a placeholder may name
	return placeholderRe.ReplaceAllStringFunc(text, func(m string) string {
		switch m {
		case "{{":
			return "{"
		case "}}":
			return "}"
		}
		name := m[1 : len(m)-1]
		switch name {
		case "buenzli":
			return buenzli
		case "root":
			return root
		}
		if !withVars {
			return m
		}
		for _, a := range allowed {
			if a == name {
				if v, ok := e.res.Vars[name]; ok {
					return oneLine(expandText(log, v, e, buenzli, root, false))
				}
			}
		}
		logItem(log, e.it.ID, "unknown_placeholder", map[string]any{"reason": "unknown placeholder", "placeholder": name})
		return m
	})
}

const intro = "agent-buenzli setup check for %s: %s. Ask the user before each item that changes something " +
	"(one yes per item, or one yes for all if the user offers it). On a no, change nothing and run the item's " +
	"decline command, so the check stops listing it (it writes the plugin's data folder or, without one, .claude/ in the project, so the shell may ask for " +
	"permission). Items that need a restart apply from the next session."

const outro = "Silence this check: BUENZLI_SETUP_CHECK=off, or an empty file .claude/buenzli-setup-check-off."

// counts names the required items as "missing" and the optional ones apart, so the number matches
// the numbered list below it.
func counts(missing []evaluated) string {
	optional := 0
	for _, e := range missing {
		if e.it.Optional {
			optional++
		}
	}
	out := fmt.Sprintf("%d missing", len(missing)-optional)
	if optional > 0 {
		out += fmt.Sprintf(", %d optional", optional)
	}
	return out
}

// render is the context text of the missing items; "" when none.
func (o Options) render(log hooklog.Logger, ev model.Event, env model.HookEnv, missing []evaluated) string {
	if len(missing) == 0 {
		return ""
	}
	sh := newShell(o.targetOS(), ev.Harness)
	prRoot, exe := pluginRoot(env), o.exe()
	buenzli := ""
	if sh.hasBinary(prRoot, exe) {
		buenzli = sh.command(prRoot, exe) // else the commands name `buenzli` plainly
	}
	named := buenzli
	if named == "" {
		named = "buenzli" // a fix and a decline still read as a command
	}
	var lines []string
	lines = append(lines, fmt.Sprintf(intro, eventRoot(ev), counts(missing)))
	line := func(e evaluated) string {
		root := e.root
		if root == "" {
			root = eventRoot(ev)
		}
		quotedRoot := sh.quote(root)
		// Without a data folder the decline is kept in the project (--project-dir), where the
		// next session's hook reads it back (loadAllDeclines).
		decline := named + " setup decline " + cmp.Or(e.res.DeclineAs, e.it.ID)
		if e.it.Scope == "project" {
			decline += " --root " + quotedRoot
		}
		if e.res.DeclineFor != "" {
			decline += " --for " + e.res.DeclineFor
		}
		if env.DataDir != "" {
			decline += " --data-dir " + sh.quote(env.DataDir)
		} else {
			decline += " --project-dir " + sh.quote(eventRoot(ev))
		}
		out := oneLine(expand(log, e.it.Message, e, named, quotedRoot))
		if fix := oneLine(expand(log, e.it.Fix, e, named, quotedRoot)); fix != "" {
			out += " Fix: " + fix
		}
		return out + " Decline: " + decline
	}
	n := 0
	var optional []evaluated
	for _, e := range missing {
		if e.it.Optional {
			optional = append(optional, e)
			continue
		}
		n++
		lines = append(lines, fmt.Sprintf("%d. %s", n, line(e)))
	}
	if len(optional) > 0 {
		lines = append(lines, "Optional:")
		for _, e := range optional {
			lines = append(lines, "- "+line(e))
		}
	}
	lines = append(lines, outro)
	return strings.Join(lines, "\n")
}
