package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/google/go-cmp/cmp"
)

func say(text string) model.Handler {
	return func(context.Context, model.Event, model.HookEnv) (model.Decision, error) {
		return model.Decision{Context: []string{text}}, nil
	}
}

func setup(t *testing.T, doc string) (dir, logPath string) {
	t.Helper()
	dir = t.TempDir()
	logPath = filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	if err := os.WriteFile(filepath.Join(dir, File), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, logPath
}

// baseHandlers is a fresh handler table of the tests: t.ok answers "ok", t.boom panics, t.fail
// fails with a context the run must drop.
func baseHandlers() map[string]model.Handler {
	return map[string]model.Handler{
		"t.ok":   say("ok"),
		"t.boom": func(context.Context, model.Event, model.HookEnv) (model.Decision, error) { panic("boom") },
		"t.fail": func(context.Context, model.Event, model.HookEnv) (model.Decision, error) {
			return model.Decision{Context: []string{"dropped"}}, errors.New("fail")
		},
	}
}

func logText(t *testing.T, path string) string {
	t.Helper()
	raw, _ := os.ReadFile(path)
	return string(raw)
}

func TestLoadRefusesBadCallsAndKeepsTheRest(t *testing.T) {
	dir, logPath := setup(t, `{"hooks": [
	  {"name": "ok", "call": "t.ok", "events": ["post_edit"]},
	  {"name": "slash", "call": "demo/../say.py:handle", "events": ["post_edit"]},
	  {"name": "upper", "call": "T.ok", "events": ["post_edit"]},
	  {"name": "unknown", "call": "t.nothing", "events": ["post_edit"]},
	  {"name": "noevents", "call": "t.ok", "events": []},
	  {"name": "badsuffix", "call": "t.ok", "events": ["post_edit"], "suffixes": ["ex"]},
	  {"call": "t.ok", "events": ["post_edit"]}]}`)
	entries := Read(dir).Doc(context.Background(), baseHandlers()).Entries
	if len(entries) != 1 || entries[0].Name != "ok" {
		t.Fatalf("entries %+v", entries)
	}
	logged := logText(t, logPath)
	for _, want := range []string{`"name":"slash"`, `"name":"upper"`, `"reason":"unknown handler"`, `"name":"noevents"`, `"name":"badsuffix"`, `"index":6`} {
		if !strings.Contains(logged, want) {
			t.Errorf("log lacks %s:\n%s", want, logged)
		}
	}
}

// TestStacksNotAListIsLoggedAndIgnored: a "stacks" value that is not a list is one log line, the
// document declares no stacks, and the hooks still load.
func TestStacksNotAListIsLoggedAndIgnored(t *testing.T) {
	for _, stacks := range []string{`{}`, `"elixir"`, `null`, `1`, `true`, `1.5`} {
		t.Run(stacks, func(t *testing.T) {
			dir, logPath := setup(t, `{"stacks": `+stacks+`, "hooks": [{"name": "ok", "call": "t.ok", "events": ["post_edit"]}]}`)
			doc := Read(dir).Doc(context.Background(), baseHandlers())
			if doc.Declared || doc.Stacks != nil || len(doc.Entries) != 1 {
				t.Errorf("got Declared %v, stacks %v and %d entries, want false, nil and 1", doc.Declared, doc.Stacks, len(doc.Entries))
			}
			if text := logText(t, logPath); !strings.Contains(text, `"reason":"dispatch.json stacks is not a list"`) {
				t.Errorf("got log %s, want the reason \"dispatch.json stacks is not a list\"", text)
			}
		})
	}
}

// TestUnreadableFileLogsItsKind: a dispatch.json that cannot be read or decoded is logged with the
// error kind, never a Go type name.
func TestUnreadableFileLogsItsKind(t *testing.T) {
	for doc, kind := range map[string]string{
		`not json`:               "decode",
		`{"hooks": []} trailing`: "decode",
		"{\"hooks\": [\xff]}":    "decode",
		`{"hooks": "x"`:          "decode",
	} {
		t.Run(doc, func(t *testing.T) {
			dir, logPath := setup(t, doc)
			Read(dir).Doc(context.Background(), baseHandlers())
			if text := logText(t, logPath); !strings.Contains(text, `"error":"`+kind+`"`) {
				t.Errorf("%q: log %s", doc, text)
			}
		})
	}
	dir, logPath := setup(t, "{}")
	if err := os.Remove(filepath.Join(dir, File)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, File), 0o755); err != nil {
		t.Fatal(err)
	}
	Read(dir).Doc(context.Background(), baseHandlers())
	if text := logText(t, logPath); !strings.Contains(text, `"error":"not_regular"`) {
		t.Errorf("folder: log %s", text)
	}
}

