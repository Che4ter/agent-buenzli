package checkrun

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
)

// edited is the event of a tool call that changed the files of root; a text after "=" is what the edit
// wrote, without one the file is compared with HEAD.
func edited(root string, files ...string) model.Event {
	ev := model.Event{Kind: model.PostEdit, Cwd: root, Root: root, SessionID: "s"}
	for _, f := range files {
		name, text, wrote := strings.Cut(f, "=")
		e := model.EditedFile{Path: filepath.Join(root, filepath.FromSlash(name)), ByDiff: !wrote}
		if wrote {
			e.NewTexts = []string{text}
		}
		ev.Edits = append(ev.Edits, e)
	}
	return ev
}

// onEdits is a check of .x files with a lock in dir; dir "" = none.
func onEdits(dir string, run func(context.Context, Job, Unit) Outcome) Check {
	c := lint(run)
	c.Suffixes = []string{".x"}
	if dir != "" {
		c.Lock = func(_, root string) (string, string) {
			return filepath.Join(dir, filepath.Base(root)+".lock"), filepath.Join(dir, filepath.Base(root)+".queue")
		}
	}
	return c
}

func edit(t *testing.T, c Check, ev model.Event, env model.HookEnv) model.Decision {
	t.Helper()
	d, err := c.Edits()(t.Context(), ev, env)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func wantDecision(t *testing.T, what string, got, want model.Decision) {
	t.Helper()
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Edits(%s) (-want +got):\n%s", what, diff)
	}
}

func context1(lines ...string) model.Decision {
	return model.Decision{Context: []string{strings.Join(lines, "\n")}}
}

// eachLine finds every line of every file of a unit that says bad.
func eachLine(_ context.Context, _ Job, u Unit) Outcome {
	out := Outcome{Checked: true}
	for _, f := range u.Files {
		out.Scopes = append(out.Scopes, Scope{Path: f, Answered: true, Log: map[string]any{"file": filepath.Base(f)}})
		text, _ := os.ReadFile(f)
		for i, line := range strings.Split(string(text), "\n") {
			if strings.HasPrefix(line, "bad") {
				finding := at(u, "", i+1, line)
				finding.Places[0].File, finding.Scope = f, f
				out.Findings = append(out.Findings, finding)
			}
		}
	}
	return out
}

// A finding counts on the lines that the edit wrote and that differ from HEAD: a new text repeats lines
// around the edit and may stand elsewhere too. A file without such a line starts no tool.
func TestEditsLines(t *testing.T) {
	root := repo(t, map[string]string{"a.x": "bad 1\nx\nbad 3\nx\n"}, map[string]string{"a.x": "bad 1\nbad 2\nbad 3\nbad 4\n", "new.x": "bad\nbad\n"})
	for _, tc := range []struct {
		name, edit string
		since      bool
		want       []string
	}{
		{"with the lines around it", "a.x=bad 1\nbad 2\nbad 3", false, []string{"- a.x:2: bad 2"}},
		{"by the diff", "a.x", false, []string{"- a.x:2: bad 2", "- a.x:4: bad 4"}},
		{"by the diff for a tool that judges more than the lines", "a.x=bad 2", true, []string{"- a.x:2: bad 2", "- a.x:4: bad 4"}},
		{"reformatted after the edit", "a.x=bad  2", false, []string{"- a.x:2: bad 2", "- a.x:4: bad 4"}},
		{"nothing new", "a.x=bad 1", false, nil},
		{"a new file", "new.x=bad\n", false, []string{"- new.x:1: bad", "- new.x:2: bad"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ran := false
			c := onEdits("", func(ctx context.Context, job Job, u Unit) Outcome { ran = true; return eachLine(ctx, job, u) })
			c.SinceHead = tc.since
			want := model.Decision{}
			if tc.want != nil {
				want = context1(append([]string{header}, tc.want...)...)
			}
			wantDecision(t, tc.edit, edit(t, c, edited(root, tc.edit), model.HookEnv{}), want)
			if ran != (tc.want != nil) {
				t.Errorf("the tool ran: %t", ran)
			}
		})
	}
}

