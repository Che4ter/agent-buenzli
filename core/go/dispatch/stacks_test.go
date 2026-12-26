package dispatch

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/gitcmd"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
	"github.com/google/go-cmp/cmp"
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
	return dir
}

// stackOptions are fresh tables of the stack tests: baseHandlers plus t.core, t.a and t.b, and the
// detectors dispatchtest.a and dispatchtest.b.
func stackOptions() Options {
	h := baseHandlers()
	h["t.core"], h["t.a"], h["t.b"] = say("core"), say("a"), say("b")
	return Options{Handlers: h, StackDetectors: map[string]stacks.Detector{
		"dispatchtest.a": detectFile("A"), "dispatchtest.b": detectFile("B")}}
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

func runStart(t *testing.T, o Options, hooks string, ev model.Event) []string {
	t.Helper()
	return o.Run(context.Background(), ev, Read(hooks), t.TempDir(), model.Budget{}).Context
}

func TestRunWithoutAMarkerRunsCoreOnly(t *testing.T) {
	o := stackOptions()
	hooks := stackSetup(t, stackDoc)
	got := runStart(t, o, hooks, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t)})
	if diff := cmp.Diff([]string{"core"}, got); diff != "" {
		t.Errorf("runStart(session_start, no stack folder) mismatch (-want +got):\n%s", diff)
	}
}

func TestRunPresentStacksRunInFileOrderNotDetectionOrder(t *testing.T) {
	o := stackOptions()
	hooks := stackSetup(t, stackDoc)
	got := runStart(t, o, hooks, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t, "A", "B")})
	if diff := cmp.Diff([]string{"core", "a", "b"}, got); diff != "" {
		t.Errorf("runStart(session_start in A and B) mismatch (-want +got):\n%s", diff)
	}
	got = runStart(t, o, hooks, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t, "B")})
	if diff := cmp.Diff([]string{"core", "b"}, got); diff != "" {
		t.Errorf("runStart(session_start in B) mismatch (-want +got):\n%s", diff)
	}
}

// A session at a monorepo root that edits a file in a stack's folder still runs that stack.
func TestRunEditEventsAlsoDetectFromTheEditedFilesFolder(t *testing.T) {
	o := stackOptions()
	hooks := stackSetup(t, stackDoc)
	root, sub := folder(t), folder(t, "A")
	ev := model.Event{Kind: "post_edit", Harness: "claude", Start: root,
		Edits: []model.EditedFile{{Path: filepath.Join(sub, "x.ex"), ByDiff: true}}}
	got := runStart(t, o, hooks, ev)
	if diff := cmp.Diff([]string{"core", "a"}, got); diff != "" {
		t.Errorf("runStart(post_edit in a's folder) mismatch (-want +got):\n%s", diff)
	}
	ev.Kind, ev.Edits = "session_start", nil
	got = runStart(t, o, hooks, ev)
	if diff := cmp.Diff([]string{"core"}, got); diff != "" {
		t.Errorf("runStart(session_start after an edit) mismatch (-want +got):\n%s", diff)
	}
}

func TestRunShellEventsDetectFromTheStartOnly(t *testing.T) {
	o := stackOptions()
	dir := stackSetup(t, `{"stacks": [{"name": "a", "detect": "dispatchtest.a", "markers": ["A"]}],
	  "hooks": [{"name": "ha", "call": "t.a", "stack": "a", "events": ["post_shell"], "shell": true, "suffixes": [".ex"]}]}`)
	var snapshots int
	o.snapshot = func(context.Context, model.Event, model.HookEnv, []string) { snapshots++ }
	o.changed = func(context.Context, model.Event, model.HookEnv, []string) []string { return []string{"/x/a.ex"} }
	o.Run(context.Background(), model.Event{Kind: "pre_shell", Harness: "claude", Start: folder(t)}, Read(dir), "", model.Budget{})
	if snapshots != 0 {
		t.Errorf("a stack that is absent takes no snapshot")
	}
	o.Run(context.Background(), model.Event{Kind: "pre_shell", Harness: "claude", Start: folder(t, "A")}, Read(dir), "", model.Budget{})
	if snapshots != 1 {
		t.Errorf("snapshots %d", snapshots)
	}
	d := o.Run(context.Background(), model.Event{Kind: "post_shell", Harness: "claude", Start: folder(t)}, Read(dir), "", model.Budget{})
	if len(d.Context) != 0 {
		t.Errorf("absent stack ran: %v", d.Context)
	}
}