func TestLoadMalformedFiles(t *testing.T) {
	for doc, reason := range map[string]string{
		`not json`:                        "not readable",
		`{"hooks": []} trailing`:          "not readable",
		`[]`:                              "no hooks list",
		`{"hooks": {}}`:                   "no hooks list",
		`{"harness": "vim", "hooks": []}`: "unknown harness",
	} {
		t.Run(doc, func(t *testing.T) {
			dir, logPath := setup(t, doc)
			if got := Read(dir).Doc(context.Background(), baseHandlers()).Entries; got != nil {
				t.Errorf("%s: entries %v", doc, got)
			}
			if !strings.Contains(logText(t, logPath), reason) {
				t.Errorf("%s: log %s", doc, logText(t, logPath))
			}
		})
	}
	t.Setenv("BUENZLI_CREDO_LOG", "")
	if got := Read(t.TempDir()).Doc(context.Background(), baseHandlers()).Entries; got != nil {
		t.Errorf("missing file: %v", got)
	}
}

func TestLoadTreeHarnessLimitsEntries(t *testing.T) {
	dir, _ := setup(t, `{"harness": "claude", "hooks": [
	  {"name": "a", "call": "t.ok", "events": ["post_edit"]},
	  {"name": "b", "call": "t.ok", "events": ["post_edit"], "harnesses": ["codex"]}]}`)
	entries := Read(dir).Doc(context.Background(), baseHandlers()).Entries
	if len(entries) != 2 {
		t.Fatalf("Doc().Entries = %+v, want 2 entries", entries)
	}
	if diff := cmp.Diff([]model.Harness{model.Claude}, entries[0].Harnesses); diff != "" {
		t.Errorf("Doc().Entries[0].Harnesses mismatch (-want +got):\n%s", diff)
	}
	if len(entries[1].Harnesses) != 0 {
		t.Errorf("Doc().Entries[1].Harnesses = %v, want none", entries[1].Harnesses)
	}
}

func TestRunMergesInFileOrderAndRecoversAPanic(t *testing.T) {
	dir, logPath := setup(t, `{"hooks": [
	  {"name": "one", "call": "t.ok", "events": ["post_edit"]},
	  {"name": "boom", "call": "t.boom", "events": ["post_edit"]},
	  {"name": "other", "call": "t.ok", "events": ["session_start"]},
	  {"name": "two", "call": "t.ok", "events": ["post_edit"], "harnesses": ["claude"]}]}`)
	d := Options{Handlers: baseHandlers()}.Run(context.Background(), model.Event{Kind: "post_edit", Harness: "claude"}, Read(dir), "", model.Budget{})
	if diff := cmp.Diff([]string{"ok", "ok"}, d.Context); diff != "" {
		t.Errorf("Run(a failing hook beside a good one).Context mismatch (-want +got):\n%s", diff)
	}
	if logged := logText(t, logPath); !strings.Contains(logged, `"outcome":"error"`) || !strings.Contains(logged, `"name":"boom"`) ||
		!strings.Contains(logged, `"error":"panic"`) {
		t.Errorf("log %s", logged)
	}
}