// Two edits of a file are one check over the lines of both, by the diff when one of them needs it.
func TestEditsTwiceInOneFile(t *testing.T) {
	root := repo(t, map[string]string{"a.x": "x\nx\nx\n"}, map[string]string{"a.x": "bad 1\nbad 2\nbad 3\n"})
	for _, tc := range []struct {
		files []string
		want  model.Decision
	}{
		{[]string{"a.x=bad 1", "a.x=bad 3"}, context1(header, "- a.x:1: bad 1", "- a.x:3: bad 3")},
		{[]string{"a.x=bad 1", "a.x"}, context1(header, "- a.x:1: bad 1", "- a.x:2: bad 2", "- a.x:3: bad 3")},
	} {
		wantDecision(t, strings.Join(tc.files, ", "), edit(t, onEdits("", eachLine), edited(root, tc.files...), model.HookEnv{}), tc.want)
	}
}

func TestEditsNotAFileToCheck(t *testing.T) {
	root := repo(t, nil, map[string]string{"p/a.x": "bad\n", "a.y": "bad\n", "other/a.x": "bad\n"})
	ev := edited(filepath.Join(root, "p"), "../a.y", "../other/a.x", "gone.x")
	for i := range ev.Edits {
		ev.Edits[i].Path = filepath.Clean(ev.Edits[i].Path)
	}
	wantDecision(t, "no file to check", edit(t, onEdits("", eachLine), ev, model.HookEnv{}), model.Decision{})
	rep := explain.New()
	edit(t, onEdits("", eachLine), ev, model.HookEnv{Explain: rep})
	for _, want := range []string{"skipped, not a X file", "skipped, outside the project root", "skipped, not there"} {
		if !strings.Contains(rep.String(), want) {
			t.Errorf("explain = %s\nwant %q in it", rep.String(), want)
		}
	}
}

// A file that git cannot compare, or that cannot be read, is told once and does not hide the others.
func TestEditsLookupFails(t *testing.T) {
	root := repo(t, map[string]string{"a.x": "1\n", "b.x": "1\n"}, map[string]string{"a.x": "bad\n", "b.x": "bad\n", "c.x": "\xff\n"})
	fakeGit(t, `case " $* " in *" -U0 "*a.x*) echo boom >&2; exit 128;; esac`)
	env := model.HookEnv{DataDir: t.TempDir()}
	ev := edited(root, "a.x", "b.x", "c.x=x")
	wantDecision(t, "first", edit(t, onEdits("", eachLine), ev, env), context1(header, "- b.x:1: bad",
		"Not checked by lint (git failed): a.x", "Not checked by lint (the file cannot be read): c.x"))
	wantDecision(t, "again", edit(t, onEdits("", eachLine), ev, env), model.Decision{}) // nothing repeats after an edit
	wantDecision(t, "with the text", edit(t, onEdits("", eachLine), edited(root, "a.x=bad"), env), context1(header, "- a.x:1: bad"))
}

// A finding that blocks stands first, makes the message one, and is told without room too.
func TestEditsBlock(t *testing.T) {
	root := repo(t, nil, map[string]string{"a.x": "bad 1\nbad 2\n"})
	c := onEdits("", func(ctx context.Context, job Job, u Unit) Outcome {
		out := eachLine(ctx, job, u)
		out.Findings[1].Block = true
		return out
	})
	c.BlockHeader = "repair first:"
	wantDecision(t, "blocking", edit(t, c, edited(root, "a.x"), model.HookEnv{}), model.Decision{Block: []string{"repair first:\n- a.x:2: bad 2\n" + header + "\n- a.x:1: bad 1"}})
	env := model.HookEnv{Budget: model.Budget{Unit: model.Bytes, Max: 1000}, Room: 5}
	wantDecision(t, "blocking without room", edit(t, c, edited(root, "a.x"), env), model.Decision{Block: []string{"repair first:\n- a.x:2: bad 2\n… and 1 more"}})
}

// queued is what waits in the queue at path, without the folder root.
func queued(t *testing.T, root, path string) (files []string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		path, _ := owned(strings.TrimSpace(line))
		rel, err := filepath.Rel(root, path)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, filepath.ToSlash(rel))
	}
	return files
}