// A commit in another folder runs the pre_shell hooks of the stacks there; a stack found only that
// way takes no snapshot, since post_shell does not find it.
func TestRunDetectsFromTheFolderOfACommit(t *testing.T) {
	o := stackOptions()
	var tops []string
	inner := o.StackDetectors["dispatchtest.a"]
	o.StackDetectors["dispatchtest.a"] = func(ctx context.Context, start, top string) (string, error) {
		tops = append(tops, top)
		return inner(ctx, start, top)
	}
	var snapshots int
	o.snapshot = func(context.Context, model.Event, model.HookEnv, []string) { snapshots++ }
	hooks := stackSetup(t, `{"stacks": [{"name": "a", "detect": "dispatchtest.a", "markers": ["A"]},
	    {"name": "b", "detect": "dispatchtest.b", "markers": ["B"]}],
	  "hooks": [{"name": "commit", "call": "t.a", "stack": "a", "events": ["pre_shell"]},
	    {"name": "sh", "call": "t.b", "stack": "a", "events": ["post_shell"], "shell": true, "suffixes": [".ex"]},
	    {"name": "other", "call": "t.b", "stack": "b", "events": ["post_shell"], "shell": true, "suffixes": [".ex"]}]}`)
	root := folder(t)
	repo := folder(t, "A", "B")
	inside := filepath.Join(root, "sub")
	if err := os.Mkdir(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inside, "A"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "init", "-q")
	nested := filepath.Join(root, "nested") // a repository of its own below the session's
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "A"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "init", "-q")
	gitIn(t, nested, "init", "-q")
	quoted := "'" + filepath.ToSlash(repo) + "'"
	tests := []struct {
		name, command string
		want          []string
		top           string // the bound of the detector's last call
	}{
		{"cd to another repository", "cd " + quoted + " && git commit -m x", []string{"a"}, repo},
		{"git -C", "git -C " + quoted + " commit -m x", []string{"a"}, repo},
		{"a folder below the root", "cd sub && git commit -m x", []string{"a"}, root},
		{"a repository below the root", "cd nested && git commit -m x", []string{"a"}, nested},
		{"no commit", "cd " + quoted + " && git status", nil, root},
		{"a commit in the working folder", "git commit -m x", nil, root},
		{"a folder that is not there", "cd gone && git commit -m x", nil, root},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tops, snapshots = nil, 0
			ev := model.Event{Kind: "pre_shell", Harness: "claude", Start: root, Cwd: root, Root: root, Command: tc.command}
			if diff := cmp.Diff(tc.want, runStart(t, o, hooks, ev)); diff != "" {
				t.Errorf("Run(%s).Context (-want +got):\n%s", tc.command, diff)
			}
			if snapshots != 0 {
				t.Errorf("Run(%s) took %d snapshots, want none", tc.command, snapshots)
			}
			if got := tops[len(tops)-1]; !project.SameDir(tc.top)(got) {
				t.Errorf("Run(%s) bounds the detector by %q, want %q", tc.command, got, tc.top)
			}
		})
	}
	ev := model.Event{Kind: "pre_shell", Harness: "claude", Start: repo, Cwd: repo, Root: repo, Command: "git commit -m x"}
	if snapshots = 0; len(runStart(t, o, hooks, ev)) != 1 || snapshots != 1 {
		t.Errorf("in the stack's own folder: %d snapshots, want 1", snapshots)
	}
}

// Explain names the folder of a commit only for a stack that was looked for there.
func TestExplainNamesTheFolderOfACommit(t *testing.T) {
	hooks := stackSetup(t, `{"stacks": [{"name": "a", "detect": "dispatchtest.a", "markers": ["A"]},
	    {"name": "b", "detect": "dispatchtest.b", "markers": ["B"]}],
	  "hooks": [{"name": "commit", "call": "t.a", "stack": "a", "events": ["pre_shell"]},
	    {"name": "sh", "call": "t.b", "stack": "b", "events": ["post_shell"], "shell": true, "suffixes": [".ex"]}]}`)
	root, repo := folder(t), folder(t, "B")
	ev := model.Event{Kind: "pre_shell", Harness: "claude", Start: root, Cwd: root, Command: "cd '" + filepath.ToSlash(repo) + "' && git commit"}
	rep := explain.New()
	stackOptions().Explain(t.Context(), ev, Read(hooks), "", model.Budget{}, rep)
	text := rep.String()
	for _, want := range []string{"a: absent (detector dispatchtest.a found nothing from " + root + ", " + repo + ")",
		"b: absent (detector dispatchtest.b found nothing from " + root + ")"} {
		if !strings.Contains(text, want) {
			t.Errorf("explain lacks %q:\n%s", want, text)
		}
	}
}