// TestRunLogsAHandlerErrorLikeAPanic: a handler's error drops its decision and is one log record
// with the handler's name, the event and the error's kind, as a panic is.
func TestRunLogsAHandlerErrorLikeAPanic(t *testing.T) {
	dir, logPath := setup(t, `{"hooks": [
	  {"name": "one", "call": "t.ok", "events": ["post_edit"]},
	  {"name": "failing", "call": "t.fail", "events": ["post_edit"]}]}`)
	d := Options{Handlers: baseHandlers()}.Run(context.Background(), model.Event{Kind: "post_edit", Harness: "claude"}, Read(dir), "", model.Budget{})
	if diff := cmp.Diff([]string{"ok"}, d.Context); diff != "" {
		t.Errorf("Run(a failing hook beside a good one).Context (second case) mismatch (-want +got):\n%s", diff)
	}
	logged := logText(t, logPath)
	for _, want := range []string{`"outcome":"error"`, `"name":"failing"`, `"event":"post_edit"`, `"error":"other"`} {
		if !strings.Contains(logged, want) {
			t.Errorf("log lacks %s: %s", want, logged)
		}
	}
}

func TestRunSessionSourceFilter(t *testing.T) {
	dir, _ := setup(t, `{"hooks": [
	  {"name": "startup", "call": "t.ok", "events": ["session_start"], "sources": ["startup"]}]}`)
	for source, want := range map[string]int{"startup": 1, "resume": 0, "": 1} {
		t.Run(source, func(t *testing.T) {
			d := Options{Handlers: baseHandlers()}.Run(context.Background(), model.Event{Kind: "session_start", Harness: "codex", Source: source}, Read(dir), "", model.Budget{})
			if len(d.Context) != want {
				t.Errorf("source %q: %+v", source, d)
			}
		})
	}
}

// TestRunShellEntryUsesTheShellPackage: the plumbing is package shell, called directly; here
// without Git it logs its own skip and the entry gets no change set.
func TestRunShellEntryUsesTheShellPackage(t *testing.T) {
	dir, logPath := setup(t, `{"hooks": [
	  {"name": "sh", "call": "t.ok", "events": ["pre_shell", "post_shell"], "shell": true, "suffixes": [".ex"]}]}`)
	for _, kind := range []model.EventKind{model.PreShell, model.PostShell} {
		t.Run(string(kind), func(t *testing.T) {
			o := Options{Handlers: baseHandlers()}
			if d := o.Run(context.Background(), model.Event{Kind: kind, Harness: "claude"}, Read(dir), "", model.Budget{}); len(d.Context) != 0 && kind == "post_shell" {
				t.Errorf("%s ran without a change set: %+v", kind, d)
			}
		})
	}
	if !strings.Contains(logText(t, logPath), "shell check without Git worktree") {
		t.Errorf("log %s", logText(t, logPath))
	}
}

func TestRunShellEntryGetsTheChangedFilesOfItsSuffixes(t *testing.T) {
	dir, _ := setup(t, `{"hooks": [
	  {"name": "sh", "call": "t.files", "events": ["pre_shell", "post_shell"], "shell": true, "suffixes": [".ex"]}]}`)
	handlers := baseHandlers()
	handlers["t.files"] = func(_ context.Context, ev model.Event, _ model.HookEnv) (model.Decision, error) {
		var names []string
		for _, e := range ev.Edits {
			names = append(names, e.Path)
		}
		return model.Decision{Context: names}, nil
	}
	o := Options{Handlers: handlers,
		snapshot: func(context.Context, model.Event, model.HookEnv, []string) {},
		changed: func(context.Context, model.Event, model.HookEnv, []string) []string {
			return []string{"/p/a.ex", "/p/b.txt"}
		}}
	d := o.Run(context.Background(), model.Event{Kind: "post_shell", Harness: "claude"}, Read(dir), "", model.Budget{})
	if diff := cmp.Diff([]string{"/p/a.ex"}, d.Context); diff != "" {
		t.Errorf("Run(post_edit).Context mismatch (-want +got):\n%s", diff)
	}
}

