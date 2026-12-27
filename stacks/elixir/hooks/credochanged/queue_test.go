package credochanged

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"

	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrun"
)

// queueOf is the pending queue file of the sandbox's Mix project.
func queueOf(s *sandbox) string { return filepath.Join(s.root, "_build", ".credo-hook.pending") }

// queued is what the sandbox's queue holds, one path per line, without removing it.
func queued(t *testing.T, s *sandbox) []string {
	t.Helper()
	raw, err := os.ReadFile(queueOf(s))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(raw))
}

// fill creates the files (lib/<name>) and queues each path of paths, in order.
func fill(t *testing.T, s *sandbox, paths ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(s.root, "_build"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if strings.HasPrefix(p, s.root) {
			if err := os.WriteFile(p, []byte("defmodule Q do\nend\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := projlock.Enqueue(t.Context(), queueOf(s), p); err != nil {
			t.Fatal(err)
		}
	}
}

// recordRuns makes the sandbox's Credo run record each file it checks, report one advisory issue
// on line 1 of it and move the fake clock by step.
func recordRuns(s *sandbox, c *fakeClock, step time.Duration) *[]string {
	var ran []string
	stubRun(s, func(_ context.Context, _, rel string, _ time.Duration, _ mixrun.Command) ([]credoIssue, error) {
		ran = append(ran, rel)
		c.t = c.t.Add(step)
		return []credoIssue{{Check: raw(`"X.Other"`), LineNo: raw("1"), Message: raw(`"in ` + rel + `"`)}}, nil
	})
	return &ran
}

func TestBusyLockQueues(t *testing.T) {
	s := newSandbox(t)
	shrink(s, 3*time.Second, time.Second) // the lock wait stops 1 s before the 3 s deadline
	if err := os.MkdirAll(filepath.Join(s.root, "_build"), 0o755); err != nil {
		t.Fatal(err)
	}
	release, got, err := projlock.Acquire(t.Context(), filepath.Join(s.root, "_build", ".credo-hook.lock"))
	if err != nil || !got {
		t.Fatalf("Acquire = %v, %v; want the lock held", got, err)
	}
	defer release()
	d := s.handle("post_edit", whole(s.target))
	if len(d.Context)+len(d.Block) != 0 || s.ranMix() {
		t.Errorf("handle(busy lock) = %v, mix ran %v; want no decision, no mix", d, s.ranMix())
	}
	if got, want := queued(t, s), []string{s.target}; !slices.Equal(got, want) {
		t.Errorf("queue after handle(busy lock) = %v, want %v", got, want)
	}
	e := s.logEntries(t)
	if len(e) != 1 || e[0]["outcome"] != "queued" || e[0]["reason"] != "lock busy" || e[0]["file"] != "lib/a.ex" {
		t.Errorf("log of handle(busy lock) = %v, want one queued record for lib/a.ex, reason lock busy", e)
	}
}

func TestHolderDrains(t *testing.T) {
	s := newSandbox(t)
	c := useClock(s)
	ran := recordRuns(s, c, time.Second)
	b, cc := filepath.Join(s.root, "lib", "b.ex"), filepath.Join(s.root, "lib", "c.ex")
	other := filepath.Join(t.TempDir(), "lib", "x.ex") // another project's file: dropped
	fill(t, s, b, cc, b, other, filepath.Join(s.root, "lib", "notes.md"))
	d := s.handle("post_edit", whole(s.target))
	if want := []string{"lib/a.ex", "lib/b.ex", "lib/c.ex"}; !slices.Equal(*ran, want) {
		t.Errorf("Credo runs of handle(queue b c b x notes) = %v, want %v", *ran, want)
	}
	var files []string
	for _, text := range d.Context {
		for _, f := range []string{"a.ex", "b.ex", "c.ex"} {
			if strings.Contains(text, "lib/"+f+":1:") {
				files = append(files, f)
			}
		}
	}
	if want := []string{"a.ex", "b.ex", "c.ex"}; !slices.Equal(files, want) || len(d.Block) != 0 {
		t.Errorf("handle(queue b c) reported %v (context %q, block %q), want each of %v once", files, d.Context, d.Block, want)
	}
	if got := queued(t, s); len(got) != 0 {
		t.Errorf("queue after the drain = %v, want empty", got)
	}
}

// TestDeadlineKeepsQueue: the drain stops a second before the deadline's margin; drained files
// it did not check go back into the queue, and a queue not yet drained stays as it is.
func TestDeadlineKeepsQueue(t *testing.T) {
	for _, tc := range []struct {
		name      string
		step      time.Duration // the fake clock moves this much per Credo run
		ran, left []string
		logged    []map[string]any // the records after the first file's
	}{
		// 75 s deadline, 15 s margin: a.ex ends at 50 s, b.ex gets the 10 s left and ends past it
		{"cut in the drain", 50 * time.Second, []string{"lib/a.ex", "lib/b.ex"}, []string{"c.ex"},
			[]map[string]any{{"file": "lib/b.ex", "outcome": "checked"}, {"file": "lib/c.ex", "outcome": "queued", "reason": "hook time budget"}}},
		{"no time to drain", 80 * time.Second, []string{"lib/a.ex"}, []string{"b.ex", "c.ex"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			c := useClock(s)
			ran := recordRuns(s, c, tc.step)
			fill(t, s, filepath.Join(s.root, "lib", "b.ex"), filepath.Join(s.root, "lib", "c.ex"))
			s.handle("post_edit", whole(s.target))
			if !slices.Equal(*ran, tc.ran) {
				t.Errorf("Credo runs = %v, want %v", *ran, tc.ran)
			}
			var left []string
			for _, q := range queued(t, s) {
				left = append(left, filepath.Base(q))
			}
			if !slices.Equal(left, tc.left) {
				t.Errorf("queue after the run = %v, want %v", left, tc.left)
			}
			var logged []map[string]any
			for _, e := range s.logEntries(t)[1:] {
				rec := map[string]any{"file": e["file"], "outcome": e["outcome"]}
				if r, ok := e["reason"]; ok {
					rec["reason"] = r
				}
				logged = append(logged, rec)
			}
			if diff := cmp.Diff(tc.logged, logged); diff != "" {
				t.Errorf("log after the first file (-want +got):\n%s", diff)
			}
		})
	}
}

// handleIn is Handle on one whole-file edit of the sandbox's target, in session "s1" with env.
func handleIn(s *sandbox, env model.HookEnv) model.Decision {
	s.t.Helper()
	ev := model.Event{Kind: "post_edit", SessionID: "s1", Edits: []model.EditedFile{whole(s.target)}}
	return handled(s.t)(s.hook.handle(s.t.Context(), ev, env))
}

func TestReportedSuppressesRepeat(t *testing.T) {
	s := newSandbox(t)
	s.mix(report(issue("Other", 1, "m"), issue("NoSystemClock", 2, "clock")))
	env := model.HookEnv{DataDir: t.TempDir()}
	first := handleIn(s, env)
	if len(first.Block) != 1 || !strings.Contains(first.Block[0], "a.ex:1:") || !strings.Contains(first.Block[0], "a.ex:2:") {
		t.Fatalf("first handle = %v, want one block naming lines 1 and 2", first)
	}
	s.mix(report(issue("Other", 1, "m"), issue("NoSystemClock", 2, "clock"), issue("Other", 1, "new")))
	second := handleIn(s, env)
	if len(second.Block) != 0 || len(second.Context) != 1 || !strings.Contains(second.Context[0], "new") ||
		strings.Contains(second.Context[0], "clock") || strings.Contains(second.Context[0], ": m") {
		t.Errorf("second handle = %v, want only the new issue as context", second)
	}
	if e := s.logEntries(t); len(e) != 2 || e[1]["issues"] != 3.0 || e[1]["repeats"] != 2.0 {
		t.Errorf("log = %v, want the second record with issues 3, repeats 2", e)
	}
	if third := handleIn(s, env); len(third.Context)+len(third.Block) != 0 {
		t.Errorf("third handle = %v, want nothing", third)
	}
}

func TestNoDataDirNoReportedSet(t *testing.T) {
	s := newSandbox(t)
	s.mix(report(issue("Other", 1, "m")))
	for n := range 2 {
		if d := handleIn(s, model.HookEnv{}); len(d.Context) != 1 || !strings.Contains(d.Context[0], "lib/a.ex:1:") {
			t.Errorf("handle %d without a data folder = %v, want the issue of line 1 reported", n+1, d)
		}
	}
}

// TestLookupEatsTheBudgetRequeues: a drained file whose change lookup leaves less than a second of
// Credo budget is queued again, never dropped.
func TestLookupEatsTheBudgetRequeues(t *testing.T) {
	s := newSandbox(t)
	base := time.Unix(1_000_000, 0)
	now, tick := base, time.Duration(0)
	s.hook.clock = func() time.Time { now = now.Add(tick); return now } // after a.ex every read costs tick
	var ran []string
	stubRun(s, func(_ context.Context, _, rel string, _ time.Duration, _ mixrun.Command) ([]credoIssue, error) {
		ran = append(ran, rel)
		now, tick = base.Add(totalBudget-margin-2500*time.Millisecond), 400*time.Millisecond
		return nil, nil
	})
	b := filepath.Join(s.root, "lib", "b.ex")
	fill(t, s, b)
	s.handle("post_edit", whole(s.target))
	if want := []string{"lib/a.ex"}; !slices.Equal(ran, want) {
		t.Errorf("Credo runs = %v, want %v", ran, want)
	}
	if got, want := queued(t, s), []string{b}; !slices.Equal(got, want) {
		t.Errorf("queue after the run = %v, want %v", got, want)
	}
	var logged []map[string]any
	for _, e := range s.logEntries(t)[1:] {
		logged = append(logged, map[string]any{"file": e["file"], "outcome": e["outcome"], "reason": e["reason"]})
	}
	want := []map[string]any{{"file": "lib/b.ex", "outcome": "queued", "reason": "hook time budget"}}
	if diff := cmp.Diff(want, logged); diff != "" {
		t.Errorf("log after the first file (-want +got):\n%s", diff)
	}
}

// TestQueuedLookupFailureRequeues: a drained file whose change lookup fails (a git timeout) goes
// back into the queue once, logged as queued, and the drain goes on with the other files; a drained
// file with no changed lines is dropped.
func TestQueuedLookupFailureRequeues(t *testing.T) {
	s := newSandbox(t)
	ran := recordRuns(s, useClock(s), time.Second)
	b, c, d := filepath.Join(s.root, "lib", "b.ex"), filepath.Join(s.root, "lib", "c.ex"), filepath.Join(s.root, "lib", "d.ex")
	s.hook.lookup = func(_ context.Context, _ string, f model.EditedFile, _ time.Duration) (map[int]bool, bool, error) {
		switch f.Path {
		case b:
			return nil, false, changes.ErrTimeout
		case d:
			return map[int]bool{}, false, nil
		}
		return nil, true, nil
	}
	fill(t, s, b, c, d)
	s.handle("post_edit", whole(s.target))
	if want := []string{"lib/a.ex", "lib/c.ex"}; !slices.Equal(*ran, want) {
		t.Errorf("Credo runs = %v, want %v", *ran, want)
	}
	if got, want := queued(t, s), []string{b}; !slices.Equal(got, want) {
		t.Errorf("queue after the run = %v, want %v", got, want)
	}
	var logged []map[string]any
	for _, e := range s.logEntries(t)[1:] {
		logged = append(logged, map[string]any{"file": e["file"], "outcome": e["outcome"], "reason": e["reason"]})
	}
	want := []map[string]any{
		{"file": "lib/b.ex", "outcome": "error", "reason": nil},
		{"file": "lib/c.ex", "outcome": "checked", "reason": nil},
		{"file": "lib/d.ex", "outcome": "skipped", "reason": "no changed lines"},
		{"file": "lib/b.ex", "outcome": "queued", "reason": "change lookup failed"},
	}
	if diff := cmp.Diff(want, logged); diff != "" {
		t.Errorf("log after the first file (-want +got):\n%s", diff)
	}
}

// TestQueuedFileThatGitCannotCompareIsTold: a drained file for which git fails does not wait in the
// queue, where it would fail at every run without a word.
func TestQueuedFileThatGitCannotCompareIsTold(t *testing.T) {
	s := newSandbox(t)
	stubRun(s, func(context.Context, string, string, time.Duration, mixrun.Command) ([]credoIssue, error) {
		return nil, nil
	})
	b := filepath.Join(s.root, "lib", "b.ex")
	s.hook.lookup = func(_ context.Context, _ string, f model.EditedFile, _ time.Duration) (map[int]bool, bool, error) {
		if f.Path == b {
			return nil, false, changes.ErrGit
		}
		return nil, true, nil
	}
	fill(t, s, b)
	got := handleIn(s, model.HookEnv{DataDir: t.TempDir()})
	if diff := cmp.Diff(model.Decision{Context: []string{"Not checked (git failed): lib/b.ex"}}, got); diff != "" {
		t.Errorf("handle (-want +got):\n%s", diff)
	}
	if got := queued(t, s); len(got) != 0 {
		t.Errorf("queue after the run = %v, want it empty", got)
	}
}

// TestCutIssuesComeLater: only the issues the text names count as told; the ones past the cap
// are named by the next run.
func TestCutIssuesComeLater(t *testing.T) {
	s := newSandbox(t)
	s.mix(report(many("Other", 1, maxIssues+3)...))
	env := model.HookEnv{DataDir: t.TempDir()}
	first := handleIn(s, env)
	if len(first.Context) != 1 || strings.Count(first.Context[0], "lib/a.ex:") != maxIssues ||
		!strings.HasSuffix(first.Context[0], "\n(+2 more)") {
		t.Fatalf("first handle(14 issues) = %q, want 12 issues and (+2 more)", first.Context)
	}
	second := handleIn(s, env)
	if len(second.Context) != 1 || strings.Count(second.Context[0], "lib/a.ex:") != 2 ||
		!strings.Contains(second.Context[0], "lib/a.ex:13:") || !strings.Contains(second.Context[0], "lib/a.ex:14:") {
		t.Errorf("second handle = %q, want the 2 issues cut before", second.Context)
	}
	if third := handleIn(s, env); len(third.Context)+len(third.Block) != 0 {
		t.Errorf("third handle = %v, want nothing", third)
	}
}

// TestRecordsOnlyShown: with room for the prefix, the "more" line and one of three issues, the text
// names one and the set records one; a call with ample room names the other two.
func TestRecordsOnlyShown(t *testing.T) {
	s := newSandbox(t)
	s.mix(report(many("Other", 1, 4)...))
	b := model.Budget{Unit: model.Bytes, Max: 10000}
	line := "lib/a.ex:1: [Other] m"
	room := b.Len(advisoryPrefix) + b.Len(line) + b.Len("\n(+NN more)")
	env := model.HookEnv{DataDir: t.TempDir(), Budget: b, Room: room}
	first := handleIn(s, env)
	if want := advisoryPrefix + line + "\n(+2 more)"; len(first.Context) != 1 || first.Context[0] != want {
		t.Fatalf("first handle(room for 1 of 3) = %q, want %q", first.Context, want)
	}
	env.Room = 10000
	rest := handleIn(s, env)
	if len(rest.Context) != 1 || strings.Count(rest.Context[0], "lib/a.ex:") != 2 ||
		strings.Contains(rest.Context[0], "lib/a.ex:1:") || strings.Contains(rest.Context[0], "more)") {
		t.Errorf("second handle(ample room) = %q, want the 2 issues cut before", rest.Context)
	}
}

// TestRoomSharedAcrossFiles: the room is one for the whole call, and the second file's text costs
// the separator the dispatcher joins texts with (two units) besides its own length. With exactly
// that much both are shown; one unit less, the second is neither shown nor recorded and comes on
// the next call.
func TestRoomSharedAcrossFiles(t *testing.T) {
	b := model.Budget{Unit: model.Bytes, Max: 10000}
	one := b.Len(advisoryPrefix + "lib/a.ex:1: [Other] in lib/a.ex")
	for _, tc := range []struct {
		name       string
		room       int
		wantSecond bool
	}{
		{"room for both texts and the separator", 2*one + b.Len("\n\n"), true},
		{"one unit less", 2*one + b.Len("\n\n") - 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			first, second := twoFiles(t, s)
			stubRun(s, func(_ context.Context, _, rel string, _ time.Duration, _ mixrun.Command) ([]credoIssue, error) {
				return []credoIssue{{Check: raw(`"X.Other"`), LineNo: raw("1"), Message: raw(`"in ` + rel + `"`)}}, nil
			})
			env := model.HookEnv{DataDir: t.TempDir(), Budget: b, Room: tc.room}
			ev := model.Event{Kind: "post_edit", SessionID: "s1", Edits: []model.EditedFile{first, second}}
			d := handled(t)(s.hook.handle(t.Context(), ev, env))
			if got := len(d.Context) == 2 && strings.Contains(d.Context[1], "lib/b.ex:1:"); got != tc.wantSecond ||
				len(d.Context) == 0 || !strings.Contains(d.Context[0], "lib/a.ex:1:") {
				t.Fatalf("handle(room %d) = %v, want the first file's issue and the second's = %v", tc.room, d.Context, tc.wantSecond)
			}
			if tc.wantSecond {
				return
			}
			env.Room = 10000
			d = handled(t)(s.hook.handle(t.Context(), ev, env))
			if len(d.Context) != 1 || strings.Contains(d.Context[0], "lib/a.ex") || !strings.Contains(d.Context[0], "lib/b.ex:1:") {
				t.Errorf("handle(ample room) = %v, want only the second file's issue, told now", d.Context)
			}
		})
	}
}

// TestMoreLineKeepsItsRoom: the room holds two of three issues but not the closing count after
// them, so one issue is shown and the count says two more.
func TestMoreLineKeepsItsRoom(t *testing.T) {
	s := newSandbox(t)
	s.mix(report(many("Other", 1, 4)...))
	b := model.Budget{Unit: model.Bytes, Max: 10000}
	line := "lib/a.ex:1: [Other] m"
	room := b.Len(advisoryPrefix) + b.Len(line+"\n"+line) + b.Len("\n(+NN more)") - 1
	d := handleIn(s, model.HookEnv{DataDir: t.TempDir(), Budget: b, Room: room})
	if want := advisoryPrefix + line + "\n(+2 more)"; len(d.Context) != 1 || d.Context[0] != want {
		t.Errorf("handle(room for 2 of 3 without the count) = %q, want %q", d.Context, want)
	}
}

// TestBlockingKeptBeyondRoom: a blocking issue is shown and recorded though the room is spent; the
// advisory one is cut and comes later.
func TestBlockingKeptBeyondRoom(t *testing.T) {
	s := newSandbox(t)
	s.mix(report(issue("Other", 1, "m"), issue("NoSystemClock", 2, "clock")))
	env := model.HookEnv{DataDir: t.TempDir(), Budget: model.Budget{Unit: model.Bytes, Max: 10000}, Room: 1}
	first := handleIn(s, env)
	if len(first.Block) != 1 || !strings.Contains(first.Block[0], "[NoSystemClock]") ||
		strings.Contains(first.Block[0], "[Other]") || !strings.HasSuffix(first.Block[0], "\n(+1 more)") {
		t.Fatalf("first handle(no room) = %v, want the blocking issue and (+1 more)", first)
	}
	env.Room = 10000
	rest := handleIn(s, env)
	if len(rest.Block) != 0 || len(rest.Context) != 1 || !strings.Contains(rest.Context[0], "[Other]") || strings.Contains(rest.Context[0], "clock") {
		t.Errorf("second handle(ample room) = %v, want only the advisory issue", rest)
	}
}

// TestDroppedDecisionRecordsNothing: when a later file's error drops the decision, the issues of
// the earlier file were not told and come again.
func TestDroppedDecisionRecordsNothing(t *testing.T) {
	s := newSandbox(t)
	first, second := twoFiles(t, s)
	stubRun(s, func(_ context.Context, _, rel string, _ time.Duration, _ mixrun.Command) ([]credoIssue, error) {
		if rel == "lib/b.ex" {
			return []credoIssue{{Check: raw("7"), LineNo: raw("1"), Message: raw(`"bad"`)}}, nil
		}
		return []credoIssue{issue("Other", 1, "m")}, nil
	})
	env := model.HookEnv{DataDir: t.TempDir()}
	ev := model.Event{Kind: "post_edit", SessionID: "s1", Edits: []model.EditedFile{first, second}}
	if d, err := s.hook.handle(t.Context(), ev, env); err == nil {
		t.Fatalf("handle(a.ex, b.ex with a check that is no string) = %v, nil; want an error", d)
	}
	if d := handleIn(s, env); len(d.Context) != 1 || !strings.Contains(d.Context[0], "lib/a.ex:1:") {
		t.Errorf("handle(a.ex) after the dropped decision = %v, want the issue of line 1 again", d)
	}
}

// holdGuard holds the guard of the queue file at queue and releases it after d, as another hook
// run reading or writing the queue would.
func holdGuard(t *testing.T, queue string, d time.Duration) {
	t.Helper()
	release, got, err := projlock.Acquire(t.Context(), projlock.GuardPath(queue))
	if err != nil || !got {
		t.Fatalf("Acquire(%s) = %v, %v", projlock.GuardPath(queue), got, err)
	}
	timer := time.AfterFunc(d, release)
	t.Cleanup(func() {
		if timer.Stop() {
			release()
		}
	})
}

func TestRequeueAfterTheDeadlineWaitsForABusyGuard(t *testing.T) {
	dir := t.TempDir()
	queue := filepath.Join(dir, ".credo-hook.pending")
	holdGuard(t, queue, 50*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // the hook's deadline has passed
	paths := []string{filepath.Join(dir, "lib", "a.ex"), filepath.Join(dir, "lib", "b.ex")}
	requeue(ctx, callShared{putBack: &projlock.PutBack{}, missed: &missed{}}, dir, queue, paths, budgetReason)
	if left, err := projlock.Drain(t.Context(), queue); err != nil || !slices.Equal(left, paths) {
		t.Errorf("queue = %v, %v; want %v", left, err, paths)
	}
}

// TestLockWaitEndedByCancelQueuesBehindABusyGuard: the lock is busy and a cancel ends the wait
// while the queue's guard is busy too; the edited file still ends up in the queue.
func TestLockWaitEndedByCancelQueuesBehindABusyGuard(t *testing.T) {
	root := t.TempDir()
	lockPath, queue := statePaths(root)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		t.Fatal(err)
	}
	release, got, err := projlock.Acquire(t.Context(), lockPath) // another run holds the project
	if err != nil || !got {
		t.Fatalf("Acquire(%s) = %v, %v", lockPath, got, err)
	}
	t.Cleanup(release)
	holdGuard(t, queue, 50*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // the run was cancelled
	path := filepath.Join(root, "lib", "a.ex")
	now := time.Now()
	if _, self, ok := (hook{}).lock(ctx, callShared{putBack: &projlock.PutBack{}, missed: &missed{}}, root, "lib/a.ex", path, now.Add(time.Minute), now); ok || self {
		t.Errorf("lock(cancelled, busy) = self %v, ok %v; want false, false", self, ok)
	}
	if left, err := projlock.Drain(t.Context(), queue); err != nil || !slices.Equal(left, []string{path}) {
		t.Errorf("queue = %v, %v; want [%s]", left, err, path)
	}
}

// TestRequeueBoundPerRun: three put-backs of one run behind a held guard after a cancel share one
// putBackWait: the first waits it out, the other two are skipped at once, and each file is logged
// as a queue write that timed out.
func TestRequeueBoundPerRun(t *testing.T) {
	s := newSandbox(t)
	queue := queueOf(s)
	if err := os.MkdirAll(filepath.Dir(queue), 0o755); err != nil {
		t.Fatal(err)
	}
	holdGuard(t, queue, time.Minute)
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // the run was cancelled
	var pb projlock.PutBack
	names := []string{"a.ex", "b.ex", "c.ex"}
	t0 := time.Now()
	for _, n := range names {
		requeue(ctx, callShared{putBack: &pb, missed: &missed{}}, s.root, queue, []string{filepath.Join(s.root, "lib", n)}, budgetReason)
	}
	if el := time.Since(t0); el > putBackWait+time.Second {
		t.Errorf("three requeue(held guard) took %v; want under %v", el, putBackWait+time.Second)
	}
	logs := s.logEntries(t)
	for _, n := range names {
		want := map[string]any{"file": filepath.Join("lib", n), "outcome": "error", "step": "queue", "error": "timeout"}
		has := slices.ContainsFunc(logs, func(r map[string]any) bool {
			for k, v := range want {
				if r[k] != v {
					return false
				}
			}
			return true
		})
		if !has {
			t.Errorf("log = %v, want a record %v", logs, want)
		}
	}
}

// TestLockAndRequeueShareOnePutBack: a lock that timed out writing the file to a busy queue guard
// uses up the call's one put-back bound, so a requeue with the same PutBack is skipped at once.
func TestLockAndRequeueShareOnePutBack(t *testing.T) {
	s := newSandbox(t)
	lockPath, queue := statePaths(s.root)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		t.Fatal(err)
	}
	release, got, err := projlock.Acquire(t.Context(), lockPath) // another run holds the project
	if err != nil || !got {
		t.Fatalf("Acquire(%s) = %v, %v", lockPath, got, err)
	}
	t.Cleanup(release)
	holdGuard(t, queue, time.Minute)
	var pb projlock.PutBack
	path := filepath.Join(s.root, "lib", "a.ex")
	now := time.Now()
	if _, self, ok := (hook{}).lock(t.Context(), callShared{putBack: &pb, missed: &missed{}}, s.root, "lib/a.ex", path, now.Add(50*time.Millisecond), now); ok || self {
		t.Fatalf("lock(busy lock, busy guard) = self %v, ok %v; want false, false", self, ok)
	}
	t0 := time.Now()
	requeue(t.Context(), callShared{putBack: &pb, missed: &missed{}}, s.root, queue, []string{filepath.Join(s.root, "lib", "b.ex")}, budgetReason)
	if el := time.Since(t0); el > putBackWait/2 {
		t.Errorf("requeue after a timed-out lock put-back took %v; want it skipped at once", el)
	}
}
