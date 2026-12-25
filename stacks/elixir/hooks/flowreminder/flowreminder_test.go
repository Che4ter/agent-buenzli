package flowreminder

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

func git(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func put(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

type proj struct{ root, data string }

// newProj is a Git repository on branch main with one commit and a Mix project.
func newProj(t *testing.T) proj {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUENZLI_CREDO_LOG", filepath.Join(base, "hook.log"))
	root := filepath.Join(base, "demo_app")
	put(t, root, "mix.exs", "defmodule DemoApp.MixProject do\nend\n")
	put(t, root, "lib/demo_app_web/live/desk_live.ex", "defmodule DemoAppWeb.DeskLive do\nend\n")
	git(t, root, "init", "-q", "-b", "main")
	git(t, root, "add", ".")
	git(t, root, "commit", "-q", "-m", "init")
	git(t, root, "checkout", "-q", "-b", "feature")
	return proj{root, filepath.Join(base, "data")}
}

func (p proj) event(session string, rels ...string) model.Event {
	ev := model.Event{Kind: "post_edit", Harness: "claude", Cwd: p.root, Start: p.root, Root: p.root, SessionID: session}
	for _, rel := range rels {
		ev.Edits = append(ev.Edits, model.EditedFile{Path: filepath.Join(p.root, filepath.FromSlash(rel))})
	}
	return ev
}

func (p proj) env() model.HookEnv {
	return model.HookEnv{DataDir: p.data, Stacks: []string{"elixir"}, StackRoots: map[string]string{"elixir": p.root}}
}

func (p proj) twoLiveViews(t *testing.T) {
	t.Helper()
	put(t, p.root, "lib/demo_app_web/live/desk_live.ex", "defmodule DemoAppWeb.DeskLive do\n  # changed\nend\n")
	put(t, p.root, "lib/demo_app_web/live/guest/shelf_live.ex", "defmodule DemoAppWeb.Guest.ShelfLive do\nend\n")
}

func text(d model.Decision) string { return strings.Join(d.Context, "\n\n") }

func TestTwoLiveViewsNoSpec(t *testing.T) {
	p := newProj(t)
	p.twoLiveViews(t)
	d := handled(t)(Handle(context.Background(), p.event("s", "lib/demo_app_web/live/guest/shelf_live.ex"), p.env()))
	got := text(d)
	for _, want := range []string{"Flow | Screen | Actor | Reads from | Updated by", "SPEC-01", "desk_live.ex", "shelf_live.ex"} {
		if !strings.Contains(got, want) {
			t.Errorf("reminder lacks %q:\n%s", want, got)
		}
	}
	if len(d.Context) != 1 || len(d.Block) != 0 {
		t.Fatalf("want exactly one context, no block: %v", d)
	}
}

func TestTwoLiveViewsCommittedOnBranch(t *testing.T) {
	p := newProj(t)
	p.twoLiveViews(t)
	git(t, p.root, "add", ".")
	git(t, p.root, "commit", "-q", "-m", "two screens")
	if got := text(handled(t)(Handle(context.Background(), p.event("s", "lib/demo_app_web/live/guest/shelf_live.ex"), p.env()))); !strings.Contains(got, "SPEC-01") {
		t.Fatalf("a committed branch change must count: %q", got)
	}
}

func TestSpecInBranchSilent(t *testing.T) {
	p := newProj(t)
	p.twoLiveViews(t)
	put(t, p.root, "docs/superpowers/specs/2026-01-01-lending-design.md", "# Lending\n")
	if d := handled(t)(Handle(context.Background(), p.event("s", "lib/demo_app_web/live/guest/shelf_live.ex"), p.env())); len(d.Context) != 0 {
		t.Fatalf("a spec in the branch silences it: %v", d)
	}
}

func TestOneLiveViewSilent(t *testing.T) {
	p := newProj(t)
	put(t, p.root, "lib/demo_app_web/live/desk_live.ex", "defmodule DemoAppWeb.DeskLive do\n  # changed\nend\n")
	put(t, p.root, "lib/demo_app/lending.ex", "defmodule DemoApp.Lending do\nend\n")
	if d := handled(t)(Handle(context.Background(), p.event("s", "lib/demo_app_web/live/desk_live.ex"), p.env())); len(d.Context) != 0 {
		t.Fatalf("one LiveView stays silent: %v", d)
	}
}

func TestNonLiveViewEditSilent(t *testing.T) {
	p := newProj(t)
	p.twoLiveViews(t)
	put(t, p.root, "lib/demo_app/lending.ex", "defmodule DemoApp.Lending do\nend\n")
	if d := handled(t)(Handle(context.Background(), p.event("s", "lib/demo_app/lending.ex"), p.env())); len(d.Context) != 0 {
		t.Fatalf("an edit outside lib/*_web/live stays silent: %v", d)
	}
}

func TestOncePerSession(t *testing.T) {
	p := newProj(t)
	p.twoLiveViews(t)
	ev := p.event("s", "lib/demo_app_web/live/guest/shelf_live.ex")
	if d := handled(t)(Handle(context.Background(), ev, p.env())); len(d.Context) != 1 {
		t.Fatalf("first call: %v", d)
	}
	if d := handled(t)(Handle(context.Background(), ev, p.env())); len(d.Context) != 0 {
		t.Fatalf("the repeat is a no-op: %v", d)
	}
	if d := handled(t)(Handle(context.Background(), p.event("other", "lib/demo_app_web/live/guest/shelf_live.ex"), p.env())); len(d.Context) != 1 {
		t.Fatalf("a new session gets it again: %v", d)
	}
}

func TestNoGitSilent(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", base)
	t.Setenv("BUENZLI_CREDO_LOG", filepath.Join(base, "hook.log"))
	p := proj{filepath.Join(base, "demo_app"), filepath.Join(base, "data")}
	put(t, p.root, "mix.exs", "x")
	p.twoLiveViews(t)
	if d := handled(t)(Handle(context.Background(), p.event("s", "lib/demo_app_web/live/guest/shelf_live.ex"), p.env())); len(d.Context) != 0 || len(d.Block) != 0 {
		t.Fatalf("no Git is silent: %v", d)
	}
}

func TestNoBaseBranchFallsBackToWorkingTree(t *testing.T) {
	p := newProj(t)
	git(t, p.root, "branch", "-q", "-m", "trunk")
	p.twoLiveViews(t)
	if got := text(handled(t)(Handle(context.Background(), p.event("s", "lib/demo_app_web/live/guest/shelf_live.ex"), p.env()))); !strings.Contains(got, "SPEC-01") {
		t.Fatalf("working tree against HEAD: %q", got)
	}
}

func TestBudgetRoomRecordsOnlyWhatIsSent(t *testing.T) {
	p := newProj(t)
	p.twoLiveViews(t)
	env := p.env()
	env.Budget = model.Budget{Max: 10, Unit: "utf16"}
	env.Room = 10
	ev := p.event("s", "lib/demo_app_web/live/guest/shelf_live.ex")
	if d := handled(t)(Handle(context.Background(), ev, env)); len(d.Context) != 0 {
		t.Fatalf("too long for the room: %v", d)
	}
	if d := handled(t)(Handle(context.Background(), ev, p.env())); len(d.Context) != 1 {
		t.Fatalf("not recorded, so sent when there is room: %v", d)
	}
}

func TestUsedUpBudgetSendsNothingAndRecordsNothing(t *testing.T) {
	p := newProj(t)
	p.twoLiveViews(t)
	env := p.env()
	env.Budget = model.Budget{Max: 10000, Unit: "utf16"}
	env.Room = 0
	ev := p.event("s", "lib/demo_app_web/live/guest/shelf_live.ex")
	if d := handled(t)(Handle(context.Background(), ev, env)); len(d.Context) != 0 {
		t.Fatalf("a used-up budget is not no cap: %v", d)
	}
	if d := handled(t)(Handle(context.Background(), ev, p.env())); len(d.Context) != 1 {
		t.Fatalf("not recorded, so sent when there is room: %v", d)
	}
}

// newLayout is a Git repository on branch feature (off main) holding the given committed files;
// the Mix root is mixRel below the repository root.
func newLayout(t *testing.T, mixRel string, committed ...string) (top string, p proj) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUENZLI_CREDO_LOG", filepath.Join(base, "hook.log"))
	top = filepath.Join(base, "repo")
	for _, rel := range committed {
		put(t, top, rel, "x\n")
	}
	git(t, top, "init", "-q", "-b", "main")
	git(t, top, "add", ".")
	git(t, top, "commit", "-q", "-m", "init")
	git(t, top, "checkout", "-q", "-b", "feature")
	return top, proj{filepath.Join(top, filepath.FromSlash(mixRel)), filepath.Join(base, "data")}
}

func TestSpecAtGitRootWithAppInSubfolderSilent(t *testing.T) {
	top, p := newLayout(t, "backend", "backend/mix.exs", "README.md")
	put(t, top, "backend/lib/demo_app_web/live/a_live.ex", "a\n")
	put(t, top, "backend/lib/demo_app_web/live/b_live.ex", "b\n")
	put(t, top, "docs/superpowers/specs/2026-01-01-lending-design.md", "# Lending\n")
	if d := handled(t)(Handle(context.Background(), p.event("s", "lib/demo_app_web/live/b_live.ex"), p.env())); len(d.Context) != 0 {
		t.Fatalf("a spec at the Git root counts for an app below it: %v", d)
	}
}

func TestAppInSubfolderReminds(t *testing.T) {
	top, p := newLayout(t, "backend", "backend/mix.exs", "README.md")
	put(t, top, "backend/lib/demo_app_web/live/a_live.ex", "a\n")
	put(t, top, "backend/lib/demo_app_web/live/b_live.ex", "b\n")
	put(t, top, "other_app/lib/other_web/live/c_live.ex", "c\n")
	got := text(handled(t)(Handle(context.Background(), p.event("s", "lib/demo_app_web/live/b_live.ex"), p.env())))
	if !strings.Contains(got, "a_live.ex") || strings.Contains(got, "c_live.ex") {
		t.Fatalf("only this app's LiveViews count: %q", got)
	}
}

func TestUmbrellaAppsCount(t *testing.T) {
	top, p := newLayout(t, ".", "mix.exs")
	put(t, top, "apps/x_web/lib/x_web/live/a_live.ex", "a\n")
	put(t, top, "apps/y_web/lib/y_web/live/sub/b_live.ex", "b\n")
	got := text(handled(t)(Handle(context.Background(), p.event("s", "apps/x_web/lib/x_web/live/a_live.ex"), p.env())))
	if !strings.Contains(got, "SPEC-01") || !strings.Contains(got, "apps/x_web/lib/x_web/live/a_live.ex") {
		t.Fatalf("umbrella LiveViews must remind: %q", got)
	}
}

func TestExpiredContextSilentAndLogged(t *testing.T) {
	p := newProj(t)
	p.twoLiveViews(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if d := handled(t)(Handle(ctx, p.event("s", "lib/demo_app_web/live/guest/shelf_live.ex"), p.env())); len(d.Context) != 0 {
		t.Fatalf("an expired context is silent: %v", d)
	}
	logged, _ := os.ReadFile(os.Getenv("BUENZLI_CREDO_LOG"))
	if !strings.Contains(string(logged), `"skipped"`) || !strings.Contains(string(logged), `"error":"timeout"`) {
		t.Fatalf("one skip line expected, got %q", logged)
	}
	env := p.env()
	env.Explain = explain.New()
	handled(t)(Handle(ctx, p.event("s", "lib/demo_app_web/live/guest/shelf_live.ex"), env))
	if rep := env.Explain.String(); !strings.Contains(rep, "decision: nothing (the branch changes cannot be read: timeout)") {
		t.Errorf("explain:\n%s", rep)
	}
}

func TestGitBudgetBoundsTheWholePhase(t *testing.T) {
	p := newProj(t)
	p.twoLiveViews(t)
	// An expired deadline, not time.Nanosecond: a 1 ns timer can fire after a short scan on a coarse clock (Windows).
	if d := handled(t)(handle(context.Background(), p.event("s", "lib/demo_app_web/live/guest/shelf_live.ex"), p.env(), -time.Second)); len(d.Context) != 0 {
		t.Fatalf("an exhausted git budget is silent: %v", d)
	}
}

func TestSentReminderCostsNoGitCall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh fake git")
	}
	p := newProj(t)
	p.twoLiveViews(t)
	ev := p.event("s", "lib/demo_app_web/live/guest/shelf_live.ex")
	if d := handled(t)(Handle(context.Background(), ev, p.env())); len(d.Context) != 1 {
		t.Fatalf("first call: %v", d)
	}
	bin := t.TempDir()
	marker := filepath.Join(bin, "git-ran")
	put(t, bin, "git", "#!/bin/sh\ntouch '"+marker+"'\nexit 1\n")
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if d := handled(t)(Handle(context.Background(), ev, p.env())); len(d.Context) != 0 {
		t.Fatalf("repeat: %v", d)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("git ran although the reminder was already sent this session")
	}
}

