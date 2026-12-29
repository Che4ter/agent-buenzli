package vetchanged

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

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
)

// The tests of this file are about what comes late, in another order or from a second agent, and
// about a message without room.

// stepTools is stubTools whose gofmt and vet answer by what happened before.
type stepTools struct {
	stubTools
	onGofmt func(file string) bool
	run     func(mod, ip string) vetRun
}

func (s stepTools) forModule(context.Context, string) (tools, error) { return s, nil }

func (s stepTools) gofmt(ctx context.Context, goroot, file string) (bool, error) {
	if s.onGofmt != nil {
		return s.onGofmt(file), nil
	}
	return s.stubTools.gofmt(ctx, goroot, file)
}

func (s stepTools) vet(_ context.Context, mod, ip string) (vetRun, error) {
	return s.run(mod, ip), nil
}

// gitIn runs git in root without the user's configuration.
func gitIn(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// queued empties the queue and returns what was in it.
func queued(t *testing.T, queue string) []string {
	t.Helper()
	left, err := projlock.Drain(t.Context(), queue)
	if err != nil {
		t.Fatalf("Drain(%s): %v", queue, err)
	}
	return left
}

// put queues files as another run behind a busy lock does.
func put(t *testing.T, queue string, files ...string) {
	t.Helper()
	for _, f := range files {
		if err := projlock.Enqueue(t.Context(), queue, f); err != nil {
			t.Fatal(err)
		}
	}
}

// TestFailedGorootLeavesTheQueue: a run that cannot check anything does not take the files that
// others queued; the run after it checks them.
func TestFailedGorootLeavesTheQueue(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n", "b/b.go": "package b\n"})
	data := t.TempDir()
	put(t, queuePathAt(t, hook{}, data, root), filepath.Join(root, "b", "b.go"))
	env := model.HookEnv{DataDir: data}
	mustHandle(t, hook{tools: stubTools{rootErr: errNoGo}}, edit(root, "a.go"), env)
	var calls []string
	mustHandle(t, hook{tools: stubTools{calls: &calls}}, edit(root, "a.go"), env)
	if !slices.Contains(calls, "vet example.com/m/b") {
		t.Errorf("calls of the next run = %v, want the queued package b checked", calls)
	}
}

// TestUncomparableFileWithAFindingIsTold: vet has a finding in a file of the package that git cannot
// compare with HEAD. The hook cannot tell whether the finding is new, so it names the file, whether
// or not the call edited that file too.
func TestUncomparableFileWithAFindingIsTold(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edits []string
	}{
		{"both files edited", []string{"a.go", "b.go"}},
		{"only the other file edited", []string{"a.go"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := module(t, map[string]string{"a.go": "package m\n", "b.go": "package m\n"})
			gitIn(t, root, "init", "-q")
			gitIn(t, root, "add", "-A")
			failingGit(t, "b.go")
			ev := model.Event{Kind: model.PostEdit, Cwd: root, SessionID: "s1"}
			for _, f := range tc.edits {
				ev.Edits = append(ev.Edits, edit(root, f).Edits...)
			}
			d := mustHandle(t, hook{tools: stubTools{vetOut: vetJSON("b.go:1:1")}}, ev, model.HookEnv{DataDir: t.TempDir()})
			if want := []string{"Not checked (git failed): b.go"}; !slices.Equal(d.Context, want) {
				t.Errorf("handle = %q, want %q", d.Context, want)
			}
		})
	}
}

// TestDeadlineAfterVetIsTold: go vet answers just before the deadline, with a finding in a file whose
// changed lines there is no time left to look up. The finding is lost, so the folder is named.
func TestDeadlineAfterVetIsTold(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n", "b.go": "package m\n"})
	t0 := time.Now()
	late := false
	h := hook{
		tools: stubTools{vetOut: vetJSON("b.go:1:1"), onVet: func(context.Context, string) error { late = true; return nil }},
		clock: func() time.Time {
			if late {
				return t0.Add(time.Hour)
			}
			return t0
		},
	}
	d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()})
	if want := []string{"Not checked (time): ."}; !slices.Equal(d.Context, want) {
		t.Errorf("handle = %q, want %q", d.Context, want)
	}
}

