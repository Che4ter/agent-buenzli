package checkrun

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
)

const (
	header = "lint on the lines of this commit:"
	logVar = "BUENZLI_TEST_LOG"
)

// lint is a check of the .x files whose units are the folders that hold them; a folder named "none"
// has none.
func lint(run func(context.Context, Job, Unit) Outcome) Check {
	return Check{
		Hook: "test.lint", LogVariable: logVar, Language: "X", Kind: "X file", Tool: "lint", Header: header, Place: "folder",
		Files: []string{":(glob)**/*.x"}, Budget: 30_000,
		Group: PerFile(func(_, file string) (root, skip string) {
			if dir := filepath.Dir(file); filepath.Base(dir) != "none" {
				return dir, ""
			}
			return "", "no unit"
		}),
		Run: Each(run),
		Plan: func(_ context.Context, u Unit) ([]string, string) {
			return []string{"would run: lint in " + u.Root}, ""
		},
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// repo is a repository with before in its commit and after in its worktree.
func repo(t *testing.T, before, after map[string]string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git(t, root, "init", "-q")
	write(t, root, before)
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "--allow-empty", "-m", "init")
	write(t, root, after)
	return root
}

func event(root, command string) model.Event {
	return model.Event{Kind: model.PreShell, Cwd: root, Root: root, SessionID: "s", Command: command}
}

func commit(t *testing.T, c Check, ev model.Event, env model.HookEnv) string {
	t.Helper()
	d, err := c.Commit()(t.Context(), ev, env)
	if err != nil || len(d.Block) != 0 {
		t.Fatalf("Commit = %+v, %v, want no error and no block", d, err)
	}
	return strings.Join(d.Context, "\n\n")
}

// at is a finding on the one line of a file of u.
func at(u Unit, name string, line int, message string) Finding {
	return Finding{Places: []Place{{File: filepath.Join(u.Root, name), First: line, Last: line}}, Message: message}
}

func TestCommitUnits(t *testing.T) {
	root := repo(t,
		map[string]string{"a/gone.x": "1\n", "a/same.x": "1\n", "b/two.x": "1\n2\n", "none/n.x": "1\n", "notes.txt": "1\n"},
		map[string]string{"a/new.x": "1\n", "b/two.x": "1\n2\n3\n", "none/n.x": "2\n", "notes.txt": "2\n"})
	if err := os.Remove(filepath.Join(root, "a", "gone.x")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("new.x", filepath.Join(root, "a", "link.x")); err != nil {
		t.Skip("cannot make a symbolic link:", err)
	}
	var got []string
	run := func(_ context.Context, _ Job, u Unit) Outcome {
		for _, f := range u.Files {
			rel, err := filepath.Rel(root, f)
			if err != nil || u.Top != root {
				t.Errorf("file %s of %s, %v", f, u.Top, err)
			}
			got = append(got, filepath.ToSlash(rel))
		}
		return Outcome{Checked: true}
	}
	// A second commit in the worktree is not a second check.
	if text := commit(t, lint(run), event(root, "git commit -m a && git -C b commit -m b"), model.HookEnv{}); text != "Not checked by lint (symbolic link): a/link.x" {
		t.Errorf("Commit = %q, want only the link", text)
	}
	want := []string{"a/gone.x", "a/new.x", "b/two.x"}
	if !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

// A finding counts at the first of its places on a changed line; one that touches none is dropped.
func TestCommitKeepsChangedLines(t *testing.T) {
	root := repo(t, map[string]string{"a.x": "1\n2\n3\n"}, map[string]string{"a.x": "1\n2\nnew\n"})
	run := func(_ context.Context, _ Job, u Unit) Outcome {
		file := filepath.Join(u.Root, "a.x")
		return Outcome{Checked: true, Findings: []Finding{
			at(u, "a.x", 1, "old"),
			{Places: []Place{{File: file, First: 1, Last: 1}, {File: file, First: 2, Last: 4}}, Message: "touches"},
			at(u, "other.x", 3, "not a file of the commit"),
			{Message: "no place"},
		}}
	}
	if got, want := commit(t, lint(run), event(root, "git commit"), model.HookEnv{}), header+"\n- a.x:2: touches"; got != want {
		t.Errorf("Commit = %q, want %q", got, want)
	}
}

// Silence never reads as clean: a unit without an answer is told, whatever its check forgot.
func TestCommitWithoutAnAnswer(t *testing.T) {
	root := repo(t, nil, map[string]string{"a/a.x": "1\n", "b/b.x": "1\n"})
	const both = "Not checked by lint (lint gave no answer): a, b"
	empty := lint(func(context.Context, Job, Unit) Outcome { return Outcome{} })
	short := empty
	short.Run = func(context.Context, Job, []Unit) []Outcome { return []Outcome{{Checked: true}} }
	silent := lint(func(context.Context, Job, Unit) Outcome { return Outcome{Silent: "the setup check tells it"} })
	for _, tc := range []struct {
		name  string
		check Check
		want  string
	}{
		{"an empty outcome", empty, both},
		{"fewer outcomes than units", short, "Not checked by lint (lint gave no answer): b"},
		{"told elsewhere", silent, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := commit(t, tc.check, event(root, "git commit"), model.HookEnv{}); got != tc.want {
				t.Errorf("Commit = %q, want %q", got, tc.want)
			}
		})
	}
}

// What was told is not told again, but for what ran out of time.
func TestCommitTellsOnce(t *testing.T) {
	root := repo(t, nil, map[string]string{"a.x": "1\n"})
	run := func(_ context.Context, job Job, u Unit) Outcome {
		return Outcome{
			Findings: []Finding{at(u, "a.x", 1, "bad"), at(u, "a.x", 1, "bad")},
			Gaps:     append(job.Late("slow"), Gap{Key: reported.Key{File: u.Root, Message: "m"}, Head: job.NotChecked("broken"), Text: "part"}),
		}
	}
	env := model.HookEnv{DataDir: t.TempDir()}
	const late = "Not checked by lint (time): slow"
	for i, want := range []string{
		header + "\n- a.x:1: bad\nNot checked by lint (broken): part\n" + late,
		late + "\nlint: 1 finding told before is still open on the lines this commit changes.",
	} {
		if got := commit(t, lint(run), event(root, "git commit"), env); got != want {
			t.Errorf("commit %d = %q, want %q", i+1, got, want)
		}
	}
}

func TestCommitOutOfTime(t *testing.T) {
	root := repo(t, nil, map[string]string{"a.x": "1\n", "b.x": "1\n"})
	c := lint(func(context.Context, Job, Unit) Outcome { return Outcome{Checked: true} })
	c.Clock = func() time.Time { return time.Now().Add(-time.Hour) }
	if got, want := commit(t, c, event(root, "git commit"), model.HookEnv{}), "Not checked by lint (time): the changed X files in the project root"; got != want {
		t.Errorf("Commit(no time) = %q, want %q", got, want)
	}
}

// fakeGit puts a git first on PATH that runs the shell lines script before the real one.
func fakeGit(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake git is a shell script")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\n"+script+"\nexec '"+git+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(filepath.ListSeparator)+os.Getenv("PATH"))
}

// eachBad finds line 1 of every file of a unit.
func eachBad(_ context.Context, _ Job, u Unit) Outcome {
	out := Outcome{Checked: true}
	for _, f := range u.Files {
		out.Findings = append(out.Findings, at(u, filepath.Base(f), 1, "bad"))
	}
	return out
}

// The tool runs before the lines are looked up, and what it found when the time was up is told.
func TestCommitLooksUpAfterTheTool(t *testing.T) {
	root := repo(t, nil, map[string]string{"a/a.x": "1\n", "b/b.x": "1\n"})
	c := lint(func(ctx context.Context, job Job, u Unit) Outcome {
		if filepath.Base(u.Root) == "b" {
			<-ctx.Done()
			return Outcome{Gaps: job.Late(job.Name(u.Root))}
		}
		return eachBad(ctx, job, u)
	})
	c.Budget = 2000 // Git lists the files first and needs some 300 ms for it on a slow Windows machine
	if got, want := commit(t, c, event(root, "git commit"), model.HookEnv{}), header+"\n- a/a.x:1: bad\nNot checked by lint (time): b"; got != want {
		t.Errorf("Commit = %q, want %q", got, want)
	}
}

// A file whose lines cannot be read, or not in time, hides no finding in others, and each is told.
func TestCommitLookupFails(t *testing.T) {
	files := map[string]string{"a.x": "1\n", "b.x": "1\n", "c.x": "1\n"}
	root := repo(t, files, map[string]string{"a.x": "2\n", "b.x": "2\n", "c.x": "2\n"})
	broken := filepath.Join(t.TempDir(), "broken")
	t.Setenv("BROKEN", broken)
	fakeGit(t, `case " $* " in *" -U0 "*"$(cat "$BROKEN")"*) echo boom >&2; exit 128;; esac`)
	env := model.HookEnv{DataDir: t.TempDir()}
	for _, tc := range []struct{ file, want string }{
		{"a.x", header + "\n- b.x:1: bad\n- c.x:1: bad\nNot checked by lint (git failed): a.x"},
		{"b.x", header + "\n- a.x:1: bad\nNot checked by lint (git failed): b.x\nlint: 1 finding told before is still open on the lines this commit changes."},
		{"b.x", "lint: 2 findings told before are still open on the lines this commit changes."},
	} {
		write(t, filepath.Dir(broken), map[string]string{"broken": tc.file})
		if got := commit(t, lint(eachBad), event(root, "git commit"), env); got != tc.want {
			t.Errorf("Commit(git fails on %s) = %q, want %q", tc.file, got, tc.want)
		}
	}
	write(t, filepath.Dir(broken), map[string]string{"broken": "no file"})
	fakeGit(t, `case " $* " in *" -U0 "*a.x*) exec sleep 60;; esac`)
	c := lint(eachBad)
	c.lookup = 2 * time.Second // for the calls that answer, also on a slow machine
	if got, want := commit(t, c, event(root, "git commit"), model.HookEnv{}), header+"\n- b.x:1: bad\n- c.x:1: bad\nNot checked by lint (time): a.x"; got != want {
		t.Errorf("Commit(slow lookup) = %q, want %q", got, want)
	}
}

// A list of files that git cannot give is told for the worktree, also after a folder of it that is
// switched off.
func TestCommitListFails(t *testing.T) {
	root := repo(t, nil, map[string]string{"off/a.x": "1\n", "on/b.x": "1\n"})
	fakeGit(t, `case " $* " in *" --numstat "*) echo boom >&2; exit 128;; esac`)
	env := model.HookEnv{SwitchedOff: func(dir, _ string) bool { return filepath.Base(dir) == "off" }}
	const want = "Not checked by lint (git failed): the changed X files in the project root"
	if got := commit(t, lint(eachBad), event(root, "git -C off commit && git -C on commit"), env); got != want {
		t.Errorf("Commit = %q, want %q", got, want)
	}
	if got := commit(t, lint(eachBad), event(root, "git -C off commit"), env); got != "" {
		t.Errorf("Commit(switched off) = %q, want nothing", got)
	}
}

// The code of a rule is told whole behind a message that is cut.
func TestCommitLongMessage(t *testing.T) {
	root := repo(t, nil, map[string]string{"a.x": "1\n"})
	run := func(_ context.Context, _ Job, u Unit) Outcome {
		f := at(u, "a.x", 1, strings.Repeat("m", 2*maxMessage))
		f.Code = "L1"
		return Outcome{Checked: true, Findings: []Finding{f}}
	}
	if got, want := commit(t, lint(run), event(root, "git commit"), model.HookEnv{}), header+"\n- a.x:1: "+strings.Repeat("m", maxMessage-1)+"… (L1)"; got != want {
		t.Errorf("Commit = %q, want %q", got, want)
	}
}

// A Whole check is told of a unit, whatever lines changed; it groups by itself, and one file may
// belong to several units.
func TestCommitWhole(t *testing.T) {
	root := repo(t, map[string]string{"rules.x": "1\n", "a/keep": "", "b/keep": "", "off/keep": ""}, map[string]string{"rules.x": "2\n"})
	c := lint(func(_ context.Context, job Job, u Unit) Outcome {
		return Outcome{Checked: true, Findings: []Finding{{Key: reported.Key{File: u.Root, Message: "old"}, Text: "old [" + job.Name(u.Root) + "]"}}}
	})
	c.Whole = true
	c.StillOpen = func(n int) string { return fmt.Sprint(n, " open") }
	c.Group = func(_ context.Context, job Job, top string, files []string) (g Groups) {
		for _, dir := range []string{"a", "b", "off"} {
			g.Units = append(g.Units, Unit{Root: filepath.Join(top, dir), Files: files})
		}
		g.Gaps = append(g.Gaps, job.GitFailed(top, "whether more changed"))
		return g
	}
	env := model.HookEnv{DataDir: t.TempDir(), SwitchedOff: func(dir, _ string) bool { return filepath.Base(dir) == "off" }}
	for i, want := range []string{
		header + "\n- old [a]\n- old [b]\nNot checked by lint (git failed): whether more changed",
		"2 open",
	} {
		if got := commit(t, c, event(root, "git commit"), env); got != want {
			t.Errorf("commit %d = %q, want %q", i+1, got, want)
		}
	}
}

func TestCommitSwitchedOff(t *testing.T) {
	root := repo(t, nil, map[string]string{"on/a.x": "1\n", "off/b.x": "1\n"})
	var units []string
	c := lint(func(_ context.Context, _ Job, u Unit) Outcome {
		units = append(units, filepath.Base(u.Root))
		return Outcome{Checked: true}
	})
	env := model.HookEnv{SwitchedOff: func(dir, _ string) bool { return filepath.Base(dir) == "off" }}
	if got := commit(t, c, event(root, "git commit"), env); got != "" || !slices.Equal(units, []string{"on"}) {
		t.Errorf("Commit = %q on %q, want nothing on the folder that is on", got, units)
	}
}

// Explain takes the steps of the run up to the tool, and leaves nothing behind.
func TestExplain(t *testing.T) {
	root := repo(t, map[string]string{"a.x": "1\n"}, map[string]string{"a.x": "1\n2\n", "none/n.x": "1\n"})
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv(logVar, log)
	c := lint(func(context.Context, Job, Unit) Outcome { t.Error("the tool ran"); return Outcome{} })
	report := func(ev model.Event, env model.HookEnv) string {
		env.Explain, env.DataDir = explain.New(), t.TempDir()
		if got := commit(t, c, ev, env); got != "" {
			t.Errorf("Commit(explain) = %q, want nothing", got)
		}
		if left, err := os.ReadDir(env.DataDir); err != nil || len(left) != 0 {
			t.Errorf("explain left %v, %v", left, err)
		}
		return env.Explain.String()
	}
	off := model.HookEnv{SwitchedOff: func(string, string) bool { return true }}
	idle := c
	idle.Plan = func(context.Context, Unit) ([]string, string) { return nil, "no tool" }
	rep := explain.New()
	commit(t, idle, event(root, "git commit"), model.HookEnv{Explain: rep})
	if got := rep.String(); !strings.Contains(got, "decision: skip, no tool") || strings.Contains(got, "decision: report") {
		t.Errorf("explain without a tool:\n%s\nwant only the decision to skip", got)
	}
	for _, tc := range []struct {
		name string
		ev   model.Event
		env  model.HookEnv
		want []string
	}{
		{"a commit", event(root, "git commit"), model.HookEnv{}, []string{"budget: 30s", "git commit in: " + root, "file: a.x, 1 changed line",
			"file: none/n.x: skipped, no unit", "folder: " + root, "would run: lint in " + root, "decision: report the findings"}},
		{"no commit", event(root, "git status"), model.HookEnv{}, []string{"decision: skip, the command runs no git commit"}},
		{"outside Git", event(t.TempDir(), "git commit"), model.HookEnv{}, []string{"decision: skip, not in a Git worktree"}},
		{"switched off", event(root, "git commit"), off, []string{"file: a.x: skipped, `stacks = []`", "in a project that has the hooks on"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := report(tc.ev, tc.env)
			for _, part := range tc.want {
				if !strings.Contains(got, part) {
					t.Errorf("explain lacks %q:\n%s", part, got)
				}
			}
		})
	}
	if _, err := os.Stat(log); err == nil {
		t.Error("explain wrote to the log")
	}
}

// Whatever the room, the message stays in it, what ran out of time comes first, and what did not fit
// is told by the next run.
func TestTellRoom(t *testing.T) {
	unit := reported.Key{File: "/w", Message: "m"}
	base := run{Check: lint(nil), ev: event("/w", "git commit"),
		found: []found{
			{key: reported.Key{File: "/w/a.x", Line: 1, Message: "one ü"}, text: "- a.x:1: one ü"},
			{key: reported.Key{File: "/w/a.x", Line: 2, Message: "two"}, text: "- a.x:2: two"},
		},
		gaps: []Gap{
			{Key: unit, Text: "Check skipped in w: no tool."},
			{Late: true, Text: "Not checked by lint (time): cli, top. Run lint once.", Short: "Not checked by lint (time): 2 files"},
		}}
	b := model.Budget{Unit: model.Bytes, Max: 100000}
	tell := func(dataDir string, room int) string {
		r := base
		r.env = model.HookEnv{DataDir: dataDir, Budget: b, Room: room}
		return strings.Join(r.tell(t.Context()).Context, "\n\n")
	}
	whole := tell("", 100000)
	want := header + "\n- a.x:1: one ü\n- a.x:2: two\nCheck skipped in w: no tool.\nNot checked by lint (time): cli, top. Run lint once."
	if whole != want {
		t.Fatalf("with room = %q, want %q", whole, want)
	}
	for room := range b.Len(whole) + 1 {
		dataDir := t.TempDir()
		first := tell(dataDir, room)
		if b.Len(first) > room {
			t.Fatalf("room %d: %d used by %q", room, b.Len(first), first)
		}
		if room >= 2*len(base.gaps[1].Short)+1 && !strings.Contains(first, "(time)") {
			t.Errorf("room %d: %q lacks the time line", room, first)
		}
		second := tell(dataDir, 100000)
		for _, part := range []string{"one ü", "two", "no tool"} {
			if strings.Contains(first, part) == strings.Contains(second, part) {
				t.Errorf("room %d: %q is not told exactly once:\n%s\n---\n%s", room, part, first, second)
			}
		}
	}
}

// A long list names twelve and counts the rest, which the next run tells.
func TestTellLongLists(t *testing.T) {
	root := repo(t, nil, map[string]string{"a.x": strings.Repeat("1\n", 14)})
	run := func(_ context.Context, job Job, u Unit) (out Outcome) {
		for i := range 14 {
			out.Findings = append(out.Findings, at(u, "a.x", i+1, "m"))
			name := fmt.Sprintf("p%02d", i)
			out.Gaps = append(out.Gaps, Gap{Key: reported.Key{File: u.Root, Message: name}, Head: job.NotChecked("broken"), Text: name})
		}
		return out
	}
	env := model.HookEnv{DataDir: t.TempDir()}
	first := commit(t, lint(run), event(root, "git commit"), env)
	if strings.Count(first, "\n- a.x:") != 12 || !strings.Contains(first, "\n… and 2 more\n") || !strings.HasSuffix(first, "p10, p11, … and 2 more") {
		t.Errorf("first commit = %q, want 12 findings, 12 names and the counts", first)
	}
	second := commit(t, lint(run), event(root, "git commit"), env)
	want := header + "\n- a.x:13: m\n- a.x:14: m\nNot checked by lint (broken): p12, p13\nlint: 12 findings told before are still open on the lines this commit changes."
	if second != want {
		t.Errorf("second commit = %q, want %q", second, want)
	}
}

// The time line gets its long form when the findings leave the room for it.
func TestTellLateTakesWhatIsLeft(t *testing.T) {
	long := "Not checked by lint (time): " + strings.Repeat("n", 270)
	r := run{Check: lint(nil), ev: event("/w", "git commit"),
		env:   model.HookEnv{Budget: model.Budget{Unit: model.Bytes, Max: 10000}, Room: 400},
		found: []found{{key: reported.Key{File: "/w/a.x", Line: 1, Message: "m"}, text: "- a.x:1: m"}},
		gaps:  []Gap{{Late: true, Text: long, Short: "Not checked by lint (time): 1 file"}}}
	if got, want := strings.Join(r.tell(t.Context()).Context, "\n\n"), header+"\n- a.x:1: m\n"+long; got != want {
		t.Errorf("tell = %q, want %q", got, want)
	}
}

// A reason that is told once for all its names names them all, since no later run does.
func TestTellSharedKey(t *testing.T) {
	r := run{Check: lint(nil), ev: event("/w", "git commit"), env: model.HookEnv{DataDir: t.TempDir()}}
	var names []string
	for i := range 20 {
		names = append(names, fmt.Sprintf("d%02d", i))
		r.gaps = append(r.gaps, Gap{Key: reported.Key{File: "/w", Message: "failed"}, Head: "Not checked by lint (it failed)", Text: names[i]})
	}
	if got, want := strings.Join(r.tell(t.Context()).Context, "\n\n"), "Not checked by lint (it failed): "+strings.Join(names, ", "); got != want {
		t.Errorf("tell = %q, want %q", got, want)
	}
}