// Files that find the lock busy wait for the next run, which checks them by the diff, also where it
// edited the same file. A file of another unit or of another kind in the queue is dropped.
func TestEditsQueue(t *testing.T) {
	root := repo(t, map[string]string{"p/a.x": "x\nx\n"}, map[string]string{"p/a.x": "bad 1\nbad 2\n", "p/b.x": "bad\n", "p/c.x": "bad\n", "q/d.x": "bad\n", "p/e.y": "bad\n"})
	dir := t.TempDir()
	lock, queue := filepath.Join(dir, "p.lock"), filepath.Join(dir, "p.queue")
	c := onEdits(dir, eachLine)
	c.LockWait = time.Millisecond
	release, got, err := projlock.Acquire(t.Context(), lock)
	if err != nil || !got {
		t.Fatalf("Acquire = %t, %v", got, err)
	}
	wantDecision(t, "busy", edit(t, c, edited(root, "p/a.x", "p/b.x"), model.HookEnv{}),
		context1("Not checked by lint ("+whyBusy+"): p/a.x, p/b.x"))
	release()
	if diff := cmp.Diff([]string{"p/a.x", "p/b.x"}, queued(t, root, queue)); diff != "" {
		t.Errorf("queue (-want +got):\n%s", diff)
	}
	for _, name := range []string{"q/d.x", "p/e.y", "p/gone.x"} {
		if err := projlock.Enqueue(t.Context(), queue, filepath.Join(root, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	wantDecision(t, "free", edit(t, c, edited(root, "p/c.x", "p/a.x=bad 1"), model.HookEnv{}),
		context1(header, "- p/c.x:1: bad", "- p/a.x:1: bad 1", "- p/a.x:2: bad 2", "- p/b.x:1: bad"))
	if left := queued(t, root, queue); left != nil {
		t.Errorf("queue = %q, want it empty", left)
	}
}

// The holder may look into the queue for the last time before the files of a waiting run are in it:
// then that run checks them itself.
func TestEditsLockFreedWhileQueueing(t *testing.T) {
	root := repo(t, nil, map[string]string{"p/a.x": "bad\n"})
	dir := t.TempDir()
	c := onEdits(dir, eachLine)
	c.LockWait = time.Millisecond
	release, got, err := projlock.Acquire(t.Context(), filepath.Join(dir, "p.lock"))
	if err != nil || !got {
		t.Fatalf("Acquire = %t, %v", got, err)
	}
	// The queue's guard keeps the run at its queueing until the lock is free.
	hold, got, err := projlock.Acquire(t.Context(), projlock.GuardPath(filepath.Join(dir, "p.queue")))
	if err != nil || !got {
		t.Fatalf("Acquire(guard) = %t, %v", got, err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		release()
		hold()
	}()
	wantDecision(t, "freed", edit(t, c, edited(root, "p/a.x"), model.HookEnv{}), context1(header, "- p/a.x:1: bad"))
}

// A file that another run edits while the tool runs is checked in a further round, and what that finds
// replaces what the file had before.
func TestEditsRounds(t *testing.T) {
	root := repo(t, map[string]string{"p/a.x": "x\n", "p/b.x": "x\n", "p/c.x": "x\n"}, map[string]string{"p/a.x": "bad 1\n", "p/b.x": "bad 1\n", "p/c.x": "bad 1\n"})
	dir := t.TempDir()
	var rounds [][]string
	c := onEdits(dir, func(ctx context.Context, job Job, u Unit) Outcome {
		out := eachLine(ctx, job, u)
		var names []string
		for _, f := range u.Files {
			names = append(names, filepath.Base(f))
		}
		if rounds = append(rounds, names); len(rounds) == 1 {
			write(t, root, map[string]string{"p/a.x": "good\nbad 2\n", "p/b.x": "x\n"})
			for _, name := range []string{"a.x", "b.x"} {
				if err := projlock.Enqueue(ctx, filepath.Join(dir, "p.queue"), filepath.Join(u.Root, name)); err != nil {
					t.Error(err)
				}
			}
		}
		return out
	})
	wantDecision(t, "two rounds", edit(t, c, edited(root, "p/a.x", "p/b.x", "p/c.x"), model.HookEnv{}), context1(header, "- p/c.x:1: bad 1", "- p/a.x:2: bad 2"))
	if diff := cmp.Diff([][]string{{"a.x", "b.x", "c.x"}, {"a.x"}}, rounds); diff != "" {
		t.Errorf("rounds (-want +got):\n%s", diff)
	}
}

// A round that checks a file, or finds it unchanged, takes back that an earlier one could not check it.
func TestEditsRoundsTakeBackGaps(t *testing.T) {
	const broken = "it does not parse"
	root := repo(t, map[string]string{"p/a.x": "x\n", "p/b.x": "x\n", "p/c.x": "x\n"}, map[string]string{"p/a.x": "{\n", "p/b.x": "{\n", "p/c.x": "{\n"})
	dir := t.TempDir()
	first := true
	c := onEdits(dir, func(ctx context.Context, job Job, u Unit) Outcome {
		if !first {
			return eachLine(ctx, job, u)
		}
		first = false
		write(t, root, map[string]string{"p/a.x": "bad\n", "p/b.x": "x\n"})
		out := Outcome{Checked: true}
		for _, f := range u.Files {
			out.Gaps = append(out.Gaps, job.Once(f, broken, job.Name(f)))
			if filepath.Base(f) != "c.x" {
				if err := projlock.Enqueue(ctx, filepath.Join(dir, "p.queue"), f); err != nil {
					t.Error(err)
				}
			}
		}
		return out
	})
	wantDecision(t, "repaired while it ran", edit(t, c, edited(root, "p/a.x", "p/b.x", "p/c.x"), model.HookEnv{}),
		context1(header, "- p/a.x:1: bad", "Not checked by lint ("+broken+"): p/c.x"))
}

// The lines of a file come from its own repository, also where that lies below the project root.
func TestEditsNestedRepository(t *testing.T) {
	root := repo(t, map[string]string{"readme": "x\n"}, nil)
	inner := filepath.Join(root, "p")
	write(t, root, map[string]string{"p/a.x": "bad 1\nx\n"})
	git(t, inner, "init", "-q")
	git(t, inner, "add", "-A")
	git(t, inner, "commit", "-q", "-m", "init")
	write(t, root, map[string]string{"p/a.x": "bad 1\nx\nbad 3\n"})
	want := context1(header, "- p/a.x:3: bad 3")
	for _, e := range []string{"p/a.x", "p/a.x=bad 1\nx\nbad 3"} {
		t.Run(e, func(t *testing.T) {
			wantDecision(t, e, edit(t, onEdits("", eachLine), edited(root, e), model.HookEnv{}), want)
		})
	}
}

// The files whose findings the message has no place for are named, since no later run speaks of them
// unless they are edited again.
func TestEditsNamesTheFilesLeftOut(t *testing.T) {
	root := repo(t, nil, map[string]string{"a.x": strings.Repeat("bad\n", 11), "b.x": "bad\nbad\n", "c.x": "bad\nbad\n", "d.x": "bad\n"})
	got := edit(t, onEdits("", eachLine), edited(root, "a.x", "b.x", "c.x", "d.x"), model.HookEnv{})
	const want = "\n- b.x:1: bad\n… and 4 more, also in c.x, d.x"
	if len(got.Context) != 1 || !strings.HasSuffix(got.Context[0], want) {
		t.Errorf("Edits(16 findings in 4 files) = %q, want it to end in %q", got.Context, want)
	}
}

// Files that there was no time for: the edited ones are told, those of the queue go back there.
func TestEditsOutOfTime(t *testing.T) {
	root := repo(t, nil, map[string]string{"p/a.x": "bad\n", "p/b.x": "bad\n", "p/c.x": "bad\n"})
	dir := t.TempDir()
	queue := filepath.Join(dir, "p.queue")
	if err := projlock.Enqueue(t.Context(), queue, filepath.Join(root, "p", "c.x")); err != nil {
		t.Fatal(err)
	}
	c := onEdits(dir, func(ctx context.Context, job Job, u Unit) Outcome {
		<-ctx.Done()
		first := u
		first.Files = u.Files[:1]
		out := eachLine(ctx, job, first)
		out.Late = u.Files[1:]
		return out
	})
	// Git needs some of the budget before the tool starts, on a slow Windows machine over 300 ms.
	env := model.HookEnv{DataDir: t.TempDir(), Options: model.NewOptions(map[string]any{"budget_ms": json.Number("2000")})}
	wantDecision(t, "short", edit(t, c, edited(root, "p/a.x", "p/b.x"), env), context1(header, "- p/a.x:1: bad", "Not checked by lint (time): p/b.x"))
	if diff := cmp.Diff([]string{"p/c.x"}, queued(t, root, queue)); diff != "" {
		t.Errorf("queue (-want +got):\n%s", diff)
	}
	c.Clock = func() time.Time { return time.Now().Add(-time.Hour) }
	wantDecision(t, "no time at all", edit(t, c, edited(root, "p/a.x"), env), context1("Not checked by lint (time): p/a.x"))
}

// A lock or a queue that cannot be used is told once, with the files that no run checks.
func TestEditsLockUnusable(t *testing.T) {
	root := repo(t, nil, map[string]string{"p/a.x": "bad\n", "p/b.x": "bad\n"})
	dir := t.TempDir()
	write(t, dir, map[string]string{"file": ""})
	env := model.HookEnv{DataDir: t.TempDir()}
	ev := edited(root, "p/a.x", "p/b.x")
	wantDecision(t, "no folder", edit(t, onEdits(filepath.Join(dir, "file"), eachLine), ev, env), context1("Not checked by lint (lock unusable): p/a.x, p/b.x"))
	wantDecision(t, "again", edit(t, onEdits(filepath.Join(dir, "file"), eachLine), ev, env), model.Decision{})

	c := onEdits(dir, eachLine)
	c.LockWait = time.Millisecond
	release, got, err := projlock.Acquire(t.Context(), filepath.Join(dir, "p.lock"))
	if err != nil || !got {
		t.Fatalf("Acquire = %t, %v", got, err)
	}
	defer release()
	if err := os.Mkdir(filepath.Join(dir, "p.queue"), 0o700); err != nil {
		t.Fatal(err)
	}
	wantDecision(t, "no queue", edit(t, c, ev, env), context1("Not checked by lint (queue not writable): p/a.x, p/b.x"))
}

// A check without a folder for its lock runs without one.
func TestEditsNoLockFolder(t *testing.T) {
	root := repo(t, nil, map[string]string{"a.x": "bad\n"})
	c := onEdits("", eachLine)
	c.Lock = func(string, string) (string, string) { return "", "" }
	wantDecision(t, "no folder", edit(t, c, edited(root, "a.x"), model.HookEnv{}), context1(header, "- a.x:1: bad"))
}

// A finding in a file of the unit that was not edited counts on the lines that differ from HEAD.
func TestEditsFindingElsewhere(t *testing.T) {
	root := repo(t, map[string]string{"b.x": "old\nold\n"}, map[string]string{"a.x": "1\n", "b.x": "old\nnew\n"})
	c := onEdits("", func(_ context.Context, _ Job, u Unit) Outcome {
		return Outcome{Checked: true, Findings: []Finding{at(u, "b.x", 1, "old"), at(u, "b.x", 2, "new"), at(u, "b.x", 0, "the file")}}
	})
	wantDecision(t, "another file", edit(t, c, edited(root, "a.x"), model.HookEnv{}), context1(header, "- b.x:2: new"))
}

func TestEditsExplain(t *testing.T) {
	root := repo(t, map[string]string{"q/b.x": "1\n"}, map[string]string{"p/a.x": "bad\n"})
	dir := filepath.Join(t.TempDir(), "locks")
	rep := explain.New()
	env := model.HookEnv{DataDir: t.TempDir(), Explain: rep}
	c := onEdits(dir, func(context.Context, Job, Unit) Outcome { t.Error("explain ran the tool"); return Outcome{} })
	wantDecision(t, "explain", edit(t, c, edited(root, "p/a.x", "q/b.x"), env), model.Decision{})
	for _, want := range []string{"file: p/a.x, every line", "file: q/b.x, no new line", "decision: skip, no changed lines", "decision: report the findings on the changed lines"} {
		if !strings.Contains(rep.String(), want) {
			t.Errorf("explain = %s\nwant %q in it", rep.String(), want)
		}
	}
	for _, d := range []string{dir, env.DataDir} {
		if entries, _ := os.ReadDir(d); len(entries) != 0 {
			t.Errorf("explain wrote %v", entries)
		}
	}
}

func TestUnformatted(t *testing.T) {
	var places []Place
	var hunks []Hunk
	for n := 1; n <= 23; n += 2 {
		places, hunks = append(places, Place{First: n, Last: n}), append(hunks, Hunk{n, n})
	}
	slices.Reverse(places) // a tool may name them in any order
	for _, tc := range []struct {
		name   string
		places []Place
		want   string
	}{
		{"one line", []Place{{First: 3, Last: 3}}, "line 3 is not formatted as fmt formats it"},
		{"neighbours", []Place{{First: 3, Last: 4}, {First: 5, Last: 5}, {First: 8, Last: 8}}, "lines 3-5, 8 are not formatted as fmt formats them"},
		{"more than are listed", places, "lines 1, 3, 5, 7, 9, 11, 13, 15, 17, 19, and more are not formatted as fmt formats them"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := Unformatted("fmt", "/w/a.x", hunks)
			if got := f.Say(tc.places); got != tc.want {
				t.Errorf("Say = %q, want %q", got, tc.want)
			}
			if want := (reported.Key{File: "/w/a.x", Message: "not fmt-formatted"}); f.Key != want {
				t.Errorf("Key = %+v, want %+v", f.Key, want)
			}
		})
	}
}

// The log says of each scope how many findings were kept and dropped.
func TestEditsScopeLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	t.Setenv(logVar, path)
	root := repo(t, map[string]string{"a.x": "bad\n"}, map[string]string{"a.x": "bad\nbad\n", "b.x": "good\n"})
	edit(t, onEdits("", eachLine), edited(root, "a.x", "b.x"), model.HookEnv{})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	for line := range strings.Lines(string(data)) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatal(err)
		}
		got = append(got, map[string]any{"file": rec["file"], "issues": rec["issues"], "dropped": rec["dropped"]})
	}
	want := []map[string]any{{"file": "a.x", "issues": 1.0, "dropped": 1.0}, {"file": "b.x", "issues": 0.0, "dropped": 0.0}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("log (-want +got):\n%s", diff)
	}
}