func TestShellStateErrorLoggedOtherHooksStillRun(t *testing.T) {
	for _, tc := range []struct {
		kind model.EventKind
		fail func(*Options) // makes the shell step of the kind fail
		want []string
	}{
		{"pre_shell", func(o *Options) {
			o.snapshot = func(context.Context, model.Event, model.HookEnv, []string) { panic(os.ErrPermission) }
		}, []string{"ok", "ok"}},
		{"post_shell", func(o *Options) {
			o.changed = func(context.Context, model.Event, model.HookEnv, []string) []string { panic("disk gone") }
		}, []string{"ok"}},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			dir, logPath := setup(t, `{"hooks": [
			  {"name": "sh", "call": "t.ok", "events": ["pre_shell", "post_shell"], "shell": true, "suffixes": [".ex"]},
			  {"name": "plain", "call": "t.ok", "events": ["pre_shell", "post_shell"]}]}`)
			o := Options{Handlers: baseHandlers(),
				snapshot: func(context.Context, model.Event, model.HookEnv, []string) {},
				changed:  func(context.Context, model.Event, model.HookEnv, []string) []string { return nil }}
			tc.fail(&o)
			d := o.Run(context.Background(), model.Event{Kind: tc.kind, Harness: "claude"}, Read(dir), t.TempDir(), model.Budget{})
			if diff := cmp.Diff(tc.want, d.Context); diff != "" {
				t.Errorf("Run(%s).Context mismatch (-want +got):\n%s", tc.kind, diff)
			}
			if text := logText(t, logPath); !strings.Contains(text, `"reason":"shell snapshot"`) || !strings.Contains(text, `"outcome":"error"`) ||
				!strings.Contains(text, `"error":"panic"`) {
				t.Errorf("%s: log %s", tc.kind, text)
			}
		})
	}
}

func TestRunPassesTheBudgetAndWhatIsLeftOfIt(t *testing.T) {
	dir, _ := setup(t, `{"hooks": [
	  {"name": "a", "call": "t.ok", "events": ["post_edit"]},
	  {"name": "peek", "call": "t.peek", "events": ["post_edit"]}]}`)
	var seen []model.HookEnv
	handlers := baseHandlers()
	handlers["t.peek"] = func(_ context.Context, _ model.Event, env model.HookEnv) (model.Decision, error) {
		seen = append(seen, env)
		return model.Decision{}, nil
	}
	b := model.Budget{Unit: "utf16", Max: 10000}
	Options{Handlers: handlers}.Run(context.Background(), model.Event{Kind: "post_edit", Harness: "claude"}, Read(dir), "", b)
	// "ok" (2) + separator (2) + the note reserve come off Max
	want := 10000 - 2 - 2 - b.NoteReserve()
	if len(seen) != 1 || seen[0].Budget != b || seen[0].Room != want {
		t.Errorf("env %+v, want room %d", seen, want)
	}
	seen = nil
	Options{Handlers: handlers}.Run(context.Background(), model.Event{Kind: "post_edit", Harness: "claude"}, Read(dir), "", model.Budget{})
	if len(seen) != 1 || seen[0].Room != 0 || seen[0].Budget.Max != 0 {
		t.Errorf("no cap: %+v", seen)
	}
}

func TestContextLimits(t *testing.T) {
	dir, _ := setup(t, `{"hooks": [], "context_limits": {"post_edit": 0, "session_start": 1200, "pre_shell": "x", "post_shell": -1, "subagent_start": 1.5}}`)
	got := Read(dir).ContextLimits()
	if len(got) != 2 || got["post_edit"] != 0 || got["session_start"] != 1200 {
		t.Errorf("limits %v", got)
	}
	if _, ok := got["post_edit"]; !ok {
		t.Error("an explicit 0 must be present (= no cap)")
	}
	if l := Read(t.TempDir()).ContextLimits(); len(l) != 0 {
		t.Errorf("missing file: %v", l)
	}
}

// TestReadOnceForLimitsAndEntries: the limits and the entries of an event come from one read of
// dispatch.json; a file removed after Read
// changes neither.
func TestReadOnceForLimitsAndEntries(t *testing.T) {
	dir, _ := setup(t, `{"hooks": [{"name": "a", "call": "t.ok", "events": ["post_edit"]}], "context_limits": {"post_edit": 7}}`)
	loaded := Read(dir)
	if err := os.Remove(filepath.Join(dir, File)); err != nil {
		t.Fatal(err)
	}
	if got := loaded.ContextLimits(); got["post_edit"] != 7 {
		t.Errorf("limits %v", got)
	}
	if got := loaded.Doc(context.Background(), baseHandlers()).Entries; len(got) != 1 || got[0].Name != "a" {
		t.Errorf("entries %v", got)
	}
}

