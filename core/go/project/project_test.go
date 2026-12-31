package project

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
)

func gitEnv(t *testing.T, ceiling string) {
	t.Helper()
	t.Setenv("GIT_CEILING_DIRECTORIES", ceiling)
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func realTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func initRepo(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=demo", "-c", "user.email=demo@example.invalid", "commit", "-q", "--allow-empty", "-m", "x"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

func TestResolveInGitGivesCwdAndRoot(t *testing.T) {
	dir := realTemp(t)
	gitEnv(t, filepath.Dir(dir))
	initRepo(t, dir)
	sub := filepath.Join(dir, "sub")
	_ = os.Mkdir(sub, 0o755)
	t.Setenv("BUENZLI_PROJECT_ROOT", t.TempDir())
	start, root := Resolve(context.Background(), sub)
	if start != sub || root != dir {
		t.Errorf("start %q root %q", start, root)
	}
}

func TestResolveOutsideGitUsesBuenzliProjectRoot(t *testing.T) {
	base := realTemp(t)
	gitEnv(t, base)
	cwd, configured := filepath.Join(base, "cwd"), filepath.Join(base, "configured")
	_ = os.Mkdir(cwd, 0o755)
	_ = os.Mkdir(configured, 0o755)
	t.Setenv("BUENZLI_PROJECT_ROOT", configured)
	if start, root := Resolve(context.Background(), cwd); start != configured || root != "" {
		t.Errorf("start %q root %q", start, root)
	}
	t.Setenv("BUENZLI_PROJECT_ROOT", filepath.Join(base, "not-a-folder"))
	if start, root := Resolve(context.Background(), cwd); start != cwd || root != "" {
		t.Errorf("a missing folder: start %q root %q", start, root)
	}
	t.Setenv("BUENZLI_PROJECT_ROOT", "")
	if start, root := Resolve(context.Background(), cwd); start != cwd || root != "" {
		t.Errorf("unset: start %q root %q", start, root)
	}
}

func TestResolveConfiguredFolderFindsItsOwnWorktree(t *testing.T) {
	base := realTemp(t)
	gitEnv(t, base)
	cwd, configured := filepath.Join(base, "cwd"), filepath.Join(base, "configured")
	_ = os.Mkdir(cwd, 0o755)
	_ = os.Mkdir(configured, 0o755)
	initRepo(t, configured)
	t.Setenv("BUENZLI_PROJECT_ROOT", configured)
	if start, root := Resolve(context.Background(), cwd); start != configured || root != configured {
		t.Errorf("start %q root %q", start, root)
	}
}

func TestGitRootMissingFolderAndNoGit(t *testing.T) {
	dir := realTemp(t)
	gitEnv(t, filepath.Dir(dir))
	if got := GitRoot(context.Background(), filepath.Join(dir, "missing"), time.Second); got != "" {
		t.Errorf("missing folder: %q", got)
	}
	t.Setenv("PATH", t.TempDir())
	if got := GitRoot(context.Background(), dir, time.Second); got != "" {
		t.Errorf("no git: %q", got)
	}
}

// TestGitRootOrSelfIsBoundedAndResolved: the one root lookup of `buenzli docs` and `buenzli
// spec-check` gives up on a hanging git and answers
// the resolved toplevel from a symlinked folder (the two commands answered differently).
func TestGitRootOrSelfIsBoundedAndResolved(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	base := t.TempDir()
	repo := filepath.Join(base, "real")
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	want := GitRoot(context.Background(), repo, 5*time.Second)
	if want == "" {
		t.Fatal("no root for the repo")
	}
	if got := GitRootOrSelf(context.Background(), filepath.Join(repo, "sub")); got != want {
		t.Fatalf("GitRootOrSelf = %q, want %q", got, want)
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(base, "link")
		if err := os.Symlink(repo, link); err != nil {
			t.Fatal(err)
		}
		if got := GitRootOrSelf(context.Background(), filepath.Join(link, "sub")); got != want {
			t.Fatalf("through a link: %q, want %q", got, want)
		}
	}
	fakegit.Install(t, fakegit.Rule{Sub: "rev-parse", Sleep: 30 * time.Second})
	start := time.Now()
	if got := gitRootOrSelf(context.Background(), repo, 300*time.Millisecond); got != repo {
		t.Fatalf("a hanging git: %q, want the folder itself", got)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v", d)
	}
}

// symlink links name to target, or skips the test where the OS refuses (Windows without the
// privilege).
func symlink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("no symlink: %v", err)
	}
}

func TestSameDir(t *testing.T) {
	base := realTemp(t)
	dir, sib := filepath.Join(base, "dir"), filepath.Join(base, "sib")
	for _, d := range []string{dir, sib} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	isDir := SameDir(dir)
	if !isDir(dir) {
		t.Error("SameDir(dir)(dir) = false")
	}
	if isDir(sib) {
		t.Error("SameDir(dir)(sibling) = true")
	}
	link := filepath.Join(base, "link")
	symlink(t, dir, link)
	if !isDir(link) {
		t.Error("SameDir(dir)(link to dir) = false")
	}
	if !SameDir(link)(dir) {
		t.Error("SameDir(link to dir)(dir) = false")
	}
}