// gitIn runs git in dir; the test is skipped without git.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestEntryWithoutStackCountsAsCoreAndAFileWithoutStacksMeansCoreOnly(t *testing.T) {
	o := stackOptions()
	dir, _ := setup(t, `{"hooks": [{"name": "ok", "call": "t.ok", "events": ["post_edit"]}]}`)
	entries := Read(dir).Doc(context.Background(), baseHandlers()).Entries
	if len(entries) != 1 || entries[0].Stack != "core" {
		t.Fatalf("entries %+v", entries)
	}
	got := runStart(t, o, dir, model.Event{Kind: "post_edit", Harness: "claude", Start: folder(t)})
	if diff := cmp.Diff([]string{"ok"}, got); diff != "" {
		t.Errorf("runStart(post_edit, no stack folder) mismatch (-want +got):\n%s", diff)
	}
}

func TestEntryOfAnUndeclaredStackIsRefusedAndLogged(t *testing.T) {
	dir, logPath := setup(t, `{"hooks": [
	  {"name": "ok", "call": "t.ok", "stack": "core", "events": ["post_edit"]},
	  {"name": "ghost", "call": "t.ok", "stack": "nowhere", "events": ["post_edit"]},
	  {"name": "num", "call": "t.ok", "stack": 3, "events": ["post_edit"]}]}`)
	entries := Read(dir).Doc(context.Background(), baseHandlers()).Entries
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
	doc := Read(dir).Doc(context.Background(), baseHandlers())
	if len(doc.Stacks) != 2 || doc.Stacks[0].Name != "good" || doc.Stacks[1].Name != "dup" || !doc.Declared {
		t.Errorf("stacks %+v", doc.Stacks)
	}
	if got := logText(t, logPath); strings.Count(got, `"reason":"bad stack"`) < 4 {
		t.Errorf("log %s", got)
	}
}

func TestStacksOfAnotherTypeMeanNotDeclared(t *testing.T) {
	dir, _ := setup(t, `{"stacks": {}, "hooks": [{"name": "ok", "call": "t.ok", "events": ["post_edit"]}]}`)
	if doc := Read(dir).Doc(context.Background(), baseHandlers()); doc.Declared || len(doc.Entries) != 1 {
		t.Errorf("doc %+v", doc)
	}
}

// Handlers see which stacks are present; nil when the file declares none (they use their own fallback).
func TestHookEnvCarriesThePresentStacks(t *testing.T) {
	o := stackOptions()
	dir := stackSetup(t, stackDoc)
	var seen [][]string
	o.Handlers["t.core"] = func(_ context.Context, _ model.Event, env model.HookEnv) (model.Decision, error) {
		seen = append(seen, env.Stacks)
		return model.Decision{}, nil
	}
	runStart(t, o, dir, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t, "B")})
	runStart(t, o, dir, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t)})
	if diff := cmp.Diff([][]string{{"b"}, {}}, seen); diff != "" {
		t.Errorf("Stacks seen by the core hook mismatch (-want +got):\n%s", diff)
	}
	if len(seen) != 2 || seen[1] == nil {
		t.Errorf("Stacks seen by the core hook = %#v, want a non-nil empty list second", seen)
	}
	plain, _ := setup(t, `{"hooks": [{"name": "c", "call": "t.core", "events": ["post_edit"]}]}`)
	seen = nil
	runStart(t, o, plain, model.Event{Kind: "post_edit", Harness: "claude", Start: folder(t)})
	if len(seen) != 1 || seen[0] != nil {
		t.Errorf("no stacks declared: %#v", seen)
	}
}

func TestGuidanceFirstHoldsAcrossStacks(t *testing.T) {
	o := stackOptions()
	dir := stackSetup(t, `{"stacks": [{"name": "a", "detect": "dispatchtest.a", "markers": ["A"]}],
	 "hooks": [
	  {"name": "c", "call": "t.core", "stack": "core", "events": ["session_start"]},
	  {"name": "g", "call": "t.a", "stack": "a", "events": ["session_start"], "guidance": true}]}`)
	got := runStart(t, o, dir, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t, "A")})
	if diff := cmp.Diff([]string{"a", "core"}, got); diff != "" {
		t.Errorf("runStart(session_start in A, with guidance) mismatch (-want +got):\n%s", diff)
	}
}

