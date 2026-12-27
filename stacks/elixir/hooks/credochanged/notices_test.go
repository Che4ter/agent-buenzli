package credochanged

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"

	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrun"

	"github.com/Che4ter/agent-buenzli/core/go/proctree/proctreetest"
)

// depsFailure is a mix script body that stops as Mix 1.20.5 does in a worktree without fetched
// dependencies.
const depsFailure = `echo "Unchecked dependencies for environment dev:
* credo (Hex package)
  the dependency is not available, run \"mix deps.get\"
** (Mix) Can't continue due to errors on dependencies" >&2
exit 1`

// holdLock holds the project lock of the sandbox until the test ends.
func holdLock(t *testing.T, s *sandbox) {
	t.Helper()
	lock := filepath.Join(s.root, "_build", ".credo-hook.lock")
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	release, got, err := projlock.Acquire(t.Context(), lock)
	if err != nil || !got {
		t.Fatalf("Acquire(%q) = %v, %v; want the lock held", lock, got, err)
	}
	t.Cleanup(release)
}

func lookupError(s *sandbox) {
	s.hook.lookup = func(context.Context, string, model.EditedFile, time.Duration) (map[int]bool, bool, error) {
		return nil, false, changes.ErrTimeout
	}
}

// TestNotCheckedIsToldOncePerReason: each way a file goes unchecked is one line, told once per
// agent of a session.
func TestNotCheckedIsToldOncePerReason(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		setup        func(t *testing.T, s *sandbox)
	}{
		{"time", "time", func(t *testing.T, s *sandbox) {
			t.Setenv("BUENZLI_CREDO_BUDGET", "1")
			s.mix("exec sleep 10")
		}},
		{"failed run", "credo failed", func(_ *testing.T, s *sandbox) { s.mix("echo boom >&2\nexit 1") }},
		{"a report of a failed run", "credo failed", func(_ *testing.T, s *sandbox) { s.mix(report() + "\nexit 1") }},
		{"cannot start", "credo failed", func(_ *testing.T, s *sandbox) {
			stubRun(s, func(context.Context, string, string, time.Duration, mixrun.Command) ([]credoIssue, error) {
				return nil, os.ErrPermission
			})
		}},
		{"over the cap", "output over the cap", func(_ *testing.T, s *sandbox) {
			stubRun(s, func(context.Context, string, string, time.Duration, mixrun.Command) ([]credoIssue, error) {
				return nil, errOverCap
			})
		}},
		{"no report", "no credo report", func(_ *testing.T, s *sandbox) { s.mix("echo hello") }},
		{"dependencies", "dependencies missing, run mix deps.get", func(_ *testing.T, s *sandbox) {
			s.mix(depsFailure)
		}},
		{"dependencies not compiled", "credo failed", func(_ *testing.T, s *sandbox) {
			s.mix(`echo "** (Mix) Can't continue due to errors on dependencies" >&2
echo '  the dependency build is outdated, please run "mix deps.compile"' >&2
exit 1`)
		}},
		{"the text without the Mix stop", "credo failed", func(_ *testing.T, s *sandbox) {
			s.mix(`echo 'run "mix deps.get"' >&2
exit 1`)
		}},
		{"the text of a run that exits 0", "no credo report", func(_ *testing.T, s *sandbox) {
			s.mix(strings.Replace(depsFailure, "exit 1", "exit 0", 1))
		}},
		{"mise", "mise cannot resolve mix", func(t *testing.T, s *sandbox) {
			script(t, filepath.Join(s.bin, "mise"), managed+"[ \"$1\" = which ] && exit 1\nexit 0")
		}},
		{"budget before the first file", "hook time budget", func(_ *testing.T, s *sandbox) {
			shrink(s, 1500*time.Millisecond, time.Second)
		}},
		{"budget before the run", "hook time budget", func(_ *testing.T, s *sandbox) {
			c := useClock(s)
			s.hook.lookup = func(context.Context, string, model.EditedFile, time.Duration) (map[int]bool, bool, error) {
				c.t = c.t.Add(totalBudget - margin - 500*time.Millisecond)
				return nil, true, nil
			}
		}},
		{"lookup", "change lookup failed", func(_ *testing.T, s *sandbox) { lookupError(s) }},
		{"git", "git failed", func(_ *testing.T, s *sandbox) {
			s.hook.lookup = func(context.Context, string, model.EditedFile, time.Duration) (map[int]bool, bool, error) {
				return nil, false, changes.ErrGit
			}
		}},
		{"_build a file", "lock unusable", func(t *testing.T, s *sandbox) {
			if err := os.WriteFile(filepath.Join(s.root, "_build"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"queue", "queue not writable", func(t *testing.T, s *sandbox) {
			shrink(s, 3*time.Second, time.Second)
			holdLock(t, s)
			if err := os.Mkdir(queueOf(s), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			tc.setup(t, s)
			env := model.HookEnv{DataDir: t.TempDir()}
			want := model.Decision{Context: []string{"Not checked (" + tc.reason + "): lib/a.ex"}}
			if diff := cmp.Diff(want, handleIn(s, env)); diff != "" {
				t.Errorf("first handle (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(model.Decision{}, handleIn(s, env)); diff != "" {
				t.Errorf("second handle (-want +got):\n%s", diff)
			}
		})
	}
}

// TestNotCheckedIsKeyedByProjectAndReason: another reason, and the same reason in another
// project, are told.
func TestNotCheckedIsKeyedByProjectAndReason(t *testing.T) {
	s := newSandbox(t)
	other := filepath.Join(s.root, "apps", "other")
	if err := os.MkdirAll(filepath.Join(other, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"mix.exs", "lib/c.ex"} {
		if err := os.WriteFile(filepath.Join(other, f), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	env := model.HookEnv{DataDir: t.TempDir()}
	s.mix("exit 1")
	handleIn(s, env)
	ev := model.Event{Kind: model.PostEdit, SessionID: "s1", Edits: []model.EditedFile{whole(filepath.Join(other, "lib", "c.ex"))}}
	d := handled(t)(s.hook.handle(t.Context(), ev, env))
	if diff := cmp.Diff([]string{"Not checked (credo failed): lib/c.ex"}, d.Context); diff != "" {
		t.Errorf("handle(other project) (-want +got):\n%s", diff)
	}
	s.mix("echo hello")
	if diff := cmp.Diff([]string{"Not checked (no credo report): lib/a.ex"}, handleIn(s, env).Context); diff != "" {
		t.Errorf("handle(other reason) (-want +got):\n%s", diff)
	}
}

// TestOneLineNamesTheFilesOfAReason: the files of one call that share a reason share the line.
func TestOneLineNamesTheFilesOfAReason(t *testing.T) {
	s := newSandbox(t)
	s.mix("exit 1")
	first, second := twoFiles(t, s)
	d := s.handle(model.PostEdit, first, second, first)
	if diff := cmp.Diff([]string{"Not checked (credo failed): lib/a.ex, lib/b.ex"}, d.Context); diff != "" {
		t.Errorf("handle(two failing files) (-want +got):\n%s", diff)
	}
}

// TestEveryFileAfterTheBudgetIsNamed: the files the call never reached are named too, and logged
// once as before.
func TestEveryFileAfterTheBudgetIsNamed(t *testing.T) {
	s := newSandbox(t)
	c := useClock(s)
	first, second := twoFiles(t, s)
	third := filepath.Join(s.root, "lib", "c.ex")
	if err := os.WriteFile(third, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stubRun(s, func(context.Context, string, string, time.Duration, mixrun.Command) ([]credoIssue, error) {
		c.t = c.t.Add(80 * time.Second)
		return nil, nil
	})
	d := s.handle(model.PostEdit, first, second, whole(third))
	if diff := cmp.Diff([]string{"Not checked (hook time budget): lib/b.ex, lib/c.ex"}, d.Context); diff != "" {
		t.Errorf("handle (-want +got):\n%s", diff)
	}
	if e := s.logEntries(t); len(e) != 2 {
		t.Errorf("log = %v, want the check of a.ex and one skipped record", e)
	}
}

// TestQueuedAgainIsNotTold: a file that waits in the queue is checked later, so nothing is said.
func TestQueuedAgainIsNotTold(t *testing.T) {
	t.Run("lock busy", func(t *testing.T) {
		s := newSandbox(t)
		shrink(s, 3*time.Second, time.Second)
		holdLock(t, s)
		if diff := cmp.Diff(model.Decision{}, handleIn(s, model.HookEnv{})); diff != "" {
			t.Errorf("handle (-want +got):\n%s", diff)
		}
	})
	t.Run("drained file whose lookup fails", func(t *testing.T) {
		s := newSandbox(t)
		b := filepath.Join(s.root, "lib", "b.ex")
		fill(t, s, b)
		s.hook.lookup = func(_ context.Context, _ string, f model.EditedFile, _ time.Duration) (map[int]bool, bool, error) {
			if f.Path == b {
				return nil, false, changes.ErrTimeout
			}
			return nil, true, nil
		}
		if diff := cmp.Diff(model.Decision{}, handleIn(s, model.HookEnv{})); diff != "" {
			t.Errorf("handle (-want +got):\n%s", diff)
		}
	})
	t.Run("drain cut by the budget", func(t *testing.T) {
		s := newSandbox(t)
		recordRuns(s, useClock(s), 80*time.Second)
		fill(t, s, filepath.Join(s.root, "lib", "b.ex"))
		d := handleIn(s, model.HookEnv{})
		if len(d.Context) != 1 || strings.Contains(d.Context[0], "Not checked") {
			t.Errorf("handle = %v, want the issue of a.ex alone", d)
		}
	})
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, s *sandbox)
	}{
		{"mise fails, the queue holds the file", func(t *testing.T, s *sandbox) {
			script(t, filepath.Join(s.bin, "mise"), managed+"[ \"$1\" = which ] && exit 1\nexit 0")
		}},
		{"no time to run, the queue holds the file", func(_ *testing.T, s *sandbox) {
			c := useClock(s)
			s.hook.lookup = func(context.Context, string, model.EditedFile, time.Duration) (map[int]bool, bool, error) {
				c.t = c.t.Add(totalBudget - margin - 500*time.Millisecond)
				return nil, true, nil
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			tc.setup(t, s)
			fill(t, s, s.target)
			lock := func(context.Context, string) (func(), bool, error) { return func() {}, false, nil }
			first := true
			s.hook.acquire = func(ctx context.Context, path string) (func(), bool, error) {
				if first { // busy once: the file is queued, then the lock is free
					first = false
					return lock(ctx, path)
				}
				return projlock.Acquire(ctx, path)
			}
			if diff := cmp.Diff(model.Decision{}, handleIn(s, model.HookEnv{})); diff != "" {
				t.Errorf("handle (-want +got):\n%s", diff)
			}
		})
	}
}

// busyOnce makes the first attempt on the project lock find it busy: the file is queued, the lock
// is then free and the run checks its own queued file.
func busyOnce(s *sandbox) {
	first := true
	s.hook.acquire = func(ctx context.Context, path string) (func(), bool, error) {
		if first {
			first = false
			return func() {}, false, nil
		}
		return projlock.Acquire(ctx, path)
	}
}

// TestAQueuedFilesOwnRunThatStaysQueuedIsNotTold: the run of a file the queue holds ends without
// taking it from the queue (no time left, a signal, an unreadable queue), so a later run checks it.
func TestAQueuedFilesOwnRunThatStaysQueuedIsNotTold(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(t *testing.T, s *sandbox, c *fakeClock, cancel context.CancelFunc) error
	}{
		{"timed out, no time left", func(_ *testing.T, _ *sandbox, c *fakeClock, _ context.CancelFunc) error {
			c.t = c.t.Add(totalBudget)
			return errTimeout
		}},
		{"failed, no time left", func(_ *testing.T, _ *sandbox, c *fakeClock, _ context.CancelFunc) error {
			c.t = c.t.Add(totalBudget)
			return errFailed
		}},
		{"ended by a signal", func(_ *testing.T, _ *sandbox, _ *fakeClock, cancel context.CancelFunc) error {
			cancel()
			return errTimeout
		}},
		{"the queue cannot be read", func(t *testing.T, s *sandbox, _ *fakeClock, _ context.CancelFunc) error {
			// a line too long for the queue's reader: the drain fails and empties nothing
			if err := projlock.Enqueue(t.Context(), queueOf(s), strings.Repeat("x", 1<<17)); err != nil {
				t.Error(err)
			}
			return errTimeout
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			c := useClock(s)
			busyOnce(s)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stubRun(s, func(context.Context, string, string, time.Duration, mixrun.Command) ([]credoIssue, error) {
				return nil, tc.end(t, s, c, cancel)
			})
			ev := model.Event{Kind: model.PostEdit, SessionID: "s1", Edits: []model.EditedFile{whole(s.target)}}
			d := handled(t)(s.hook.handle(ctx, ev, model.HookEnv{}))
			if diff := cmp.Diff(model.Decision{}, d); diff != "" {
				t.Errorf("handle (-want +got):\n%s", diff)
			}
			if q := queued(t, s); !slices.Contains(q, s.target) {
				t.Errorf("queue holds %d lines, want %s among them", len(q), s.target)
			}
		})
	}
}

// TestAQueuedFilesOwnRunThatLeavesTheQueueIsTold: with time left the run drains the queue, so its
// own file is gone from it and is named, however the drain ends after that.
func TestAQueuedFilesOwnRunThatLeavesTheQueueIsTold(t *testing.T) {
	for _, tc := range []struct {
		name   string
		others []string                                     // queued beside the edited file
		drain  func(t *testing.T, s *sandbox, c *fakeClock) // what each drained file's run does
	}{
		{"nothing else queued", nil, nil},
		{"the drained file uses up the time", []string{"b.ex"}, func(_ *testing.T, _ *sandbox, c *fakeClock) {
			c.t = c.t.Add(totalBudget)
		}},
		{"the time ends between two drained files", []string{"b.ex", "c.ex"}, func(_ *testing.T, _ *sandbox, c *fakeClock) {
			c.t = c.t.Add(totalBudget)
		}},
		{"the queue cannot be read the second time", []string{"b.ex"}, func(t *testing.T, s *sandbox, _ *fakeClock) {
			if err := projlock.Enqueue(t.Context(), queueOf(s), strings.Repeat("x", 1<<17)); err != nil {
				t.Error(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			c := useClock(s)
			busyOnce(s)
			for _, f := range tc.others {
				fill(t, s, filepath.Join(s.root, "lib", f))
			}
			stubRun(s, func(_ context.Context, _, rel string, _ time.Duration, _ mixrun.Command) ([]credoIssue, error) {
				if rel == "lib/a.ex" {
					return nil, errTimeout
				}
				tc.drain(t, s, c)
				return nil, nil
			})
			want := model.Decision{Context: []string{"Not checked (time): lib/a.ex"}}
			if diff := cmp.Diff(want, handleIn(s, model.HookEnv{})); diff != "" {
				t.Errorf("handle (-want +got):\n%s", diff)
			}
		})
	}
}

// TestFailedQueuedFileIsTold: a drained file whose own run fails or times out leaves the queue,
// and is named.
func TestFailedQueuedFileIsTold(t *testing.T) {
	for _, tc := range []struct {
		reason string
		err    error
	}{{"credo failed", errFailed}, {"time", errTimeout}} {
		t.Run(tc.reason, func(t *testing.T) {
			s := newSandbox(t)
			fill(t, s, filepath.Join(s.root, "lib", "b.ex"))
			stubRun(s, func(_ context.Context, _, rel string, _ time.Duration, _ mixrun.Command) ([]credoIssue, error) {
				if rel == "lib/b.ex" {
					return nil, tc.err
				}
				return nil, nil
			})
			d := handleIn(s, model.HookEnv{})
			if diff := cmp.Diff(model.Decision{Context: []string{"Not checked (" + tc.reason + "): lib/b.ex"}}, d); diff != "" {
				t.Errorf("handle (-want +got):\n%s", diff)
			}
			if q := queued(t, s); len(q) != 0 {
				t.Errorf("queue = %v, want empty", q)
			}
		})
	}
}

// TestAFileThatCannotBeQueuedAgainIsTold: a drained file that cannot go back into the queue is
// lost, so it is named.
func TestAFileThatCannotBeQueuedAgainIsTold(t *testing.T) {
	s := newSandbox(t)
	b := filepath.Join(s.root, "lib", "b.ex")
	fill(t, s, b)
	s.hook.lookup = func(_ context.Context, _ string, f model.EditedFile, _ time.Duration) (map[int]bool, bool, error) {
		if f.Path != b {
			return nil, true, nil
		}
		if err := os.Remove(queueOf(s)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		if err := os.Mkdir(queueOf(s), 0o755); err != nil {
			t.Fatal(err)
		}
		return nil, false, changes.ErrTimeout
	}
	d := handleIn(s, model.HookEnv{})
	if diff := cmp.Diff([]string{"Not checked (queue not writable): lib/b.ex"}, d.Context); diff != "" {
		t.Errorf("handle (-want +got):\n%s", diff)
	}
}

func TestNoticeNeverBlocks(t *testing.T) {
	s := newSandbox(t)
	first, second := twoFiles(t, s)
	stubRun(s, func(_ context.Context, _, rel string, _ time.Duration, _ mixrun.Command) ([]credoIssue, error) {
		if rel == "lib/a.ex" {
			return nil, errFailed
		}
		return []credoIssue{issue("NoSystemClock", 1, "clock")}, nil
	})
	d := s.handle(model.PostEdit, first, second)
	if len(d.Block) != 1 || strings.Contains(d.Block[0], "Not checked") {
		t.Errorf("block = %v, want the issue alone", d.Block)
	}
	if diff := cmp.Diff([]string{"Not checked (credo failed): lib/a.ex"}, d.Context); diff != "" {
		t.Errorf("context (-want +got):\n%s", diff)
	}
}

// TestFindingsKeepTheirRoom: the findings of a later file come first in the room; a notice that
// no longer fits is not sent and not counted as told.
func TestFindingsKeepTheirRoom(t *testing.T) {
	s := newSandbox(t)
	first, second := twoFiles(t, s)
	stubRun(s, func(_ context.Context, _, rel string, _ time.Duration, _ mixrun.Command) ([]credoIssue, error) {
		if rel == "lib/a.ex" {
			return nil, errFailed
		}
		return []credoIssue{issue("Other", 1, "m")}, nil
	})
	b := model.Budget{Unit: model.Bytes, Max: 10_000}
	finding := advisoryPrefix + "lib/b.ex:1: [Other] m"
	line := "Not checked (credo failed): lib/a.ex"
	env := model.HookEnv{DataDir: t.TempDir(), Budget: b, Room: len(finding) + len(pieceSeparator) + len(line) - 1}
	ev := model.Event{Kind: model.PostEdit, SessionID: "s1", Edits: []model.EditedFile{first, second}}
	d := handled(t)(s.hook.handle(t.Context(), ev, env))
	if diff := cmp.Diff(model.Decision{Context: []string{finding}}, d); diff != "" {
		t.Errorf("handle(one byte short) (-want +got):\n%s", diff)
	}
	env.Room = len(line)
	ev.Edits = []model.EditedFile{first}
	d = handled(t)(s.hook.handle(t.Context(), ev, env))
	if diff := cmp.Diff([]string{line}, d.Context); diff != "" {
		t.Errorf("handle(room for the line) (-want +got):\n%s", diff)
	}
}

// TestTwoNoticesShareTheRoom: the second line has the room the first left.
func TestTwoNoticesShareTheRoom(t *testing.T) {
	s := newSandbox(t)
	first, second := twoFiles(t, s)
	stubRun(s, func(_ context.Context, _, rel string, _ time.Duration, _ mixrun.Command) ([]credoIssue, error) {
		if rel == "lib/a.ex" {
			return nil, errFailed
		}
		return nil, errNoReport
	})
	lines := []string{"Not checked (credo failed): lib/a.ex", "Not checked (no credo report): lib/b.ex"}
	room := len(lines[0]) + len(pieceSeparator) + len(lines[1])
	ev := model.Event{Kind: model.PostEdit, Edits: []model.EditedFile{first, second}}
	for _, tc := range []struct {
		room int
		want []string
	}{{room, lines}, {room - 1, lines[:1]}} {
		env := model.HookEnv{Budget: model.Budget{Unit: model.Bytes, Max: 10_000}, Room: tc.room}
		d := handled(t)(s.hook.handle(t.Context(), ev, env))
		if diff := cmp.Diff(tc.want, d.Context); diff != "" {
			t.Errorf("room %d (-want +got):\n%s", tc.room, diff)
		}
	}
}

// TestACancelledRunIsToldButNotRecorded: after a signal the harness may drop the output.
func TestACancelledRunIsToldButNotRecorded(t *testing.T) {
	s := newSandbox(t)
	env := model.HookEnv{DataDir: t.TempDir()}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stubRun(s, func(context.Context, string, string, time.Duration, mixrun.Command) ([]credoIssue, error) {
		cancel()
		return nil, errTimeout
	})
	ev := model.Event{Kind: model.PostEdit, SessionID: "s1", Edits: []model.EditedFile{whole(s.target)}}
	want := []string{"Not checked (time): lib/a.ex"}
	if diff := cmp.Diff(want, handled(t)(s.hook.handle(ctx, ev, env)).Context); diff != "" {
		t.Errorf("handle(cancelled) (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(want, handleIn(s, env).Context); diff != "" {
		t.Errorf("handle after the cancel (-want +got):\n%s", diff)
	}
}

// TestFailedLookupIsTriedOncePerCall: each edited file of a call drains the queue; a file whose
// lookup failed waits for the next call.
func TestFailedLookupIsTriedOncePerCall(t *testing.T) {
	s := newSandbox(t)
	first, second := twoFiles(t, s)
	c := filepath.Join(s.root, "lib", "c.ex")
	fill(t, s, c)
	tried := 0
	s.hook.lookup = func(_ context.Context, _ string, f model.EditedFile, _ time.Duration) (map[int]bool, bool, error) {
		if f.Path == c {
			tried++
			return nil, false, changes.ErrTimeout
		}
		return nil, true, nil
	}
	s.handle(model.PostEdit, first, second)
	if tried != 1 {
		t.Errorf("lookups of the queued file = %d, want 1", tried)
	}
	if got := queued(t, s); !slices.Equal(got, []string{c}) {
		t.Errorf("queue after the call = %v, want %v", got, []string{c})
	}
}

// TestAFailedLookupIsQueuedAgainAfterAHandlerError: a call that ends in an error still puts the
// file back.
func TestAFailedLookupIsQueuedAgainAfterAHandlerError(t *testing.T) {
	s := newSandbox(t)
	first, second := twoFiles(t, s)
	c := filepath.Join(s.root, "lib", "c.ex")
	fill(t, s, c)
	s.hook.lookup = func(_ context.Context, _ string, f model.EditedFile, _ time.Duration) (map[int]bool, bool, error) {
		if f.Path == c {
			return nil, false, changes.ErrTimeout
		}
		return nil, true, nil
	}
	stubRun(s, func(_ context.Context, _, rel string, _ time.Duration, _ mixrun.Command) ([]credoIssue, error) {
		if rel == "lib/b.ex" {
			return nil, errIssueNotObject
		}
		return nil, nil
	})
	if _, err := s.handleErr(model.PostEdit, first, second); err == nil {
		t.Fatal("handle = nil error, want errIssueNotObject")
	}
	if got := queued(t, s); !slices.Equal(got, []string{c}) {
		t.Errorf("queue after the error = %v, want %v", got, []string{c})
	}
}

// TestAMiseLookupThatASignalEndedIsToldAsTime: the line for the edited file, nothing for one the
// queue holds.
func TestAMiseLookupThatASignalEndedIsToldAsTime(t *testing.T) {
	for _, tc := range []struct {
		name   string
		queued bool
		want   model.Decision
	}{
		{"the edited file", false, model.Decision{Context: []string{"Not checked (time): lib/a.ex"}}},
		{"the queue holds the file", true, model.Decision{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			started := filepath.Join(s.root, "mise.started")
			script(t, filepath.Join(s.bin, "mise"), "echo up > '"+started+"'\nexec sleep 5")
			if tc.queued {
				fill(t, s, s.target)
				first := true
				s.hook.acquire = func(ctx context.Context, path string) (func(), bool, error) {
					if first { // busy once: the file is queued, then the lock is free
						first = false
						return func() {}, false, nil
					}
					return projlock.Acquire(ctx, path)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go proctreetest.CancelOnMarker(started, cancel)
			ev := model.Event{Kind: model.PostEdit, Edits: []model.EditedFile{whole(s.target)}}
			d := handled(t)(s.hook.handle(ctx, ev, model.HookEnv{}))
			if diff := cmp.Diff(tc.want, d); diff != "" {
				t.Errorf("handle (-want +got):\n%s", diff)
			}
		})
	}
}

// TestAFileQueuedAgainElsewhereIsNotTriedTwice: another run queues the file whose lookup failed
// while this call goes on; the call still tries it once.
func TestAFileQueuedAgainElsewhereIsNotTriedTwice(t *testing.T) {
	s := newSandbox(t)
	first, second := twoFiles(t, s)
	c := filepath.Join(s.root, "lib", "c.ex")
	fill(t, s, c)
	tried := 0
	s.hook.lookup = func(_ context.Context, _ string, f model.EditedFile, _ time.Duration) (map[int]bool, bool, error) {
		if f.Path == c {
			tried++
			return nil, false, changes.ErrTimeout
		}
		return nil, true, nil
	}
	stubRun(s, func(_ context.Context, _, rel string, _ time.Duration, _ mixrun.Command) ([]credoIssue, error) {
		if rel == "lib/b.ex" {
			fill(t, s, c)
		}
		return nil, nil
	})
	s.handle(model.PostEdit, first, second)
	if tried != 1 {
		t.Errorf("lookups of the queued file = %d, want 1", tried)
	}
}

// TestExplainSaysWhatWouldNotBeChecked: explain names the same decisions the hook takes.
func TestExplainSaysWhatWouldNotBeChecked(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, s *sandbox)
		want  string
	}{
		{"lookup", func(t *testing.T, s *sandbox) {
			if err := os.WriteFile(s.target, []byte{0xff, 0xfe, 0x00}, 0o644); err != nil {
				t.Fatal(err)
			}
		}, "decision: not checked, told once per agent of a session: the changed lines cannot be read"},
		{"mise", func(t *testing.T, s *sandbox) {
			script(t, filepath.Join(s.bin, "mise"), managed+"[ \"$1\" = which ] && exit 1\nexit 0")
		}, "decision: not checked, told once per agent of a session: mise cannot resolve mix"},
		{"run", func(*testing.T, *sandbox) {}, "a file Credo does not check is told as Not checked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			tc.setup(t, s)
			rep := explain.New()
			ev := model.Event{Kind: model.PostEdit, Edits: []model.EditedFile{whole(s.target)}}
			handled(t)(s.hook.handle(t.Context(), ev, model.HookEnv{Explain: rep}))
			if got := rep.String(); !strings.Contains(got, tc.want) {
				t.Errorf("explain = %q, want it to contain %q", got, tc.want)
			}
		})
	}
}