func TestRunPlacesGuidanceEntriesFirstAndKeepsTheOrderOtherwise(t *testing.T) {
	dir, _ := setup(t, `{"hooks": [
	  {"name": "d1", "call": "t.d1", "events": ["session_start"]},
	  {"name": "g1", "call": "t.g1", "events": ["session_start"], "guidance": true},
	  {"name": "d2", "call": "t.d2", "events": ["session_start"]},
	  {"name": "g2", "call": "t.g2", "events": ["session_start"], "guidance": true},
	  {"name": "g3", "call": "t.g3", "events": ["post_edit"], "guidance": true}]}`)
	handlers := baseHandlers()
	for _, name := range []string{"d1", "g1", "d2", "g2", "g3"} {
		handlers["t."+name] = say(name)
	}
	ev := model.Event{Kind: "session_start", Harness: "claude"}
	want := []string{"g1", "g2", "d1", "d2"}
	d := Options{Handlers: handlers}.Run(context.Background(), ev, Read(dir), "", model.Budget{})
	if diff := cmp.Diff(want, d.Context); diff != "" {
		t.Errorf("Run(guidance order).Context mismatch (-want +got):\n%s", diff)
	}
	// the same order on every run, and Room sees the guidance output first
	d = Options{Handlers: handlers}.Run(context.Background(), ev, Read(dir), "", model.Budget{})
	if diff := cmp.Diff(want, d.Context); diff != "" {
		t.Errorf("Run(guidance order, second run).Context mismatch (-want +got):\n%s", diff)
	}
}

func TestGuidanceMustBeABoolean(t *testing.T) {
	dir, _ := setup(t, `{"hooks": [
	  {"name": "a", "call": "t.ok", "events": ["session_start"], "guidance": "yes"},
	  {"name": "b", "call": "t.ok", "events": ["session_start"], "guidance": true}]}`)
	entries := Read(dir).Doc(context.Background(), baseHandlers()).Entries
	if len(entries) != 1 || entries[0].Name != "b" || !entries[0].Guidance {
		t.Errorf("entries %+v", entries)
	}
}

// TestLoadRefusesUnknownEventAndHarnessNames: an entry naming an event or harness that is no
// constant is refused with the same reason as before the names were typed, and an
// event of an unknown kind runs no entry.
func TestLoadRefusesUnknownEventAndHarnessNames(t *testing.T) {
	dir, logPath := setup(t, `{"hooks": [
	  {"name": "ok", "call": "t.ok", "events": ["post_edit"], "harnesses": ["codex", "claude"]},
	  {"name": "badevent", "call": "t.ok", "events": ["post_edit", "nope"]},
	  {"name": "badharness", "call": "t.ok", "events": ["post_edit"], "harnesses": ["claude", "vim"]}]}`)
	entries := Read(dir).Doc(context.Background(), baseHandlers()).Entries
	if len(entries) != 1 || entries[0].Name != "ok" {
		t.Fatalf("Doc().Entries = %+v, want the one entry ok", entries)
	}
	if diff := cmp.Diff([]model.Harness{model.Claude, model.Codex}, entries[0].Harnesses); diff != "" {
		t.Fatalf("Doc().Entries[0].Harnesses mismatch (-want +got):\n%s", diff)
	}
	logged := logText(t, logPath)
	for _, want := range []string{`"name":"badevent"`, `unknown name in post_edit, nope`, `"name":"badharness"`, `unknown name in claude, vim`} {
		if !strings.Contains(logged, want) {
			t.Errorf("log lacks %s:\n%s", want, logged)
		}
	}
	if d := (Options{Handlers: baseHandlers()}).Run(context.Background(), model.Event{Kind: "nope", Harness: model.Claude}, Read(dir), "", model.Budget{}); len(d.Context)+len(d.Block) != 0 {
		t.Errorf("unknown kind ran %+v", d)
	}
}
