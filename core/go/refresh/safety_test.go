package refresh

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
)

// steps are all steps in their order.
var steps = []Step{StepLooked, StepPlanned, StepWorktreeAdded, StepMoved, StepCommitted, StepWorktreeRemoved, StepBranchMade}

func TestStepsInOrder(t *testing.T) {
	p := newProject(t, ".")
	o := p.options()
	var got []Step
	o.After = func(s Step) { got = append(got, s) }
	if _, err := p.run(t, t.Context(), o); err != nil || !slices.Equal(got, steps) {
		t.Errorf("Run = %v with the steps %q, want %q", err, got, steps)
	}
}

// at is an Options.After that calls do after step s.
func at(s Step, do func()) func(Step) {
	return func(passed Step) {
		if passed == s {
			do()
		}
	}
}

// The refresh ends at each step in turn; project.run compares the user's state.
func TestUserStateUnchanged(t *testing.T) {
	for _, step := range steps {
		t.Run("cancel after "+string(step), func(t *testing.T) {
			p := newProject(t, ".")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			o := p.options()
			o.After = at(step, cancel)
			if step == StepLooked || step == StepPlanned {
				o.TempDir = filepath.Join(p.temp, "missing") // not looked at any more
			}
			got, err := p.run(t, ctx, o)
			if step == StepBranchMade {
				if err != nil || got.Branch != branch080 {
					t.Errorf("Run = %+v, %v, want the branch that was made", got, err)
				}
			} else if !errors.Is(err, context.Canceled) {
				t.Errorf("Run = %+v, %v, want context.Canceled", got, err)
			}
		})
	}
	for _, step := range steps[:len(steps)-1] {
		t.Run("panic after "+string(step), func(t *testing.T) {
			p := newProject(t, ".")
			o := p.options()
			o.After = at(step, func() { panic("stop") })
			if _, err := p.run(t, t.Context(), o); err == nil || err.Error() != "panic: stop" {
				t.Errorf("Run = %v, want the panic", err)
			}
		})
	}
}

// tempWorktree is the one temporary worktree of a refresh of p that runs.
func (p project) tempWorktree(t *testing.T) string {
	t.Helper()
	entries, err := os.ReadDir(p.temp)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temp folder = %v, %v, want one entry", entries, err)
	}
	return filepath.Join(p.temp, entries[0].Name(), "wt")
}

// Git's own commands on worktrees fail now and then while another one runs in the same repository:
// `worktree remove` of the last one deletes .git/worktrees, which an `add` has just looked for.
func TestWorktreeCommandThatFailsOnce(t *testing.T) {
	for _, sub := range []string{"add", "remove"} { // the first `git add` is `git worktree add`
		t.Run(sub, func(t *testing.T) {
			p := newProject(t, ".")
			before := refreshtest.Snapshot(t, p.top)
			once := filepath.Join(t.TempDir(), "failed")
			fakegit.Install(t, fakegit.Rule{Sub: sub, Once: once, Exit: 128})
			got, err := p.run(t, t.Context(), p.options())
			if err != nil || got.Branch != branch080 {
				t.Errorf("Run = %+v, %v, want the branch", got, err)
			}
			if _, err := os.Stat(once); err != nil {
				t.Errorf("the call did not fail once: %v", err)
			}
			p.unchanged(t, before, got)
		})
	}
}

// What a step left is damaged, so the next one fails.
func TestErrorAfterEachStep(t *testing.T) {
	breakConfig := func(t *testing.T, p project) {
		t.Helper()
		writeFile(t, filepath.Join(p.tempWorktree(t), projconfig.Name), "ref = \n")
	}
	gitPath := func(t *testing.T, p project, args ...string) string {
		t.Helper()
		return strings.TrimSpace(refreshtest.Git(t, p.tempWorktree(t), append([]string{"rev-parse", "--path-format=absolute"}, args...)...))
	}
	for _, tc := range []struct {
		step   Step
		damage func(*testing.T, project)
		want   string
	}{
		{StepLooked, func(t *testing.T, p project) {
			fakegit.Install(t, fakegit.Rule{Sub: "ls-tree", Exit: 3})
		}, "read the pin: git ls-tree failed"},
		{StepPlanned, func(t *testing.T, p project) {
			if err := os.Remove(filepath.Join(p.temp, "own")); err != nil {
				t.Error(err)
			}
		}, "make a temp folder: "},
		{StepWorktreeAdded, breakConfig, "read buenzli.toml: "},
		{StepMoved, func(t *testing.T, p project) {
			writeFile(t, gitPath(t, p, "--git-path", "index")+".lock", "")
		}, "commit the new rules: git add failed: "},
		{StepCommitted, func(t *testing.T, p project) {
			if err := os.RemoveAll(gitPath(t, p, "--git-dir")); err != nil {
				t.Error(err)
			}
		}, "remove the temporary worktree "},
		// StepWorktreeRemoved: "a branch in the way of the name" in TestFailures
	} {
		t.Run(string(tc.step), func(t *testing.T) {
			p := newProject(t, ".")
			o := p.options()
			if tc.step == StepPlanned {
				o.TempDir = filepath.Join(p.temp, "own")
				if err := os.Mkdir(o.TempDir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			o.After = at(tc.step, func() { tc.damage(t, p) })
			if _, err := p.run(t, t.Context(), o); err == nil || !strings.HasPrefix(err.Error(), tc.want) {
				t.Errorf("Run = %v, want an error that starts with %q", err, tc.want)
			}
		})
	}
}

// A cleanup that failed is an error of its own, so the exit code of a refusal does not hide it.
func TestRefusalWithAFailedCleanup(t *testing.T) {
	p, o := stackProject(t, &fakeMover{pin: "v0.7.0", move: func(m Move) (Moved, error) {
		dir := strings.TrimSpace(refreshtest.Git(t, m.Root, "rev-parse", "--absolute-git-dir"))
		return Moved{}, errors.Join(&Refused{Reason: "not this one"}, os.RemoveAll(dir))
	}})
	_, err := p.run(t, t.Context(), o)
	if err == nil || errors.As(err, new(*Refused)) || !strings.HasPrefix(err.Error(), "not this one; then remove the temporary worktree ") {
		t.Errorf("Run = %v, want both texts and no *Refused", err)
	}
}

// waitFor waits until done, at most a minute.
func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Errorf("no %s after a minute", what)
			return
		}
	}
}