// A tool that cannot run at all leaves the files of the queue there for the next run, and ends its rounds.
func TestEditsUnable(t *testing.T) {
	root := repo(t, nil, map[string]string{"a.x": "bad\n", "b.x": "bad\n"})
	dir := t.TempDir()
	c := onEdits(dir, func(_ context.Context, job Job, u Unit) Outcome {
		return Outcome{Unable: true, Gaps: []Gap{job.For("part").Once(u.Root, "no tool", job.Name(u.Root))}}
	})
	_, queue := c.Lock("", root)
	b := filepath.Join(root, "b.x")
	if err := projlock.Enqueue(t.Context(), queue, b); err != nil {
		t.Fatal(err)
	}
	wantDecision(t, "no tool", edit(t, c, edited(root, "a.x"), model.HookEnv{}), context1("Not checked by part (no tool): ."))
	if left, err := projlock.Drain(t.Context(), queue); err != nil || !slices.Equal(left, []string{b}) {
		t.Errorf("queue = %v, %v, want %v", left, err, []string{b})
	}
}

// The writes to the queues that others hold share one bound, however many units there are.
func TestEditsQueuesHeld(t *testing.T) {
	files := map[string]string{}
	var names []string
	for _, unit := range []string{"a", "b", "c", "d", "e"} {
		files[unit+"/a.x"] = "bad\n"
		names = append(names, unit+"/a.x")
	}
	root, dir := repo(t, nil, files), t.TempDir()
	c := onEdits(dir, eachLine)
	c.Group = PerFile(func(_, file string) (string, string) { return filepath.Dir(file), "" })
	c.LockWait = time.Millisecond
	for _, name := range names {
		lock, queue := c.Lock("", filepath.Join(root, filepath.Dir(name)))
		for _, held := range []string{lock, projlock.GuardPath(queue)} {
			release, got, err := projlock.Acquire(t.Context(), held)
			if err != nil || !got {
				t.Fatalf("Acquire(%s) = %t, %v", held, got, err)
			}
			defer release()
		}
	}
	t0 := time.Now()
	d := edit(t, c, edited(root, names...), model.HookEnv{})
	wantDecision(t, "held queues", d, context1("Not checked by lint (queue not writable): "+strings.Join(names, ", ")))
	if took := time.Since(t0); took > putBackWait+2*time.Second {
		t.Errorf("Edits took %v, want one wait of %v for all units", took, putBackWait)
	}
}