// TestFileCutOffIsCheckedByTheNextRun: a queued file that the deadline cut off is checked and told by
// the next run, and then it is out of the queue.
func TestFileCutOffIsCheckedByTheNextRun(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n", "b/b.go": "package b\n"})
	data := t.TempDir()
	queue := queuePathAt(t, hook{}, data, root)
	put(t, queue, filepath.Join(root, "b", "b.go"))
	env := model.HookEnv{DataDir: data}
	mustHandle(t, hook{tools: stubTools{vetBlocks: true}, total: 300 * time.Millisecond}, edit(root, "a.go"), env)
	d := mustHandle(t, hook{tools: stubTools{vetOut: vetJSON("b/b.go:1:1")}}, edit(root, "a.go"), env)
	if len(d.Context) != 1 || !strings.Contains(d.Context[0], "\n"+filepath.Join("b", "b.go")+":1: ") {
		t.Errorf("handle(next run) = %q, want the finding in b.go", d.Context)
	}
	if left := queued(t, queue); len(left) != 0 {
		t.Errorf("queue = %v, want empty", left)
	}
}

// TestFileMovedWhileTheHolderChecks: a file that was moved, not changed, has no changed lines, also
// when the move comes while a run that has looked for moved files is checking.
func TestFileMovedWhileTheHolderChecks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stage bool // the edited file is staged as new: the run asks git what moved before the move
	}{{"before the run asks what moved", false}, {"after the run asked what moved", true}} {
		t.Run(tc.name, func(t *testing.T) {
			root := module(t, map[string]string{"p/old.go": "package p\n\nfunc one() {}\n\nfunc two() {}\n"})
			gitIn(t, root, "init", "-q")
			gitIn(t, root, "add", "-A")
			gitIn(t, root, "commit", "-q", "-m", "init")
			if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package m\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.stage {
				gitIn(t, root, "add", "a.go")
			}
			data := t.TempDir()
			queue := queuePathAt(t, hook{}, data, root)
			var vetted []string
			h := hook{tools: stepTools{run: func(_, ip string) vetRun {
				vetted = append(vetted, ip)
				if len(vetted) == 1 { // a second agent moves the file and finds the lock busy
					gitIn(t, root, "mv", "p/old.go", "p/new.go")
					put(t, queue, filepath.Join(root, "p", "new.go"))
				}
				return vetRun{stdout: vetJSON("p/new.go:3:1")}
			}}}
			if d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: data}); len(d.Context) != 0 {
				t.Errorf("handle = %q, want silence: no line of the moved file changed", d.Context)
			}
			if left := queued(t, queue); len(left) != 0 {
				t.Errorf("queue = %v, want the moved file taken by the run", left)
			}
		})
	}
}

// TestHolderTellsWhatItsLastCheckFound: a second agent repairs a.go while the first one's run checks
// it. The run checks the file again and finds nothing, so it does not tell the outdated findings.
func TestHolderTellsWhatItsLastCheckFound(t *testing.T) {
	for _, tool := range []string{"gofmt", "go vet"} {
		t.Run(tool, func(t *testing.T) {
			root := module(t, map[string]string{"a.go": "package m\n"})
			data := t.TempDir()
			queue := queuePathAt(t, hook{}, data, root)
			vets, formats := 0, 0
			h := hook{tools: stepTools{
				onGofmt: func(string) bool { formats++; return tool == "gofmt" && formats == 1 },
				run: func(string, string) vetRun {
					vets++
					if vets > 1 {
						return vetRun{stdout: "{}"}
					}
					put(t, queue, filepath.Join(root, "a.go"))
					if tool == "go vet" {
						return vetRun{stdout: vetJSON("a.go:1:1")}
					}
					return vetRun{stdout: "{}"}
				},
			}}
			d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: data})
			if vets != 2 || formats != 2 {
				t.Fatalf("the run checked a.go %d times with vet and %d with gofmt, want 2 and 2", vets, formats)
			}
			if len(d.Context) != 0 {
				t.Errorf("handle = %q, want silence: the last check of a.go found nothing", d.Context)
			}
		})
	}
}

