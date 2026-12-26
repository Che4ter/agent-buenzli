package speccheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/buildinputs"
)

// gateBinary builds the buenzli binary once per test.
func gateBinary(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the pre-commit hook needs sh")
	}
	if err := buildinputs.Read(filepath.Join("..", "..", "..")); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "buenzli")
	cmd := exec.Command("go", "build", "-o", bin, "../cmd/buenzli")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// installGate writes a pre-commit hook that cds into backend and runs the gate there, the shape
// of the line the setup check proposes for a monorepo.
func installGate(t *testing.T, hooksDir string) {
	t.Helper()
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hook := "#!/bin/sh\n(cd backend && \"$GATE_BIN\" spec-check --root \"$PWD\" --staged) || exit 1\n"
	if err := os.WriteFile(filepath.Join(hooksDir, "pre-commit"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
}

func commitIn(t *testing.T, dir, bin string, args ...string) (string, error) {
	t.Helper()
	hermeticGit(t)
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q"}, args...)...)
	cmd.Env = append(os.Environ(), "GATE_BIN="+bin)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mixedBackendCommit(t *testing.T, wt string) {
	t.Helper()
	put(t, wt, "backend/docs/specs/a.md", okSpec)
	put(t, wt, "backend/lib/x.ex", "x\n")
	git(t, wt, "add", ".")
}

func TestGateRefusesSpecWithCodeInMainWorktreeAndLinkedWorktree(t *testing.T) {
	bin := gateBinary(t)
	top := repo(t)
	put(t, top, "backend/mix.exs", "x\n")
	git(t, top, "add", ".")
	git(t, top, "commit", "-q", "-m", "backend")
	installGate(t, filepath.Join(top, ".git", "hooks"))

	mixedBackendCommit(t, top)
	if out, err := commitIn(t, top, bin, "-m", "mixed"); err == nil || !strings.Contains(out, "SPEC-09") {
		t.Fatalf("main worktree: the commit must be refused: err=%v out=%q", err, out)
	}
	git(t, top, "reset", "-q")

	wt := filepath.Join(t.TempDir(), "wt")
	if resolved, err := filepath.EvalSymlinks(filepath.Dir(wt)); err == nil {
		wt = filepath.Join(resolved, "wt")
	}
	git(t, top, "worktree", "add", "-q", "-b", "side", wt)
	mixedBackendCommit(t, wt)
	if out, err := commitIn(t, wt, bin, "-m", "mixed"); err == nil || !strings.Contains(out, "SPEC-09") {
		t.Fatalf("linked worktree: the commit must be refused: err=%v out=%q", err, out)
	}
	// commit -a reads a temporary index (GIT_INDEX_FILE): a spec edit with code is refused too
	git(t, wt, "reset", "-q")
	put(t, wt, "backend/docs/specs/a.md", okSpec)
	put(t, wt, "backend/lib/x.ex", "x\n")
	git(t, wt, "add", "-N", ".")
	if out, err := commitIn(t, wt, bin, "-a", "-m", "mixed"); err == nil || !strings.Contains(out, "SPEC-09") {
		t.Fatalf("linked worktree, commit -a: err=%v out=%q", err, out)
	}
	// a spec alone passes
	git(t, wt, "reset", "-q")
	if err := os.Remove(filepath.Join(wt, "backend/lib/x.ex")); err != nil {
		t.Fatal(err)
	}
	git(t, wt, "add", "backend/docs")
	if out, err := commitIn(t, wt, bin, "-m", "spec"); err != nil {
		t.Fatalf("a spec alone must pass: %v %q", err, out)
	}
}

// conflictedMerge is a repository in the middle of a conflicted merge, resolved and staged: the other
// branch added the spec (with the given body) and lib/x.ex, both sides changed shared.txt.
func conflictedMerge(t *testing.T, specBody string) string {
	t.Helper()
	top := repo(t)
	put(t, top, "shared.txt", "base\n")
	git(t, top, "add", ".")
	git(t, top, "commit", "-q", "-m", "shared")
	git(t, top, "checkout", "-q", "-b", "other")
	put(t, top, "shared.txt", "other\n")
	put(t, top, "docs/specs/a.md", specBody)
	put(t, top, "lib/x.ex", "x\n")
	git(t, top, "add", ".")
	git(t, top, "commit", "-q", "-m", "other side")
	git(t, top, "checkout", "-q", "-")
	put(t, top, "shared.txt", "mine\n")
	git(t, top, "commit", "-q", "-a", "-m", "mine")
	// with the identity flags of git(): without one a runner refuses the merge before it starts
	merge := exec.Command("git", "-C", top, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "merge", "other")
	if out, err := merge.CombinedOutput(); err == nil || !strings.Contains(string(out), "CONFLICT") {
		t.Fatalf("the merge must stop on a conflict: %v\n%s", err, out)
	}
	put(t, top, "shared.txt", "resolved\n")
	git(t, top, "add", ".")
	if out, err := exec.Command("git", "-C", top, "rev-parse", "-q", "--verify", "MERGE_HEAD").CombinedOutput(); err != nil {
		t.Fatalf("the test setup lost MERGE_HEAD: %v %s", err, out)
	}
	return top
}

func TestStagedMergeCommitSkipsSpec09(t *testing.T) {
	top := conflictedMerge(t, okSpec)
	if f, _ := staged(t, top); len(f) != 0 {
		t.Fatalf("a merge commit is not a spec-with-code mix: %s", texts(f))
	}
}

func TestStagedMergeCommitStillChecksSpecs(t *testing.T) {
	top := conflictedMerge(t, "# no section\n")
	if f, _ := staged(t, top); len(f) != 1 || f[0].Rule != "SPEC-01" {
		t.Fatalf("the specs of a merge commit are checked: %s", texts(f))
	}
}

func TestStagedWithSeparateGitDirViaEnv(t *testing.T) {
	hermeticGit(t)
	work := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(work); err == nil {
		work = resolved
	}
	gitDir := filepath.Join(t.TempDir(), "sep.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", gitDir).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if out, err := exec.Command("git", "--git-dir", gitDir, "config", "core.bare", "false").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	// the work tree has no .git: only GIT_DIR (no GIT_WORK_TREE, the cwd is the work tree) finds the repository
	gitw := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"--git-dir", gitDir, "--work-tree", work, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	put(t, work, "README.md", "x\n")
	gitw("add", ".")
	gitw("commit", "-q", "-m", "init")
	put(t, work, "docs/specs/a.md", okSpec)
	put(t, work, "lib/x.ex", "x\n")
	gitw("add", ".")
	o := setup(t)
	t.Setenv("GIT_DIR", gitDir)
	t.Chdir(work)
	code, out, errs := run(t, o, "--staged")
	if code != 1 || !strings.Contains(out, "SPEC-09") {
		t.Fatalf("code %d out %q err %q", code, out, errs)
	}
}
