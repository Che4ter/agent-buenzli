package speccheck

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

const hookBadSpec = "# Spec\n\nNothing about screens.\n"
const hookRulesText = "---\npaths: []\n---\n# Specs for changes across screens\n\nSPEC-01 text.\n"

type hookProject struct {
	root, data, plugin, log string
}

func newHookProject(t *testing.T) hookProject {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := hookProject{root: filepath.Join(base, "demo_app"), data: filepath.Join(base, "data"), plugin: filepath.Join(base, "hooks"), log: filepath.Join(base, "hook.log")}
	for _, d := range []string{p.root, p.plugin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put(t, p.plugin, "core-spec.md", hookRulesText)
	t.Setenv("BUENZLI_CREDO_LOG", p.log)
	return p
}

func (p hookProject) event(session string, rels ...string) model.Event {
	ev := model.Event{Kind: "post_edit", Harness: "claude", Cwd: p.root, Start: p.root, Root: p.root, SessionID: session}
	for _, rel := range rels {
		ev.Edits = append(ev.Edits, model.EditedFile{Path: filepath.Join(p.root, filepath.FromSlash(rel))})
	}
	return ev
}

func (p hookProject) env() model.HookEnv {
	return model.HookEnv{PluginRoot: p.plugin, DataDir: p.data, Options: model.NewOptions(map[string]any{"file": "core-spec.md"})}
}

func ctxText(d model.Decision) string { return strings.Join(d.Context, "\n\n") }

func TestHandleOnlyMatchingGlobs(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, "docs/superpowers/specs/a.md", hookBadSpec)
	put(t, p.root, "specs/b.md", hookBadSpec)
	put(t, p.root, "lib/x.ex", "x")
	if d := handled(t)(o.Handle(context.Background(), p.event("s", "specs/b.md", "lib/x.ex"), p.env())); len(d.Context) != 0 || len(d.Block) != 0 {
		t.Fatalf("outside the globs must stay silent: %v", d)
	}
	d := handled(t)(o.Handle(context.Background(), p.event("s", "docs/superpowers/specs/a.md"), p.env()))
	if !strings.Contains(ctxText(d), "docs/superpowers/specs/a.md:1: SPEC-01: ") {
		t.Fatalf("%v", d)
	}
	put(t, p.root, "buenzli.toml", "[spec]\nspecs = [\"specs/*.md\"]\n")
	d = handled(t)(o.Handle(context.Background(), p.event("t", "specs/b.md"), p.env()))
	if !strings.Contains(ctxText(d), "specs/b.md:1: SPEC-01: ") {
		t.Fatalf("widened glob: %v", d)
	}
}

func TestHandleBundledRulesOncePerSession(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, "docs/specs/a.md", hookBadSpec)
	first := handled(t)(o.Handle(context.Background(), p.event("s1", "docs/specs/a.md"), p.env()))
	if !strings.Contains(ctxText(first), "SPEC-01 text.") {
		t.Fatalf("rules missing: %v", first)
	}
	second := handled(t)(o.Handle(context.Background(), p.event("s1", "docs/specs/a.md"), p.env()))
	if strings.Contains(ctxText(second), "SPEC-01 text.") || !strings.Contains(ctxText(second), "SPEC-01: ") {
		t.Fatalf("repeat must carry findings only: %v", second)
	}
	other := handled(t)(o.Handle(context.Background(), p.event("s2", "docs/specs/a.md"), p.env()))
	if !strings.Contains(ctxText(other), "SPEC-01 text.") {
		t.Fatalf("another session gets the rules again: %v", other)
	}
	entries, err := os.ReadDir(filepath.Join(p.data, "spec-phase"))
	if err != nil || len(entries) != 2 {
		t.Fatalf("state files: %v %v", entries, err)
	}
	// a project with its generated copy never gets the bundled text
	put(t, p.root, ".claude/rules/core-spec.md", "generated")
	d := handled(t)(o.Handle(context.Background(), p.event("s3", "docs/specs/a.md"), p.env()))
	if strings.Contains(ctxText(d), "SPEC-01 text.") {
		t.Fatalf("generated copy present: %v", d)
	}
}