// What another agent left in the queue is told as that agent's, and blocks nobody else. What the same
// agent left there is its own.
func TestEditsQueueOfAnotherAgent(t *testing.T) {
	for _, tt := range []struct {
		name           string
		session, agent string
		want           func(others string) model.Decision
	}{
		{"another session", "other", "", func(others string) model.Decision {
			return model.Decision{Block: []string{"repair first:\n- p/mine.x:1: bad\n" + others + "\n- p/a.x:1: bad"}}
		}},
		{"another agent of the session", "s", "sub", func(others string) model.Decision {
			return model.Decision{Block: []string{"repair first:\n- p/mine.x:1: bad\n" + others + "\n- p/a.x:1: bad"}}
		}},
		{"the same agent", "s", "", func(string) model.Decision {
			return model.Decision{Block: []string{"repair first:\n- p/mine.x:1: bad\n- p/a.x:1: bad"}}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := repo(t, nil, map[string]string{"p/a.x": "bad\n", "p/mine.x": "bad\n", "p/fine.x": "x\n"})
			dir := t.TempDir()
			c := onEdits(dir, func(ctx context.Context, job Job, u Unit) Outcome {
				out := eachLine(ctx, job, u)
				for i := range out.Findings {
					out.Findings[i].Block = true
				}
				return out
			})
			c.BlockHeader, c.LockWait = "repair first:", time.Millisecond
			release, got, err := projlock.Acquire(t.Context(), filepath.Join(dir, "p.lock"))
			if err != nil || !got {
				t.Fatalf("Acquire = %t, %v", got, err)
			}
			ev := edited(root, "p/a.x")
			ev.SessionID, ev.AgentID = tt.session, tt.agent
			edit(t, c, ev, model.HookEnv{})
			release()
			wantDecision(t, "free", edit(t, c, edited(root, "p/mine.x"), model.HookEnv{}), tt.want(othersHeader("lint")))
		})
	}
}