func TestSameDirMissing(t *testing.T) {
	base := realTemp(t)
	missing := filepath.Join(base, "missing")
	for _, path := range []string{"", missing} {
		is := SameDir(path)
		for _, dir := range []string{"", base, missing, string(filepath.Separator)} {
			if is(dir) {
				t.Errorf("SameDir(%q)(%q) = true", path, dir)
			}
		}
	}
}

func TestInside(t *testing.T) {
	base := realTemp(t)
	root, sib := filepath.Join(base, "root"), filepath.Join(base, "sib")
	for _, d := range []string{filepath.Join(root, "a", "b"), sib} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for p, want := range map[string]bool{
		root:                             true,
		filepath.Join(root, "a", "b"):    true,
		filepath.Join(root, "a", "x.ex"): true, // a file that does not exist yet
		sib:                              false,
		filepath.Join(sib, "x.ex"):       false,
		base:                             false,
	} {
		if got := Inside(root, p); got != want {
			t.Errorf("Inside(root, %s) = %v, want %v", p, got, want)
		}
	}
	if Inside("", root) {
		t.Error(`Inside("", root) = true`)
	}
	link := filepath.Join(base, "link")
	symlink(t, root, link)
	if !Inside(root, filepath.Join(link, "a", "b")) {
		t.Error("Inside(root, path through a link to root) = false")
	}
	if !Inside(link, filepath.Join(root, "a")) {
		t.Error("Inside(link to root, path under root) = false")
	}
}

func TestRelOtherSpelling(t *testing.T) {
	base := realTemp(t)
	root, outside := filepath.Join(base, "root"), filepath.Join(base, "outside")
	for _, dir := range []string{filepath.Join(root, "sub"), outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "f.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "in.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	link, into, outLink := filepath.Join(base, "link"), filepath.Join(base, "into"), filepath.Join(outside, "in.go")
	for name, target := range map[string]string{
		link:                                 root,
		into:                                 filepath.Join(root, "sub"),
		outLink:                              filepath.Join(root, "sub", "in.go"),
		filepath.Join(root, "linked.go"):     filepath.Join(outside, "f.go"),
		filepath.Join(root, "sub", "out.go"): filepath.Join(outside, "f.go"),
		filepath.Join(root, "linkdir"):       outside,
	} {
		if err := os.Symlink(target, name); err != nil {
			t.Skip("no symlinks here:", err)
		}
	}
	for _, c := range []struct {
		name, root, path, want string
		ok                     bool
	}{
		{"same spelling", root, filepath.Join(root, "sub", "a.go"), "sub/a.go", true},
		{"root through a link", link, filepath.Join(root, "sub", "a.go"), "sub/a.go", true},
		{"path through a link", root, filepath.Join(link, "sub", "a.go"), "sub/a.go", true},
		{"file and folder do not exist yet", link, filepath.Join(root, "new", "a.go"), "new/a.go", true},
		{"folder that links into the root", root, filepath.Join(into, "a.go"), "sub/a.go", true},
		{"a linked file keeps its name", root, filepath.Join(root, "linked.go"), "linked.go", true},
		{"a linked file in a folder that links into the root", root, filepath.Join(into, "out.go"), "sub/out.go", true},
		{"a file under a folder link that points outside", root, filepath.Join(root, "linkdir", "a.go"), "linkdir/a.go", true},
		{"the root itself", root, link, ".", true},
		{"a link outside to a file inside", root, outLink, "", false},
		{"outside", root, filepath.Join(outside, "f.go"), "", false},
		{"a sibling with the root as prefix", root, root + "x", "", false},
		{"no root", "", filepath.Join(root, "a.go"), "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got, ok := Rel(c.root, c.path); got != c.want || ok != c.ok {
				t.Errorf("Rel(%q, %q) = %q, %v, want %q, %v", c.root, c.path, got, ok, c.want, c.ok)
			}
		})
	}
}