// TestBundledRulesFollowUI: the bundled text is the one for the project's [spec] ui, a changed
// setting sends the other text in the same session, and malformed markers never stop the rules.
func TestBundledRulesFollowUI(t *testing.T) {
	const source = "# Specs\n<!-- ui:begin -->\nscreen text\n<!-- ui:end -->\n<!-- no-ui:begin -->\nunit text\n<!-- no-ui:end -->\n"
	const preamble = "Spec-phase rules (bundled; this project has no .claude/rules/core-spec.md), binding:\n"
	o := &Options{}
	p := newHookProject(t)
	put(t, p.plugin, "core-spec.md", source)
	put(t, p.root, "docs/specs/a.md", hookBadSpec)
	rules := func() string {
		t.Helper()
		d := handled(t)(o.Handle(t.Context(), p.event("s", "docs/specs/a.md"), p.env()))
		for _, c := range d.Context {
			if text, ok := strings.CutPrefix(c, preamble); ok {
				return text
			}
		}
		return ""
	}
	if got, want := rules(), "# Specs\nscreen text"; got != want {
		t.Errorf("Handle(no [spec]) rules = %q, want %q", got, want)
	}
	put(t, p.root, "buenzli.toml", "[spec]\nui = false\n")
	if got, want := rules(), "# Specs\nunit text"; got != want {
		t.Errorf("Handle(ui = false) rules = %q, want %q", got, want)
	}
	if got := rules(); got != "" {
		t.Errorf("Handle(ui = false, again) rules = %q, want none", got)
	}
	put(t, p.plugin, "core-spec.md", strings.Replace(source, "<!-- ui:end -->\n", "", 1))
	if got, want := rules(), "# Specs\nscreen text\nunit text"; got != want {
		t.Errorf("Handle(unclosed block) rules = %q, want %q", got, want)
	}
	if log, err := os.ReadFile(p.log); err != nil || !strings.Contains(string(log), `"file":"core-spec.md"`) {
		t.Errorf("Handle(unclosed block) log = %q, %v; want a line naming core-spec.md", log, err)
	}
}

func TestHandleNoDataDirSendsEachTime(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, "docs/specs/a.md", hookBadSpec)
	env := p.env()
	env.DataDir = ""
	for i := 0; i < 2; i++ {
		if d := handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md"), env)); !strings.Contains(ctxText(d), "SPEC-01 text.") {
			t.Fatalf("call %d: %v", i, d)
		}
	}
}

func TestHandleUnreadableSkippedAndLogged(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, "docs/specs/dir.md/x", "x") // docs/specs/dir.md is a folder: unreadable as a file
	d := handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/dir.md"), p.env()))
	if len(d.Block) != 0 {
		t.Fatalf("%v", d)
	}
	raw, _ := os.ReadFile(p.log)
	if !strings.Contains(string(raw), `"event":"spec_phase"`) || !strings.Contains(string(raw), `"outcome":"skipped"`) || !strings.Contains(string(raw), `"file":"docs/specs/dir.md"`) {
		t.Fatalf("log: %s", raw)
	}
	// an invalid [spec] table: one skip line, the default globs apply
	put(t, p.root, "buenzli.toml", "[spec]\nspecs = 3\n")
	put(t, p.root, "docs/specs/a.md", hookBadSpec)
	os.Remove(p.log)
	d = handled(t)(o.Handle(context.Background(), p.event("s9", "docs/specs/a.md"), p.env()))
	raw, _ = os.ReadFile(p.log)
	if !strings.Contains(string(raw), `"file":"buenzli.toml"`) || !strings.Contains(ctxText(d), "SPEC-01: ") {
		t.Fatalf("log %s ctx %v", raw, d)
	}
}

// A buenzli.toml with a key of 33 parts is not decoded: the hook goes on with the default globs and
// one log line.
func TestHandleDeepConfigFailsOpen(t *testing.T) {
	p := newHookProject(t)
	put(t, p.root, "buenzli.toml", strings.Repeat("a.", 32)+"a = 1\n")
	put(t, p.root, "docs/specs/a.md", hookBadSpec)
	d := handled(t)((&Options{}).Handle(t.Context(), p.event("s", "docs/specs/a.md"), p.env()))
	raw, _ := os.ReadFile(p.log)
	if n := strings.Count(string(raw), `"file":"buenzli.toml"`); n != 1 || !strings.Contains(string(raw), `"error":"refused"`) {
		t.Errorf("log = %s, want one line with the refusal", raw)
	}
	if !strings.Contains(ctxText(d), "SPEC-01: ") {
		t.Errorf("Handle(a config of 33 parts) = %v, want the findings of the default globs", d)
	}
}

func TestHandleNeverBlocks(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, "docs/specs/a.md", hookBadSpec)
	d := handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md"), p.env()))
	if len(d.Block) != 0 || len(d.Context) == 0 {
		t.Fatalf("%v", d)
	}
}

func TestHandleCleanSpecSilentWithGeneratedCopy(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, ".claude/rules/core-spec.md", "generated")
	put(t, p.root, "docs/specs/a.md", "Screens, actors and data flow: not applicable: a refactor\n")
	if d := handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md"), p.env())); len(d.Context) != 0 {
		t.Fatalf("%v", d)
	}
}

