package refreshtest

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// changedKeys are the snapshot keys whose value differs, or that only one side has.
func changedKeys(before, after map[string]string) []string {
	all := maps.Clone(before)
	maps.Copy(all, after)
	var out []string
	for _, k := range slices.Sorted(maps.Keys(all)) {
		b, inBefore := before[k]
		a, inAfter := after[k]
		if inBefore != inAfter || a != b {
			out = append(out, k)
		}
	}
	return out
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFixtureHoldsEveryKind(t *testing.T) {
	repo := Fixture(t)
	status := Git(t, repo, "status", "--porcelain", "--ignored")
	for _, want := range []string{"M  staged.txt", " M unstaged.txt", "?? untracked.txt", "!! ignored.txt"} {
		if !strings.Contains(status, want) {
			t.Errorf("status lacks %q:\n%s", want, status)
		}
	}
	if got := strings.Count(Git(t, repo, "stash", "list"), "\n"); got != 2 {
		t.Errorf("stash entries = %d, want 2", got)
	}
	if got := strings.Count(Git(t, repo, "worktree", "list"), "\n"); got != 2 {
		t.Errorf("worktrees = %d, want 2", got)
	}
}

// One change of each kind, each reported under its own key.
func TestSnapshotSeesAChange(t *testing.T) {
	git := func(args ...string) func(*testing.T, string) {
		return func(t *testing.T, repo string) { t.Helper(); Git(t, repo, args...) }
	}
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, string) // before the first snapshot
		change  func(*testing.T, string)
		want    string
	}{
		{"a new ref", nil, git("branch", "new"), "ref refs/heads/new"},
		{"HEAD of a detached checkout", git("checkout", "-q", "--detach"), git("update-ref", "--no-deref", "HEAD", "HEAD~1"), "head"},
		{"the current branch", nil, git("symbolic-ref", "HEAD", "refs/heads/other"), "branch"},
		{"only the index", nil, git("update-index", "--assume-unchanged", "committed.txt"), "index"},
		{"an older stash entry", nil, git("stash", "drop", "-q", "stash@{1}"), "stash"},
		{"the reflog of HEAD", nil, func(t *testing.T, repo string) {
			t.Helper()
			Git(t, repo, "symbolic-ref", "-m", "away and back", "HEAD", "refs/heads/other")
			Git(t, repo, "symbolic-ref", "-m", "away and back", "HEAD", "refs/heads/main")
		}, "reflog"},
		{"only the status", nil, func(t *testing.T, repo string) {
			t.Helper()
			write(t, filepath.Join(repo, ".git", "info", "exclude"), "untracked.txt\n")
		}, "status"},
		{"the bytes of an ignored file", nil, func(t *testing.T, repo string) {
			t.Helper()
			write(t, filepath.Join(repo, "ignored.txt"), "other\n")
		}, "file ignored.txt"},
		{"a new empty folder", nil, func(t *testing.T, repo string) {
			t.Helper()
			if err := os.Mkdir(filepath.Join(repo, "empty"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "file empty"},
		{"a removed file", nil, func(t *testing.T, repo string) {
			t.Helper()
			if err := os.Remove(filepath.Join(repo, "untracked.txt")); err != nil {
				t.Fatal(err)
			}
		}, "file untracked.txt"},
		{"the mode of a file", nil, func(t *testing.T, repo string) {
			t.Helper()
			if runtime.GOOS == "windows" {
				t.Skip("no mode bits")
			}
			if err := os.Chmod(filepath.Join(repo, "untracked.txt"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "file untracked.txt"},
		{"the target of a link", func(t *testing.T, repo string) {
			t.Helper()
			if err := os.Symlink("committed.txt", filepath.Join(repo, "link")); err != nil {
				t.Skipf("no symlinks: %v", err)
			}
		}, func(t *testing.T, repo string) {
			t.Helper()
			link := filepath.Join(repo, "link")
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("staged.txt", link); err != nil {
				t.Fatal(err)
			}
		}, "file link"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := Fixture(t)
			if tc.prepare != nil {
				tc.prepare(t, repo)
			}
			before := Snapshot(t, repo)
			tc.change(t, repo)
			if got := changedKeys(before, Snapshot(t, repo)); !slices.Contains(got, tc.want) {
				t.Errorf("changed keys = %q, want %q among them", got, tc.want)
			}
		})
	}
}

// Taking a snapshot changes nothing, also when a file only got a new time (git status would write
// that into the index).
func TestSnapshotIsStable(t *testing.T) {
	repo := Fixture(t)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(repo, "committed.txt"), later, later); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(Snapshot(t, repo), Snapshot(t, repo)); diff != "" {
		t.Errorf("two snapshots differ (-first +second):\n%s", diff)
	}
}

func TestSnapshotOfALinkedWorktree(t *testing.T) {
	repo := Fixture(t)
	linked := filepath.Join(filepath.Dir(repo), "linked")
	before := Snapshot(t, linked)
	if before["index"] == "" {
		t.Error("no index bytes of the linked worktree")
	}
	Git(t, linked, "rm", "-q", "--cached", "committed.txt")
	if got := changedKeys(before, Snapshot(t, linked)); !slices.Contains(got, "index") {
		t.Errorf("changed keys = %q, want index among them", got)
	}
}

func TestSnapshotLeavesGitsFolderOut(t *testing.T) {
	repo := Fixture(t)
	for name, top := range map[string]string{"the repository": repo, "a linked worktree": filepath.Join(filepath.Dir(repo), "linked")} {
		t.Run(name, func(t *testing.T) {
			for key := range Snapshot(t, top) {
				if key == "file .git" || strings.HasPrefix(key, "file .git/") {
					t.Errorf("snapshot holds %q, want nothing of .git", key)
				}
			}
		})
	}
}

// The fixture's Git reads no config of the machine, and a hook's variables name no other repository.
func TestFixtureGitIsIsolated(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	write(t, outside, "[test]\n\tmarker = 1\n")
	t.Setenv("GIT_CONFIG_GLOBAL", outside)
	t.Setenv("GIT_CONFIG_SYSTEM", outside)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
	repo, other := Fixture(t), Fixture(t)
	if got := Git(t, repo, "config", "--list"); strings.Contains(got, "test.marker") {
		t.Errorf("config of the fixture holds a setting from outside:\n%s", got)
	}
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	got := filepath.Clean(strings.TrimSpace(Git(t, repo, "rev-parse", "--absolute-git-dir")))
	want, err := filepath.EvalSymlinks(filepath.Join(repo, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("git dir = %q, want %q", got, want)
	}
}

// failureRecorder is a testing.TB that records Fatalf in place of ending the test.
type failureRecorder struct {
	testing.TB
	failure string
}

func (r *failureRecorder) Fatalf(format string, args ...any) {
	r.failure = fmt.Sprintf(format, args...)
}

func TestGitEndsTheTestOnAFailure(t *testing.T) {
	repo := Fixture(t)
	r := &failureRecorder{TB: t}
	Git(r, repo, "rev-parse", "--verify", "no-such-ref")
	if !strings.HasPrefix(r.failure, "git rev-parse --verify no-such-ref: exit 128") {
		t.Errorf("failure = %q, want git rev-parse ...: exit 128", r.failure)
	}
}

// The helper is for tests: the shipped binary does not link it.
func TestOnlyTestsImportRefreshtest(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on PATH")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, goBin, "list", "-deps", "./core/go/cmd/buenzli")
	cmd.Dir = filepath.Join("..", "..", "..", "..")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	deps := strings.Fields(string(out))
	if !slices.Contains(deps, "github.com/Che4ter/agent-buenzli/core/go/cli") {
		t.Fatalf("go list did not list the binary's packages: %q", deps)
	}
	if slices.Contains(deps, "github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest") {
		t.Error("the buenzli binary imports refreshtest")
	}
}