// A cancel that arrives while Git has done its work but still runs does not lose track of it.
func TestCancelDuringAGitCall(t *testing.T) {
	for _, tc := range []struct {
		name, sub string
		done      func(t *testing.T, p project) bool // the work of the call is visible
		branch    bool
	}{
		{"worktree add", "add", func(t *testing.T, p project) bool {
			_, err := os.Stat(filepath.Join(p.top, ".git", "worktrees", "wt", "commondir"))
			return err == nil
		}, false},
		{"update-ref", "update-ref", func(t *testing.T, p project) bool {
			_, err := os.Stat(filepath.Join(p.top, ".git", "refs", "heads", filepath.FromSlash(branch080)))
			return err == nil
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProject(t, ".")
			fakegit.Install(t, fakegit.Rule{Sub: tc.sub, SleepAfter: time.Second})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				waitFor(t, tc.name, func() bool { return tc.done(t, p) || ctx.Err() != nil })
				cancel()
			}()
			got, err := p.run(t, ctx, p.options())
			cancel()
			<-stopped
			if made := err == nil && got.Branch == branch080; made != tc.branch {
				t.Errorf("Run = %+v, %v, want the branch: %v", got, err, tc.branch)
			}
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("Run = %v, want context.Canceled", err)
			}
		})
	}
}

func TestTempFolderIsARelativePathOrALink(t *testing.T) {
	t.Run("relative", func(t *testing.T) {
		p := newProject(t, "apps/shop")
		t.Chdir(filepath.Dir(p.temp))
		o := p.options()
		o.TempDir = filepath.Base(p.temp)
		if got, err := p.run(t, t.Context(), o); err != nil {
			t.Errorf("Run = %+v, %v, want the branch", got, err)
		}
	})
	t.Run("a link", func(t *testing.T) {
		p := newProject(t, ".")
		o := p.options()
		o.TempDir = filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(p.temp, o.TempDir); err != nil {
			t.Skipf("no symlinks: %v", err)
		}
		if got, err := p.run(t, t.Context(), o); err != nil {
			t.Errorf("Run = %+v, %v, want the branch", got, err)
		}
	})
	t.Run("the system's", func(t *testing.T) {
		p := newProject(t, ".")
		for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
			t.Setenv(name, p.temp)
		}
		o := p.options()
		o.TempDir = ""
		o.After = at(StepWorktreeAdded, func() { p.tempWorktree(t) })
		if got, err := p.run(t, t.Context(), o); err != nil {
			t.Errorf("Run = %+v, %v, want the branch", got, err)
		}
	})
}

// Settings of a repository that would change what a new worktree holds or what it leaves behind.
func TestRepositorySettings(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, p project)
	}{
		{"a sparse checkout without the rules", func(t *testing.T, p project) {
			refreshtest.Git(t, p.top, "sparse-checkout", "set", "--no-cone", "/*.toml")
		}},
		{"submodules follow a reset", func(t *testing.T, p project) {
			refreshtest.Git(t, p.top, "-c", "protocol.file.allow=always", "submodule", "add", "-q", p.playbook, "sub")
			refreshtest.Git(t, p.top, "commit", "-q", "-m", "sub")
			refreshtest.Git(t, p.top, "config", "submodule.recurse", "true")
		}},
		{"relative worktree paths", func(t *testing.T, p project) {
			refreshtest.Git(t, p.top, "config", "worktree.useRelativePaths", "true")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProject(t, ".")
			tc.prepare(t, p)
			got, err := p.run(t, t.Context(), p.options())
			if err != nil || len(got.Files) != 4 || got.Notes != nil {
				t.Errorf("Run = %+v, %v, want four files and no note", got, err)
			}
		})
	}
}

// A folder that cannot be removed at first, as when Windows holds a file open.
func TestRemoveAllTriesAgain(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the mode of a folder does not stop its removal here")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "sub")
	writeFile(t, filepath.Join(locked, "file"), "x")
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	opened := time.AfterFunc(200*time.Millisecond, func() {
		if err := os.Chmod(locked, 0o700); err != nil {
			t.Error(err)
		}
	})
	defer opened.Stop()
	if err := removeAll(dir); err != nil {
		t.Errorf("removeAll = %v, want nil once the folder can be removed", err)
	}
}