func TestDeletedLiveViewsDoNotCount(t *testing.T) {
	p := newProj(t)
	git(t, p.root, "checkout", "-q", "main")
	put(t, p.root, "lib/demo_app_web/live/old_live.ex", "old\n")
	git(t, p.root, "add", ".")
	git(t, p.root, "commit", "-q", "-m", "second screen")
	git(t, p.root, "checkout", "-q", "feature")
	git(t, p.root, "merge", "-q", "main")
	if err := os.Remove(filepath.Join(p.root, "lib/demo_app_web/live/old_live.ex")); err != nil {
		t.Fatal(err)
	}
	put(t, p.root, "lib/demo_app_web/live/new_live.ex", "new\n")
	if d := handled(t)(Handle(context.Background(), p.event("s", "lib/demo_app_web/live/new_live.ex"), p.env())); len(d.Context) != 0 {
		t.Fatalf("a deleted LiveView is not a changed screen: %v", d)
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

// A file with a new time and the same content did not change in the branch.
func TestChangedFilesSkipsTouchedFile(t *testing.T) {
	for name, base := range map[string]string{"against the merge base": "main", "against HEAD": "trunk"} {
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for rel, text := range map[string]string{"touched.ex": "a\n", "edited.ex": "a\n", "old.ex": "a\nb\nc\n", "mode.ex": "a\n", "gone.ex": "a\n"} {
				put(t, root, rel, text)
			}
			git(t, root, "init", "-q", "-b", base)
			git(t, root, "add", ".")
			git(t, root, "commit", "-q", "-m", "init")
			put(t, root, "edited.ex", "b\n")
			put(t, root, "empty.ex", "")
			git(t, root, "add", "empty.ex")
			git(t, root, "mv", "old.ex", "new.ex")
			git(t, root, "rm", "-q", "gone.ex")
			git(t, root, "update-index", "--chmod=+x", "mode.ex")
			if err := os.Chmod(filepath.Join(root, "mode.ex"), 0o755); err != nil {
				t.Fatal(err)
			}
			past := time.Now().Add(-time.Hour) // TIME-01: a file time, so that the index holds another one
			if err := os.Chtimes(filepath.Join(root, "touched.ex"), past, past); err != nil {
				t.Fatal(err)
			}
			got, err := changedFiles(t.Context(), root)
			want := []string{"edited.ex", "empty.ex", "mode.ex", "new.ex"}
			if diff := cmp.Diff(want, got); err != nil || diff != "" {
				t.Errorf("changedFiles() error = %v, mismatch (-want +got):\n%s", err, diff)
			}
		})
	}
}