// TestHandlePlanUsesProjectGlobs: the hook gives the plan checker the project's [spec] table, so
// with ui = false a plan whose spec has no flow table gets no note.
func TestHandlePlanUsesProjectGlobs(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, ".claude/rules/core-spec.md", "generated")
	put(t, p.root, "buenzli.toml", "[spec]\nui = false\n")
	put(t, p.root, "docs/specs/a.md", structureNA)
	put(t, p.root, "docs/plans/p.md", planDoc("### Task 1: x\n"))
	d := handled(t)(o.Handle(t.Context(), p.event("s", "docs/plans/p.md"), p.env()))
	if got := ctxText(d); got != "" {
		t.Errorf("Handle(plan, ui = false) context = %q, want none", got)
	}
}

func TestHandleExplain(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, "docs/specs/a.md", hookBadSpec)
	env := p.env()
	env.Explain = explain.New()
	d := handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md", "lib/x.ex"), env))
	if len(d.Context) != 0 {
		t.Fatalf("%v", d)
	}
	text := env.Explain.String()
	for _, want := range []string{"spec: docs/specs/a.md", "SPEC-01", "would send the bundled rules"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}
	if _, err := os.Stat(p.data); err == nil {
		t.Fatal("explain wrote state")
	}
}

const hookRowSpec = "## Screens, actors and data flow\n\n" +
	"| Flow | Screen (new/existing) | Route, access scope | Actor, where checked | Reads from | Writes through, dedupe key | Updated by (topic, message) | Reference module, difference |\n" +
	"|---|---|---|---|---|---|---|---|\n" +
	"| Guest reserves | `Mod.Missing` | /g | guest | x | x | x | x |\n"

func TestHandleDeadlineGivesNoteNotFinding(t *testing.T) {
	o := setup(t)
	p := newHookProject(t)
	put(t, p.root, ".claude/rules/core-spec.md", "generated")
	put(t, p.root, "docs/specs/a.md", hookRowSpec)
	env := p.env()
	env.Stacks, env.StackRoots = []string{"fake"}, map[string]string{"fake": p.root}
	// a deadline already past: the context is cancelled at once, whatever the timer resolution (Windows ticks at ~15 ms)
	d := handled(t)(o.handle(context.Background(), p.event("s", "docs/specs/a.md"), env, -time.Second))
	text := ctxText(d)
	if strings.Contains(text, "SPEC-02") || !strings.Contains(text, "note: not checked") {
		t.Fatalf("%q", text)
	}
}

func TestHandleBundledRulesNotLostWhenRoomIsShort(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, "docs/specs/a.md", hookBadSpec)
	env := p.env()
	env.Budget = model.Budget{Unit: "utf16", Max: 10000}
	env.Room = 60 // the finding fits, the rules do not
	d := handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md"), env))
	if strings.Contains(ctxText(d), "SPEC-01 text.") || !strings.Contains(ctxText(d), "SPEC-01: ") {
		t.Fatalf("%q", ctxText(d))
	}
	if _, err := os.Stat(filepath.Join(p.data, "spec-phase")); err == nil {
		t.Fatal("rules recorded as sent though not sent")
	}
	env.Room = 10000
	d = handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md"), env))
	if !strings.Contains(ctxText(d), "SPEC-01 text.") {
		t.Fatalf("next edit must send the rules: %q", ctxText(d))
	}
}

func TestHandleNotesOncePerSession(t *testing.T) {
	o := setup(t)
	p := newHookProject(t)
	put(t, p.root, ".claude/rules/core-spec.md", "generated")
	put(t, p.root, "docs/specs/a.md", hookRowSpec)
	env := p.env()
	env.Stacks = []string{}
	first := ctxText(handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md"), env)))
	if !strings.Contains(first, "note: ") {
		t.Fatalf("%q", first)
	}
	if again := ctxText(handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md"), env))); again != "" {
		t.Fatalf("repeat note: %q", again)
	}
	if other := ctxText(handled(t)(o.Handle(context.Background(), p.event("s2", "docs/specs/a.md"), env))); !strings.Contains(other, "note: ") {
		t.Fatalf("new session: %q", other)
	}
	// findings are not once-only
	put(t, p.root, "docs/specs/b.md", hookBadSpec)
	for i := 0; i < 2; i++ {
		if d := ctxText(handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/b.md"), env))); !strings.Contains(d, "SPEC-01: ") {
			t.Fatalf("%q", d)
		}
	}
}

func TestHandleSymlinkedRoot(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, "docs/specs/a.md", hookBadSpec)
	link := filepath.Join(filepath.Dir(p.root), "link")
	if err := os.Symlink(p.root, link); err != nil {
		t.Skip(err)
	}
	ev := p.event("s", "docs/specs/a.md")
	ev.Root, ev.Start = link, link // the root as given, the edit resolved
	d := handled(t)(o.Handle(context.Background(), ev, p.env()))
	if !strings.Contains(ctxText(d), "docs/specs/a.md:1: SPEC-01: ") {
		t.Fatalf("%v", d)
	}
	ev = p.event("s2", "docs/specs/a.md")
	ev.Edits[0].Path = filepath.Join(link, "docs/specs/a.md") // the edit as given, the root resolved
	d = handled(t)(o.Handle(context.Background(), ev, p.env()))
	if !strings.Contains(ctxText(d), "SPEC-01: ") {
		t.Fatalf("%v", d)
	}
}

