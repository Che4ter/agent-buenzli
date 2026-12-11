package dispatch

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
)

// stackDoc: core hook, a hook of each of two stacks. "dispatchtest.a" finds a file named A in the
// start folder, "dispatchtest.b" a file named B.
const stackDoc = `{"stacks": [
  {"name": "a", "detect": "dispatchtest.a", "markers": ["A"]},
  {"name": "b", "detect": "dispatchtest.b", "markers": ["B"]}],
 "hooks": [
  {"name": "c", "call": "t.core", "stack": "core", "events": ["post_edit", "session_start"]},
  {"name": "ha", "call": "t.a", "stack": "a", "events": ["post_edit", "session_start"]},
  {"name": "hb", "call": "t.b", "stack": "b", "events": ["post_edit", "session_start"]}]}`

func detectFile(name string) stacks.Detector {
	return func(_ context.Context, start, _ string) (string, error) {
		if _, err := os.Stat(filepath.Join(start, name)); err == nil {
			return start, nil
		}
		return "", nil
	}
}

func stackSetup(t *testing.T, doc string) (dir string) {
	t.Helper()
	dir, _ = setup(t, doc)
	stacks.Register("dispatchtest.a", detectFile("A"))
	stacks.Register("dispatchtest.b", detectFile("B"))
	Register("t.core", say("core"))
	Register("t.a", say("a"))
	Register("t.b", say("b"))
	return dir
}

func folder(t *testing.T, files ...string) string {
	t.Helper()
	d := t.TempDir()
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(d, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func runStart(t *testing.T, hooks string, ev model.Event) []string {
	t.Helper()
	return Run(context.Background(), ev, Read(hooks), t.TempDir(), model.Budget{}).Context
}

func TestRunWithoutAMarkerRunsCoreOnly(t *testing.T) {
	hooks := stackSetup(t, stackDoc)
	got := runStart(t, hooks, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t)})
	if !reflect.DeepEqual(got, []string{"core"}) {
		t.Errorf("got %v", got)
	}
}

func TestRunPresentStacksRunInFileOrderNotDetectionOrder(t *testing.T) {
	hooks := stackSetup(t, stackDoc)
	got := runStart(t, hooks, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t, "A", "B")})
	if !reflect.DeepEqual(got, []string{"core", "a", "b"}) {
		t.Errorf("got %v", got)
	}
	got = runStart(t, hooks, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t, "B")})
	if !reflect.DeepEqual(got, []string{"core", "b"}) {
		t.Errorf("only b: %v", got)
	}
}

// A session at a monorepo root that edits a file in a stack's folder still runs that stack.
func TestRunEditEventsAlsoDetectFromTheEditedFilesFolder(t *testing.T) {
	hooks := stackSetup(t, stackDoc)
	root, sub := folder(t), folder(t, "A")
	ev := model.Event{Kind: "post_edit", Harness: "claude", Start: root,
		Edits: []model.EditedFile{{Path: filepath.Join(sub, "x.ex"), ByDiff: true}}}
	if got := runStart(t, hooks, ev); !reflect.DeepEqual(got, []string{"core", "a"}) {
		t.Errorf("edit in a's folder: %v", got)
	}
	ev.Kind, ev.Edits = "session_start", nil
	if got := runStart(t, hooks, ev); !reflect.DeepEqual(got, []string{"core"}) {
		t.Errorf("a session start has no edits: %v", got)
	}
}

func TestRunShellEventsDetectFromTheStartOnly(t *testing.T) {
	dir := stackSetup(t, `{"stacks": [{"name": "a", "detect": "dispatchtest.a", "markers": ["A"]}],
	  "hooks": [{"name": "ha", "call": "t.a", "stack": "a", "events": ["post_shell"], "shell": true, "suffixes": [".ex"]}]}`)
	var snapshots int
	seams(t)
	snapshot = func(context.Context, model.Event, model.HookEnv, []string) { snapshots++ }
	changed = func(context.Context, model.Event, model.HookEnv, []string) []string { return []string{"/x/a.ex"} }
	Run(context.Background(), model.Event{Kind: "pre_shell", Harness: "claude", Start: folder(t)}, Read(dir), "", model.Budget{})
	if snapshots != 0 {
		t.Errorf("a stack that is absent takes no snapshot")
	}
	Run(context.Background(), model.Event{Kind: "pre_shell", Harness: "claude", Start: folder(t, "A")}, Read(dir), "", model.Budget{})
	if snapshots != 1 {
		t.Errorf("snapshots %d", snapshots)
	}
	d := Run(context.Background(), model.Event{Kind: "post_shell", Harness: "claude", Start: folder(t)}, Read(dir), "", model.Budget{})
	if len(d.Context) != 0 {
		t.Errorf("absent stack ran: %v", d.Context)
	}
}

func TestEntryWithoutStackCountsAsCoreAndAFileWithoutStacksMeansCoreOnly(t *testing.T) {
	dir, _ := setup(t, `{"hooks": [{"name": "ok", "call": "t.ok", "events": ["post_edit"]}]}`)
	entries := Read(dir).Doc(context.Background()).Entries
	if len(entries) != 1 || entries[0].Stack != "core" {
		t.Fatalf("entries %+v", entries)
	}
	if got := runStart(t, dir, model.Event{Kind: "post_edit", Harness: "claude", Start: folder(t)}); !reflect.DeepEqual(got, []string{"ok"}) {
		t.Errorf("got %v", got)
	}
}