func TestLinkedWorktree(t *testing.T) {
	base := realTemp(t)
	gitEnv(t, base)
	repo := func(name string) string {
		dir := filepath.Join(base, name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		initRepo(t, dir)
		return dir
	}
	git := func(dir string, args ...string) {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	main, lib := repo("main"), repo("lib")
	git(main, "worktree", "add", "-q", "-b", "a", filepath.Join(base, "linked"))
	git(main, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", lib, "sub")
	git(filepath.Join(main, "sub"), "worktree", "add", "-q", "-b", "b", filepath.Join(base, "sublinked"))
	git(base, "init", "-q", "--separate-git-dir", filepath.Join(base, "elsewhere"), filepath.Join(base, "separate"))
	// The relative form of git worktree add --relative-paths (since Git 2.48).
	relative := filepath.Join(base, "relative")
	files := map[string]string{
		filepath.Join(relative, ".git"):       "gitdir: ../main/.git/worktrees/linked\n",
		filepath.Join(base, "broken", ".git"): "no git file\n",
		filepath.Join(base, "none", "x"):      "",
	}
	for path, text := range files {
		if err := os.Mkdir(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name, top     string
		want, wantErr bool
	}{
		{"the main worktree", main, false, false},
		{"a linked worktree", filepath.Join(base, "linked"), true, false},
		{"a relative gitdir", relative, true, false},
		{"a submodule", filepath.Join(main, "sub"), false, false},
		{"a linked worktree of a submodule", filepath.Join(base, "sublinked"), true, false},
		{"a separate Git folder", filepath.Join(base, "separate"), false, false},
		{"a folder without .git", filepath.Join(base, "none"), false, false},
		{"a .git file that names no gitdir", filepath.Join(base, "broken"), false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := LinkedWorktree(tt.top)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("LinkedWorktree(%s) = %v, %v, want %v and an error: %v", tt.top, got, err, tt.want, tt.wantErr)
			}
		})
	}
	git(base, "clone", "-q", "--bare", main, filepath.Join(base, "bare.git"))
	git(filepath.Join(base, "bare.git"), "worktree", "add", "-q", "-b", "c", filepath.Join(base, "ofbare"))
	for _, tt := range []struct{ name, dir, want string }{
		{"the main worktree", main, main},
		{"a linked worktree", filepath.Join(base, "linked"), main},
		{"a folder of a linked worktree that is not there", filepath.Join(base, "linked", "a", "b"), filepath.Join(main, "a", "b")},
		{"a relative gitdir", relative, main},
		{"a submodule", filepath.Join(main, "sub"), filepath.Join(main, "sub")},
		{"a worktree of a bare repository", filepath.Join(base, "ofbare", "a"), filepath.Join(base, "bare.git", "a")},
		{"a folder without .git", filepath.Join(base, "none"), filepath.Join(base, "none")},
		{"a .git file that names no gitdir", filepath.Join(base, "broken"), filepath.Join(base, "broken")},
	} {
		t.Run("in the main worktree: "+tt.name, func(t *testing.T) {
			if got := InMainWorktree(tt.dir); got != tt.want {
				t.Errorf("InMainWorktree(%s) = %s, want %s", tt.dir, got, tt.want)
			}
		})
	}
}

// A folder in a repository whose root git cannot name is not one outside Git.
func TestWorktreeRoot(t *testing.T) {
	gitEnv(t, "")
	root, outside := realTemp(t), realTemp(t)
	initRepo(t, root)
	damaged := realTemp(t)
	initRepo(t, damaged)
	if err := os.Remove(filepath.Join(damaged, ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name, dir, want string
		ctx             context.Context
		fails           bool
	}{
		{"a worktree", root, root, t.Context(), false},
		{"outside Git", outside, "", t.Context(), false},
		{"a folder that the command makes first", filepath.Join(root, "new"), "", t.Context(), false},
		{"a damaged repository", damaged, "", t.Context(), true},
		{"no time", outside, "", ended, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := WorktreeRoot(tc.ctx, tc.dir); got != tc.want || (err != nil) != tc.fails {
				t.Errorf("WorktreeRoot(%q) = %q, %v, want %q and an error: %v", tc.dir, got, err, tc.want, tc.fails)
			}
		})
	}
}

func TestNearest(t *testing.T) {
	top := t.TempDir()
	for _, dir := range []string{"a/b/c", "a/b/one"} {
		if err := os.MkdirAll(filepath.Join(top, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"one", "a/two"} {
		if err := os.WriteFile(filepath.Join(top, filepath.FromSlash(file)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	start := filepath.Join(top, "a", "b", "c")
	for _, tc := range []struct {
		name, top string
		files     []string
		want      string
	}{
		{"a folder of the name is no file", top, []string{"one"}, top},
		{"the nearest of several names", top, []string{"one", "two"}, filepath.Join(top, "a")},
		{"not above top", filepath.Join(top, "a"), []string{"one"}, ""},
		{"none", top, []string{"three"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := Nearest(start, tc.top, tc.files...); got != tc.want || err != nil {
				t.Errorf("Nearest(%v) = %q, %v, want %q, nil", tc.files, got, err, tc.want)
			}
		})
	}
	t.Run("a name that cannot be read", func(t *testing.T) {
		const nul = "\x00" // no name of a file on any system
		if got, err := Nearest(start, top, nul); got != "" || err == nil {
			t.Errorf("Nearest(NUL) = %q, %v, want an error", got, err)
		}
		if got, err := Nearest(start, top, nul, "one"); got != top || err != nil {
			t.Errorf("Nearest(NUL, one) = %q, %v, want %q, nil", got, err, top)
		}
	})
}