type noteResolver struct{ transient bool }

func (noteResolver) Names(span string) []Name {
	if strings.HasPrefix(span, "Mod.") {
		return []Name{{Text: span, Kind: "module"}}
	}
	return nil
}

func (r noteResolver) Resolve(context.Context, string, Name) (bool, error) {
	return false, &NoteError{Msg: "index incomplete", Transient: r.transient}
}

func TestHandleNotesWithinBudget(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, ".claude/rules/core-spec.md", "generated")
	put(t, p.root, "docs/specs/a.md", hookRowSpec)
	put(t, p.root, "docs/specs/b.md", hookRowSpec)
	env := p.env()
	env.Stacks = []string{}
	env.Budget = model.Budget{Unit: "utf16", Max: 10000}
	env.Room = 90 // one note line fits, two do not
	d := ctxText(handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md", "docs/specs/b.md"), env)))
	if !strings.Contains(d, "docs/specs/a.md: note") || strings.Contains(d, "docs/specs/b.md: note") {
		t.Fatalf("%q", d)
	}
	env.Room = 10000
	d = ctxText(handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md", "docs/specs/b.md"), env)))
	if strings.Contains(d, "docs/specs/a.md: note") || !strings.Contains(d, "docs/specs/b.md: note") {
		t.Fatalf("the cut note must come next, the sent one not repeat: %q", d)
	}
}

func TestHandleTransientNotesNotDeduplicated(t *testing.T) {
	o := setup(t)
	useResolver(o, "fake", "fake.always", noteResolver{transient: true})
	p := newHookProject(t)
	put(t, p.root, ".claude/rules/core-spec.md", "generated")
	put(t, p.root, "docs/specs/a.md", hookRowSpec)
	env := p.env()
	env.Stacks, env.StackRoots = []string{"fake"}, map[string]string{"fake": p.root}
	for i := 0; i < 2; i++ {
		if d := ctxText(handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md"), env))); !strings.Contains(d, "index incomplete") {
			t.Fatalf("call %d: %q", i, d)
		}
	}
	// a deadline note too
	// An expired deadline, not time.Nanosecond: a 1 ns timer can fire after a short scan on a coarse clock (Windows).
	for i := 0; i < 2; i++ {
		if d := ctxText(handled(t)(o.handle(context.Background(), p.event("s", "docs/specs/a.md"), env, -time.Second))); !strings.Contains(d, "not checked") {
			t.Fatalf("deadline call %d: %q", i, d)
		}
	}
}

func TestHandleUsedUpBudgetSendsNoNoteAndRecordsNothing(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, ".claude/rules/core-spec.md", "generated")
	put(t, p.root, "docs/specs/a.md", hookRowSpec)
	env := p.env()
	env.Stacks = []string{}
	env.Budget = model.Budget{Unit: "utf16", Max: 10000}
	env.Room = 0 // a cap, and nothing left of it
	d := ctxText(handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md"), env)))
	if strings.Contains(d, "note") {
		t.Fatalf("a used-up budget is not no cap: %q", d)
	}
	env.Room = 10000
	d = ctxText(handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md"), env)))
	if !strings.Contains(d, "docs/specs/a.md: note") {
		t.Fatalf("the note was lost, not waiting: %q", d)
	}
}

func TestHandleUsedUpBudgetSendsNoBundledRules(t *testing.T) {
	o := &Options{}
	p := newHookProject(t)
	put(t, p.root, "docs/specs/a.md", "Screens, actors and data flow: not applicable: a refactor\n")
	env := p.env()
	env.Budget = model.Budget{Unit: "utf16", Max: 10000}
	env.Room = 0
	if d := handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md"), env)); strings.Contains(ctxText(d), "SPEC-01 text.") {
		t.Fatalf("rules sent into a used-up budget: %q", ctxText(d))
	}
	env.Room = 10000
	if d := handled(t)(o.Handle(context.Background(), p.event("s", "docs/specs/a.md"), env)); !strings.Contains(ctxText(d), "SPEC-01 text.") {
		t.Fatalf("rules must be sent on a later call with room: %q", ctxText(d))
	}
}

// handled is the decision of a handler call; a handler error fails the test.
func handled(t *testing.T) func(model.Decision, error) model.Decision {
	t.Helper()
	return func(d model.Decision, err error) model.Decision {
		t.Helper()
		if err != nil {
			t.Fatalf("handler error: %v", err)
		}
		return d
	}
}