func TestEntryOfAnUndeclaredStackIsRefusedAndLogged(t *testing.T) {
	dir, logPath := setup(t, `{"hooks": [
	  {"name": "ok", "call": "t.ok", "stack": "core", "events": ["post_edit"]},
	  {"name": "ghost", "call": "t.ok", "stack": "nowhere", "events": ["post_edit"]},
	  {"name": "num", "call": "t.ok", "stack": 3, "events": ["post_edit"]}]}`)
	entries := Read(dir).Doc(context.Background()).Entries
	if len(entries) != 1 || entries[0].Name != "ok" {
		t.Fatalf("entries %+v", entries)
	}
	if logged := logText(t, logPath); !strings.Contains(logged, `"name":"ghost"`) || !strings.Contains(logged, `"name":"num"`) {
		t.Errorf("log %s", logged)
	}
}

func TestMalformedStacksAreSkippedAndLogged(t *testing.T) {
	dir, logPath := setup(t, `{"stacks": [
	  {"name": "good", "detect": "t.d", "markers": ["m"]},
	  {"name": "", "markers": ["m"]},
	  {"name": "nomarkers-type", "markers": "m"},
	  {"name": "dup"}, {"name": "dup"}, {"name": "core"}, 7],
	 "hooks": [{"name": "g", "call": "t.ok", "stack": "good", "events": ["post_edit"]}]}`)
	doc := Read(dir).Doc(context.Background())
	if len(doc.Stacks) != 2 || doc.Stacks[0].Name != "good" || doc.Stacks[1].Name != "dup" || !doc.Declared {
		t.Errorf("stacks %+v", doc.Stacks)
	}
	if got := logText(t, logPath); strings.Count(got, `"reason":"bad stack"`) < 4 {
		t.Errorf("log %s", got)
	}
}

func TestStacksOfAnotherTypeMeanNotDeclared(t *testing.T) {
	dir, _ := setup(t, `{"stacks": {}, "hooks": [{"name": "ok", "call": "t.ok", "events": ["post_edit"]}]}`)
	if doc := Read(dir).Doc(context.Background()); doc.Declared || len(doc.Entries) != 1 {
		t.Errorf("doc %+v", doc)
	}
}

// Handlers see which stacks are present; nil when the file declares none (they use their own fallback).
func TestHookEnvCarriesThePresentStacks(t *testing.T) {
	dir := stackSetup(t, stackDoc)
	var seen [][]string
	Register("t.core", func(_ context.Context, _ model.Event, env model.HookEnv) (model.Decision, error) {
		seen = append(seen, env.Stacks)
		return model.Decision{}, nil
	})
	runStart(t, dir, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t, "B")})
	runStart(t, dir, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t)})
	if !reflect.DeepEqual(seen, [][]string{{"b"}, {}}) || seen[1] == nil {
		t.Errorf("seen %#v", seen)
	}
	plain, _ := setup(t, `{"hooks": [{"name": "c", "call": "t.core", "events": ["post_edit"]}]}`)
	seen = nil
	runStart(t, plain, model.Event{Kind: "post_edit", Harness: "claude", Start: folder(t)})
	if len(seen) != 1 || seen[0] != nil {
		t.Errorf("no stacks declared: %#v", seen)
	}
}

func TestGuidanceFirstHoldsAcrossStacks(t *testing.T) {
	dir := stackSetup(t, `{"stacks": [{"name": "a", "detect": "dispatchtest.a", "markers": ["A"]}],
	 "hooks": [
	  {"name": "c", "call": "t.core", "stack": "core", "events": ["session_start"]},
	  {"name": "g", "call": "t.a", "stack": "a", "events": ["session_start"], "guidance": true}]}`)
	got := runStart(t, dir, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t, "A")})
	if !reflect.DeepEqual(got, []string{"a", "core"}) {
		t.Errorf("got %v", got)
	}
}

// An event no entry needs detection for stats nothing: a detector that fails never logs on it.
func TestDetectionRunsOnlyWhenAnEntryNeedsIt(t *testing.T) {
	dir := stackSetup(t, `{"stacks": [{"name": "a", "detect": "dispatchtest.bad", "markers": ["A"]}],
	 "hooks": [
	  {"name": "c", "call": "t.core", "stack": "core", "events": ["session_start", "post_edit"]},
	  {"name": "ha", "call": "t.a", "stack": "a", "events": ["post_edit"]}]}`)
	var calls int
	stacks.Register("dispatchtest.bad", func(context.Context, string, string) (string, error) { calls++; return "", os.ErrPermission })
	runStart(t, dir, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t)})
	if calls != 0 {
		t.Errorf("session_start has no stack entry: %d detector calls", calls)
	}
	runStart(t, dir, model.Event{Kind: "post_edit", Harness: "claude", Start: folder(t)})
	if calls == 0 {
		t.Error("post_edit has a stack entry: the detector must run")
	}
}