// An event no entry needs detection for stats nothing: a detector that fails never logs on it.
func TestDetectionRunsOnlyWhenAnEntryNeedsIt(t *testing.T) {
	o := stackOptions()
	dir := stackSetup(t, `{"stacks": [{"name": "a", "detect": "dispatchtest.bad", "markers": ["A"]}],
	 "hooks": [
	  {"name": "c", "call": "t.core", "stack": "core", "events": ["session_start", "post_edit"]},
	  {"name": "ha", "call": "t.a", "stack": "a", "events": ["post_edit"]}]}`)
	var calls int
	o.StackDetectors["dispatchtest.bad"] = func(context.Context, string, string) (string, error) { calls++; return "", os.ErrPermission }
	runStart(t, o, dir, model.Event{Kind: "session_start", Harness: "claude", Start: folder(t)})
	if calls != 0 {
		t.Errorf("session_start has no stack entry: %d detector calls", calls)
	}
	runStart(t, o, dir, model.Event{Kind: "post_edit", Harness: "claude", Start: folder(t)})
	if calls == 0 {
		t.Error("post_edit has a stack entry: the detector must run")
	}
}

// `stacks = []` in the nearest buenzli.toml, beside the stack's own code, is the project's word for
// "not this stack": its hooks stay off, the core hooks run and still learn that the stack is there
// (the setup check offers to list it).
func TestRunNoStacksInConfigSwitchesTheStackHooksOff(t *testing.T) {
	const none, some = "stacks = []\n", "stacks = [\"b\"]\n"
	for name, c := range map[string]struct {
		top, sub string // the buenzli.toml of the Git root and of the folder below, "" = none
		onlySub  bool   // the stack has no code at the Git root
		want     []string
	}{
		"no config":                {"", "", false, []string{"core", "a"}},
		"empty list":               {none, "", false, []string{"core"}},
		"another stack listed":     {some, "", false, []string{"core", "a"}},
		"no stacks key":            {"[docs]\nchoice = \"own\"\n", "", false, []string{"core", "a"}},
		"broken config":            {"stacks = [\n", "", false, []string{"core", "a"}},
		"the nearest config wins":  {none, some, false, []string{"core", "a"}},
		"the nearest is empty":     {some, none, false, []string{"core"}},
		"the nearest has no key":   {none, "[docs]\nchoice = \"own\"\n", false, []string{"core"}},
		"no code at the Git root":  {none, "", true, []string{"core", "a"}},
		"stacks is no list at all": {"stacks = \"\"\n", "", false, []string{"core", "a"}},
	} {
		t.Run(name, func(t *testing.T) {
			o := stackOptions()
			var env model.HookEnv
			o.Handlers["t.core"] = func(_ context.Context, _ model.Event, e model.HookEnv) (model.Decision, error) {
				env = e
				return model.Decision{Context: []string{"core"}}, nil
			}
			top := folder(t)
			sub := filepath.Join(top, "svc")
			if err := os.Mkdir(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			for path, text := range map[string]string{filepath.Join(sub, "A"): "x", filepath.Join(top, "A"): map[bool]string{false: "x"}[c.onlySub], filepath.Join(top, "buenzli.toml"): c.top, filepath.Join(sub, "buenzli.toml"): c.sub} {
				if text == "" {
					continue
				}
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got := runStart(t, o, stackSetup(t, stackDoc), model.Event{Kind: "session_start", Harness: "claude", Start: sub, Root: top})
			if diff := cmp.Diff(c.want, got); diff != "" {
				t.Errorf("runStart mismatch (-want +got):\n%s", diff)
			}
			if env.StackRoots["a"] != sub {
				t.Errorf("StackRoots[a] = %q, want %q", env.StackRoots["a"], sub)
			}
		})
	}
}

// A stack switched off where the session works still runs for a commit in another project.
func TestRunCommitInAnotherProjectOfASwitchedOffStack(t *testing.T) {
	o := stackOptions()
	hooks := stackSetup(t, `{"stacks": [{"name": "a", "detect": "dispatchtest.a", "markers": ["A"]}],
	  "hooks": [{"name": "ha", "call": "t.a", "stack": "a", "events": ["pre_shell"]}]}`)
	o.Handlers["t.a"] = func(_ context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
		if env.OffIn(gitcmd.CommitDirs(ev.Command, ev.Cwd)[0], "") {
			return model.Decision{}, nil
		}
		return model.Decision{Context: []string{"a"}}, nil
	}
	here, other := folder(t, "A"), folder(t, "A")
	if err := os.WriteFile(filepath.Join(here, "buenzli.toml"), []byte("stacks = []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ev := model.Event{Kind: "pre_shell", Harness: "claude", Start: here, Cwd: here, Root: here}
	for command, want := range map[string][]string{"git commit -m x": nil, "cd " + other + " && git commit -m x": {"a"}} {
		ev.Command = command
		if diff := cmp.Diff(want, runStart(t, o, hooks, ev)); diff != "" {
			t.Errorf("%s: mismatch (-want +got):\n%s", command, diff)
		}
	}
}

func TestExplainNamesTheConfigThatSwitchesAStackOff(t *testing.T) {
	o := stackOptions()
	hooks := stackSetup(t, stackDoc)
	dir := folder(t, "A")
	config := filepath.Join(dir, "buenzli.toml")
	if err := os.WriteFile(config, []byte("stacks = []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := explain.New()
	o.Explain(context.Background(), model.Event{Kind: "session_start", Harness: "claude", Start: dir, Root: dir}, Read(hooks), t.TempDir(), model.Budget{}, rep)
	for _, want := range []string{"hooks off: `stacks = []` in " + config, "ha (t.a): `stacks = []` in " + config + " switches the hooks of a off"} {
		if !strings.Contains(rep.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, rep.String())
		}
	}
}

// The switch belongs to a project, not to the session: with several projects below one Git root,
// an edited file, a file a shell command changed and a commit's folder each follow their own.
func TestRunSwitchedOffFollowsTheProjectOfTheFile(t *testing.T) {
	const none, listed = "stacks = []\n", "stacks = [\"a\"]\n"
	top := folder(t)
	gitIn(t, top, "init", "-q")
	for path, text := range map[string]string{"off/A": "", "off/buenzli.toml": none, "off/in/A": "", "off/in/buenzli.toml": listed, "on/A": "", "on/buenzli.toml": listed, "plain/A": ""} {
		path = filepath.Join(top, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	off, on, plain, inner := filepath.Join(top, "off"), filepath.Join(top, "on"), filepath.Join(top, "plain"), filepath.Join(top, "off", "in")
	hooks := stackSetup(t, `{"stacks": [{"name": "a", "detect": "dispatchtest.a", "markers": ["A"]}],
	  "hooks": [{"name": "ha", "call": "t.a", "stack": "a", "events": ["post_edit", "post_shell", "pre_shell"], "shell": true, "suffixes": [".ex"]}]}`)
	for name, c := range map[string]struct {
		start   string
		folders []string // of the edited files, or of the commits
		want    []string // those the hook gets; nil = it does not run
	}{
		"from the off project, files of others": {off, []string{on, plain, inner}, []string{on, plain, inner}},
		"from the on project, a file of off":    {on, []string{off}, nil},
		"both in one call":                      {on, []string{off, on}, []string{on}},
		"from off, its own file":                {off, []string{off}, nil},
	} {
		for _, kind := range []string{"post_edit", "post_shell", "pre_shell"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				o := stackOptions()
				o.snapshot = func(context.Context, model.Event, model.HookEnv, []string) {}
				var got, files []string
				o.Handlers["t.a"] = func(_ context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
					for _, e := range ev.Edits {
						got = append(got, filepath.Dir(e.Path))
					}
					if ev.Kind == model.PreShell {
						on, _ := env.SwitchedOn(files, top)
						for _, f := range on {
							got = append(got, filepath.Dir(f))
						}
					}
					return model.Decision{}, nil
				}
				ev := model.Event{Kind: model.EventKind(kind), Harness: "claude", Start: c.start, Cwd: c.start, Root: top}
				for _, dir := range c.folders {
					files = append(files, filepath.Join(dir, "x.ex"))
					ev.Command += "git -C '" + filepath.ToSlash(dir) + "' commit -m x; "
				}
				if kind == "post_edit" {
					for _, f := range files {
						ev.Edits = append(ev.Edits, model.EditedFile{Path: f, ByDiff: true})
					}
				}
				o.changed = func(context.Context, model.Event, model.HookEnv, []string) []string { return files }
				runStart(t, o, hooks, ev)
				if diff := cmp.Diff(c.want, got); diff != "" {
					t.Errorf("mismatch (-want +got):\n%s", diff)
				}
			})
		}
	}
}