// Only what another agent left is no reason to stop this one.
func TestEditsOnlyFindingsOfAnotherAgent(t *testing.T) {
	root := repo(t, nil, map[string]string{"p/a.x": "bad\n", "p/fine.x": "x\n"})
	dir := t.TempDir()
	c := onEdits(dir, func(ctx context.Context, job Job, u Unit) Outcome {
		out := eachLine(ctx, job, u)
		for i := range out.Findings {
			out.Findings[i].Block = true
		}
		return out
	})
	if err := projlock.Enqueue(t.Context(), filepath.Join(dir, "p.queue"), owner(model.Event{SessionID: "other"})+filepath.Join(root, "p", "a.x")); err != nil {
		t.Fatal(err)
	}
	wantDecision(t, "fine", edit(t, c, edited(root, "p/fine.x"), model.HookEnv{}), context1(othersHeader("lint"), "- p/a.x:1: bad"))
}

// What this call edited stays its own, however often another agent leaves the same file in the queue.
func TestEditsOwnFileTwiceInTheQueue(t *testing.T) {
	root := repo(t, nil, map[string]string{"p/a.x": "bad\n"})
	queue := filepath.Join(t.TempDir(), "p.queue")
	leave := func() {
		if err := projlock.Enqueue(t.Context(), queue, owner(model.Event{SessionID: "other"})+filepath.Join(root, "p", "a.x")); err != nil {
			t.Error(err)
		}
	}
	rounds := 0
	c := onEdits(filepath.Dir(queue), func(ctx context.Context, job Job, u Unit) Outcome {
		if rounds++; rounds == 1 {
			leave()
		}
		out := eachLine(ctx, job, u)
		for i := range out.Findings {
			out.Findings[i].Block = true
		}
		return out
	})
	c.BlockHeader = "repair first:"
	leave()
	wantDecision(t, "its own file", edit(t, c, edited(root, "p/a.x=bad"), model.HookEnv{}),
		model.Decision{Block: []string{"repair first:\n- p/a.x:1: bad"}})
	if rounds != 2 {
		t.Errorf("the tool ran %d times, want twice", rounds)
	}
}

// Each file that waits for a busy check is named once: silence about the second would read as clean.
func TestEditsBusyNamesEachFileOnce(t *testing.T) {
	root := repo(t, nil, map[string]string{"p/a.x": "bad\n", "p/b.x": "bad\n"})
	dir := t.TempDir()
	c := onEdits(dir, eachLine)
	c.LockWait = time.Millisecond
	release, got, err := projlock.Acquire(t.Context(), filepath.Join(dir, "p.lock"))
	if err != nil || !got {
		t.Fatalf("Acquire = %t, %v", got, err)
	}
	defer release()
	env := model.HookEnv{DataDir: t.TempDir()}
	busy := "Not checked by lint (" + whyBusy + "): "
	wantDecision(t, "a", edit(t, c, edited(root, "p/a.x"), env), context1(busy+"p/a.x"))
	wantDecision(t, "b", edit(t, c, edited(root, "p/b.x"), env), context1(busy+"p/b.x"))
	wantDecision(t, "a again", edit(t, c, edited(root, "p/a.x"), env), model.Decision{})
}