func symlink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skip("no symlinks here:", err)
	}
}

func TestEditThroughALink(t *testing.T) {
	p := newProj(t)
	p.twoLiveViews(t)
	link := filepath.Join(t.TempDir(), "link")
	symlink(t, p.root, link)
	ev := p.event("s")
	ev.Edits = []model.EditedFile{{Path: filepath.Join(link, "lib", "demo_app_web", "live", "desk_live.ex")}}
	if got := text(handled(t)(Handle(t.Context(), ev, p.env()))); !strings.Contains(got, "SPEC-01") {
		t.Errorf("Handle(edit through a link) = %q, want the reminder", got)
	}
}

func TestMixRootBelowToplevelThroughALink(t *testing.T) {
	p := newProj(t)
	sub := filepath.Join(p.root, "backend")
	put(t, sub, "mix.exs", "defmodule Backend.MixProject do\nend\n")
	put(t, sub, "lib/demo_app_web/live/a_live.ex", "defmodule DemoAppWeb.ALive do\nend\n")
	put(t, sub, "lib/demo_app_web/live/b_live.ex", "defmodule DemoAppWeb.BLive do\nend\n")
	dir := t.TempDir()
	toTop, toSub := filepath.Join(dir, "top"), filepath.Join(dir, "sub")
	symlink(t, p.root, toTop)
	symlink(t, sub, toSub)
	for _, c := range []struct{ name, root string }{
		{"through a link to the repository", filepath.Join(toTop, "backend")},
		{"a link to the subfolder", toSub},
	} {
		t.Run(c.name, func(t *testing.T) {
			ev := p.event(c.name)
			ev.Edits = []model.EditedFile{{Path: filepath.Join(c.root, "lib", "demo_app_web", "live", "a_live.ex")}}
			env := p.env()
			env.StackRoots = map[string]string{"elixir": c.root}
			if got := text(handled(t)(Handle(t.Context(), ev, env))); !strings.Contains(got, "backend/lib/demo_app_web/live/b_live.ex") {
				t.Errorf("Handle(root %s) = %q, want the reminder", c.root, got)
			}
		})
	}
}

// The LiveViews are committed, so only the merge base with the base branch shows them.
func TestEveryMergeBaseBranchIsRead(t *testing.T) {
	for _, tc := range []struct {
		name, base string
		originHead bool
		want       bool
	}{
		{name: "origin/HEAD", base: "trunk", originHead: true, want: true},
		{name: "main", base: "main", want: true},
		{name: "master", base: "master", want: true},
		{name: "no known base", base: "trunk", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProj(t)
			if tc.base != "main" {
				git(t, p.root, "branch", "-q", "-m", "main", tc.base)
			}
			if tc.originHead {
				git(t, p.root, "update-ref", "refs/remotes/origin/"+tc.base, tc.base)
				git(t, p.root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+tc.base)
			}
			p.twoLiveViews(t)
			git(t, p.root, "add", ".")
			git(t, p.root, "commit", "-q", "-m", "two screens")
			d := handled(t)(Handle(t.Context(), p.event("s", "lib/demo_app_web/live/desk_live.ex"), p.env()))
			if got := len(d.Context) == 1; got != tc.want {
				t.Errorf("Handle(base %s) context = %q, want a reminder %v", tc.base, d.Context, tc.want)
			}
		})
	}
}