// TestFileMovedWhileAnotherModuleIsChecked: the same, with the move in the next module of the call.
func TestFileMovedWhileAnotherModuleIsChecked(t *testing.T) {
	root := write(t, map[string]string{"a/go.mod": "module example.com/a\n", "a/a.go": "package a\n", "b/go.mod": "module example.com/b\n",
		"b/b.go": "package b\n", "b/p/old.go": "package p\n\nfunc one() {}\n\nfunc two() {}\n"})
	gitIn(t, root, "init", "-q")
	gitIn(t, root, "add", "b/go.mod", "b/p")
	gitIn(t, root, "commit", "-q", "-m", "init")
	gitIn(t, root, "add", "a", "b/b.go") // staged as new: the run asks git at once what moved
	data := t.TempDir()
	queue := queuePathAt(t, hook{}, data, filepath.Join(root, "b"))
	moved := false
	h := hook{tools: stepTools{run: func(mod, _ string) vetRun {
		if !moved {
			moved = true
			gitIn(t, root, "mv", "b/p/old.go", "b/p/new.go")
			put(t, queue, filepath.Join(root, "b", "p", "new.go"))
		}
		if filepath.Base(mod) == "a" {
			return vetRun{stdout: "{}"}
		}
		return vetRun{stdout: vetJSON("p/new.go:3:1")}
	}}}
	ev := edit(root, "a/a.go")
	ev.Edits = append(ev.Edits, edit(root, "b/b.go").Edits...)
	if d := mustHandle(t, h, ev, model.HookEnv{DataDir: data}); len(d.Context) != 0 {
		t.Errorf("handle = %q, want silence: no line of the moved file changed", d.Context)
	}
}

// TestFindingNobodyRepairedStays: a second agent queues another file of the package during the check. The
// second round cannot say whether the finding of the first one is still there, so it is told.
func TestFindingNobodyRepairedStays(t *testing.T) {
	const found = "\na.go:1: fmt.Printf format %d has arg \"x\" of wrong type string"
	for _, tc := range []struct {
		name    string
		second  vetRun
		failGit bool
		late    bool // the deadline passes with the second answer of vet
	}{
		{"dependencies missing", vetRun{stderr: modLookupStderr, code: 1}, false, false},
		{"does not compile", vetRun{stderr: "# example.com/m\nvet: ./b.go:3:2: undefined: x\n", code: 1}, false, false},
		{"its analyzer fails", vetRun{stdout: `{"example.com/m": {"printf": {"error": "boom"}}}`}, false, false},
		{"git cannot compare its file", vetRun{stdout: vetJSON("a.go:1:1")}, true, false},
		{"no time to compare its file", vetRun{stdout: vetJSON("a.go:1:1")}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := module(t, map[string]string{"a.go": "package m\n", "b.go": "package m\n"})
			gitIn(t, root, "init", "-q")
			data := t.TempDir()
			queue := queuePathAt(t, hook{}, data, root)
			rounds, t0, later := 0, time.Now(), time.Duration(0)
			h := hook{clock: func() time.Time { return t0.Add(later) }, tools: stepTools{run: func(string, string) vetRun {
				if rounds++; rounds > 1 {
					if tc.late {
						later = time.Hour
					}
					return tc.second
				}
				put(t, queue, filepath.Join(root, "b.go"))
				if tc.failGit {
					failingGit(t, "a.go")
				}
				return vetRun{stdout: vetJSON("a.go:1:1")}
			}}}
			d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: data})
			if rounds != 2 {
				t.Fatalf("vet ran %d times, want 2", rounds)
			}
			if len(d.Context) != 1 || !strings.Contains(d.Context[0], found) {
				t.Errorf("handle = %q, want the finding of the first round in it", d.Context)
			}
		})
	}
}

// TestFileTakenBackMeanwhileIsNotTold: a second agent takes the change back while the first one's run
// checks the file. Without changed lines the run does not check it again, and tells nothing about it.
func TestFileTakenBackMeanwhileIsNotTold(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	gitIn(t, root, "init", "-q")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "init")
	a := filepath.Join(root, "a.go")
	if err := os.WriteFile(a, []byte("package m\n\n// new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	queue := queuePathAt(t, hook{}, data, root)
	h := hook{tools: stepTools{
		onGofmt: func(string) bool { return true },
		run: func(string, string) vetRun {
			gitIn(t, root, "checkout", "-q", "--", "a.go")
			put(t, queue, a)
			return vetRun{stdout: vetJSON("a.go:3:1")}
		},
	}}
	if d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: data}); len(d.Context) != 0 {
		t.Errorf("handle = %q, want silence: the file has no changed lines any more", d.Context)
	}
}

// TestLockHoldsThroughASymlink: one run at a time per module, also when a second agent reaches the
// module through a symbolic link.
func TestLockHoldsThroughASymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	root := module(t, map[string]string{"a.go": "package m\n"})
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	heldLock(t, data, root)
	for name, dir := range map[string]string{"its own path": root, "a link": link} {
		t.Run(name, func(t *testing.T) {
			var calls []string
			h := hook{wait: 10 * time.Millisecond, tools: stubTools{calls: &calls}}
			mustHandle(t, h, edit(dir, "a.go"), model.HookEnv{DataDir: data})
			if len(calls) != 0 {
				t.Errorf("calls with the module's lock held = %v, want none", calls)
			}
		})
	}
}

