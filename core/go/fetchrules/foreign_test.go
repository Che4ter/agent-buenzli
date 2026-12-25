package fetchrules

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
)

// userRepo is a repository of a user with the branches base (checked out in dir), topic (checked out
// in the linked worktree wt), main and work.
type userRepo struct {
	dir, wt string
}

func newUserRepo(t *testing.T) userRepo {
	t.Helper()
	top := t.TempDir()
	u := userRepo{dir: filepath.Join(top, "user"), wt: filepath.Join(top, "wt")}
	if err := os.Mkdir(u.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	putFile(t, filepath.Join(u.dir, "own.txt"), "own\n")
	mustGit(t, u.dir, "init", "-q", "-b", "base")
	mustGit(t, u.dir, "add", "-A")
	mustGit(t, u.dir, "commit", "-q", "-m", "own")
	mustGit(t, u.dir, "branch", "main")
	mustGit(t, u.dir, "branch", "work")
	mustGit(t, u.dir, "worktree", "add", "-q", "-b", "topic", u.wt)
	return u
}

func putFile(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// userState is what a git call in a foreign repository must leave as it is.
type userState struct {
	Refs, Objects, Shallow, Index, WorktreeIndex string
}

// state reads the user's repository. It must run without the variables of a hook.
func (u userRepo) state(t *testing.T) userState {
	t.Helper()
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(u.dir, ".git", filepath.FromSlash(name)))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(data)
	}
	return userState{
		Refs:          mustGit(t, u.dir, "for-each-ref"),
		Objects:       mustGit(t, u.dir, "count-objects", "-v"),
		Shallow:       read("shallow"),
		Index:         read("index"),
		WorktreeIndex: read("worktrees/wt/index"),
	}
}

// inHook runs fn in the working folder dir with the variables vars, as a git hook runs.
func inHook(t *testing.T, dir string, vars map[string]string, fn func(t *testing.T)) {
	t.Helper()
	t.Run("hook", func(t *testing.T) {
		t.Chdir(dir)
		for k, v := range vars {
			t.Setenv(k, v)
		}
		fn(t)
	})
}

// worktreeHook is what git 2.56 sets for a pre-commit hook of `git commit` in the linked worktree.
func (u userRepo) worktreeHook() map[string]string {
	admin := filepath.Join(u.dir, ".git", "worktrees", "wt")
	return map[string]string{"GIT_DIR": admin, "GIT_INDEX_FILE": filepath.Join(admin, "index"), "GIT_PREFIX": ""}
}

// commitAllHook is what git 2.56 sets for a pre-commit hook of `git commit -am` in the clone: no
// GIT_DIR, and the locked index the commit is made from.
func (u userRepo) commitAllHook(t *testing.T) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(u.dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(u.dir, ".git", "index.lock")
	putFile(t, lock, string(data))
	return map[string]string{"GIT_INDEX_FILE": lock, "GIT_PREFIX": ""}
}

// TestFetchInHookLeavesUserRepository: fetch-rules in a git hook reads the playbook and leaves the
// user's repository alone, although the hook's variables name that repository.
func TestFetchInHookLeavesUserRepository(t *testing.T) {
	gitEnvForTest(t)
	find := func(t *testing.T, playbook, ref, want string) {
		t.Helper()
		_, sha, err := locatePaths(t.Context(), origin{root: t.TempDir(), repo: playbook, ref: ref}, []string{"core"}, nil, io.Discard)
		if err != nil || sha != want {
			t.Errorf("locatePaths(ref %s) = %q, %v, want %q", ref, sha, err, want)
		}
	}
	unchanged := func(t *testing.T, u userRepo, before userState) {
		t.Helper()
		if diff := cmp.Diff(before, u.state(t)); diff != "" {
			t.Errorf("the user's repository changed (-before +after):\n%s", diff)
		}
	}

	t.Run("linked worktree, empty cache", func(t *testing.T) {
		cacheEnv(t)
		u := newUserRepo(t)
		playbook, sha := tinyRepo(t)
		before := u.state(t)
		inHook(t, u.wt, u.worktreeHook(), func(t *testing.T) { find(t, playbook, sha, sha) })
		unchanged(t, u, before)
	})

	t.Run("linked worktree, fetch by sha fails", func(t *testing.T) {
		cacheEnv(t)
		u := newUserRepo(t)
		playbook, sha := tinyRepo(t)
		// protocol v0 refuses a commit that is no branch tip, so the fallback runs
		mustGit(t, playbook, "commit", "-q", "--allow-empty", "-m", "tip")
		mustGit(t, playbook, "branch", "work")
		before := u.state(t)
		log := filepath.Join(t.TempDir(), "fetches")
		vars := u.worktreeHook()
		vars["GIT_CONFIG_COUNT"], vars["GIT_CONFIG_KEY_0"], vars["GIT_CONFIG_VALUE_0"] = "1", "protocol.version", "0"
		inHook(t, u.wt, vars, func(t *testing.T) {
			fakegit.Install(t, fakegit.Rule{Sub: "fetch", Log: log})
			find(t, playbook, sha, sha)
		})
		unchanged(t, u, before)
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		fetches := strings.Split(strings.TrimSpace(string(data)), "\n")
		if len(fetches) != 2 || !strings.Contains(fetches[1], "+refs/heads/*:refs/buenzli/heads/*") || !strings.Contains(fetches[1], "+refs/tags/*:refs/buenzli/tags/*") {
			t.Errorf("git fetch calls = %q, want one by sha, then the fallback into refs/buenzli", fetches)
		}
	})

	t.Run("linked worktree, BUENZLI_CHECKOUT", func(t *testing.T) {
		u := newUserRepo(t)
		playbook, sha := tinyRepo(t)
		mustGit(t, playbook, "tag", "v1")
		before := u.state(t)
		vars := u.worktreeHook()
		vars["BUENZLI_CHECKOUT"] = playbook
		inHook(t, u.wt, vars, func(t *testing.T) { find(t, playbook, "v1", sha) })
		unchanged(t, u, before)
	})

	t.Run("clone, commit -am, BUENZLI_CHECKOUT", func(t *testing.T) {
		u := newUserRepo(t)
		playbook, _ := tinyRepo(t)
		if err := os.Mkdir(filepath.Join(playbook, "core", "rules"), 0o755); err != nil {
			t.Fatal(err)
		}
		putFile(t, filepath.Join(playbook, "core", "rules", "core-x.md"), "x\n")
		mustGit(t, playbook, "add", "-A")
		mustGit(t, playbook, "commit", "-q", "-m", "rules")
		sha := mustGit(t, playbook, "rev-parse", "HEAD")
		before := u.state(t)
		vars := u.commitAllHook(t)
		vars["BUENZLI_CHECKOUT"] = playbook
		inHook(t, u.dir, vars, func(t *testing.T) { find(t, playbook, sha, sha) })
		unchanged(t, u, before)
	})
}