// TestFileQueuedThroughASymlinkIsChecked: a file that an agent queued through a link is checked by the
// next run at the module's own path, and the other way round.
func TestFileQueuedThroughASymlinkIsChecked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	root := module(t, map[string]string{"a.go": "package m\n", "b/b.go": "package b\n"})
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	for name, at := range map[string]struct{ queued, next string }{"through the link": {link, root}, "at its own path": {root, link}} {
		t.Run(name, func(t *testing.T) {
			data := t.TempDir()
			put(t, queuePathAt(t, hook{}, data, at.queued), filepath.Join(at.queued, "b", "b.go"))
			var calls []string
			mustHandle(t, hook{tools: stubTools{calls: &calls}}, edit(at.next, "a.go"), model.HookEnv{DataDir: data})
			if !slices.Contains(calls, "gofmt b.go") {
				t.Errorf("calls = %v, want the queued b.go checked", calls)
			}
		})
	}
}

// TestNoticeCutBeforeAFindingIsToldLater: the room holds the finding but not the notice before it.
func TestNoticeCutBeforeAFindingIsToldLater(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	ev := edit(root, "a.go")
	ev.Root = root
	h := hook{tools: stubTools{unformatted: true, vetStderr: modLookupStderr, vetCode: 1}}
	env := model.HookEnv{DataDir: t.TempDir(), Budget: model.Budget{Unit: model.Bytes, Max: 10000}, Room: len(noticeOf) - 1}
	const finding = header + "\na.go is not gofmt-formatted; run gofmt -w a.go"
	if d := mustHandle(t, h, ev, env); !slices.Equal(d.Context, []string{finding}) {
		t.Errorf("handle(room for the finding) = %q, want %q", d.Context, finding)
	}
	env.Room = 10000
	if d := mustHandle(t, h, ev, env); !slices.Equal(d.Context, []string{noticeOf}) {
		t.Errorf("handle(ample room) = %q, want the notice", d.Context)
	}
}

// TestDependencyNoticeKeepsToTheRoom: the message never takes more than its room, which the harness
// cuts, and a notice that does not fit is not recorded as told.
func TestDependencyNoticeKeepsToTheRoom(t *testing.T) {
	b := model.Budget{Unit: model.Bytes, Max: 10000}
	for _, tc := range []struct {
		name        string
		unformatted bool
		room        int
	}{
		{"no room for the notice", false, 20},
		{"room for the notice but not for the header of the findings", true, len(noticeOf) + 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := module(t, map[string]string{"a.go": "package m\n"})
			ev := edit(root, "a.go")
			ev.Root = root
			h := hook{tools: stubTools{unformatted: tc.unformatted, vetStderr: modLookupStderr, vetCode: 1}}
			data := t.TempDir()
			d := mustHandle(t, h, ev, model.HookEnv{DataDir: data, Budget: b, Room: tc.room})
			got := strings.Join(d.Context, "\n\n")
			if n := b.Len(got); n > tc.room {
				t.Errorf("handle(room %d) = %d bytes: %q", tc.room, n, got)
			}
			if tc.room < len(noticeOf) {
				key := []reported.Key{gonotice.Key(root, gonotice.CacheMissing)}
				if left := reported.Open(data, "s1", "").Unseen(t.Context(), key); len(left) != 1 {
					t.Error("the notice that did not fit is recorded as told, want it left for a later run")
				}
			}
		})
	}
}

// TestCountOfAHundredKeepsToTheRoom: the closing count has three digits when a hundred findings are
// left out; the message still keeps to its room.
func TestCountOfAHundredKeepsToTheRoom(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	var posns []string
	for i := range 150 {
		posns = append(posns, fmt.Sprintf("a.go:%d:1", 100+i))
	}
	b := model.Budget{Unit: model.Bytes, Max: 10000}
	line := "\na.go:100: fmt.Printf format %d has arg \"x\" of wrong type string"
	room := len(header) + 2*len(line) + len("\n(NN more not shown)")
	d := mustHandle(t, hook{tools: stubTools{vetOut: vetJSON(posns...)}}, edit(root, "a.go"),
		model.HookEnv{DataDir: t.TempDir(), Budget: b, Room: room})
	if len(d.Context) != 1 || !strings.HasSuffix(d.Context[0], " more not shown)") {
		t.Fatalf("handle = %q, want findings and the count of the rest", d.Context)
	}
	if n := b.Len(d.Context[0]); n > room {
		t.Errorf("handle(room %d) = %d bytes: %q", room, n, d.Context[0])
	}
}
