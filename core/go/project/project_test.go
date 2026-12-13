package project

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

func TestLenientResolvesTheExistingPrefixAndKeepsTheTail(t *testing.T) {
	dir := realTemp(t)
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		filepath.Join(dir, "link", "missing", "a.ex"):  filepath.Join(dir, "real", "missing", "a.ex"),
		filepath.Join(dir, "link", "..", "real", "x"):  filepath.Join(dir, "real", "x"),
		filepath.Join(dir, "nope", "..", "real"):       filepath.Join(dir, "real"),
		filepath.Join(dir, "link") + "/./" + "sub//":   filepath.Join(dir, "real", "sub"),
		filepath.Join(dir, "sp ace", "ünï", "file.ex"): filepath.Join(dir, "sp ace", "ünï", "file.ex"),
	}
	for in, want := range cases {
		t.Run(in, func(t *testing.T) {
			if got := Lenient(in); got != want {
				t.Errorf("Lenient(%q) = %q, want %q", in, got, want)
			}
		})
	}
}

func TestLenientSymlinkLoopFallsBackToTheCleanedPath(t *testing.T) {
	dir := realTemp(t)
	_ = os.Symlink("b", filepath.Join(dir, "a"))
	_ = os.Symlink("a", filepath.Join(dir, "b"))
	if got, want := Lenient(filepath.Join(dir, "a", "x")), filepath.Join(dir, "a", "x"); got != want {
		t.Errorf("got %q, want %q", got, want)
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

func TestRunGitLiteralPathspecs(t *testing.T) {
	dir := realTemp(t)
	gitEnv(t, filepath.Dir(dir))
	initRepo(t, dir)
	for _, name := range []string{"a.ex", "[ab].ex"} {
		_ = os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o644)
	}
	list := func(literal bool) string {
		out, _, code, err := RunGit(context.Background(), dir, []string{"ls-files", "--others", "--", "[ab].ex"}, 5*time.Second, literal)
		if err != nil || code != 0 {
			t.Fatalf("code %d err %v", code, err)
		}
		return strings.TrimSpace(string(out))
	}
	if got := list(true); got != "[ab].ex" {
		t.Errorf("literal: %q", got)
	}
	if got := list(false); !strings.Contains(got, "a.ex") {
		t.Errorf("glob: %q", got)
	}
}

func TestRunGitNonZeroExitAndTimeout(t *testing.T) {
	dir := realTemp(t)
	gitEnv(t, filepath.Dir(dir))
	if _, _, code, err := RunGit(context.Background(), dir, []string{"rev-parse", "HEAD"}, 5*time.Second, true); err != nil || code == 0 {
		t.Errorf("outside git: code %d err %v", code, err)
	}
	fakegit.Install(t, fakegit.Rule{Sub: "*", Sleep: 30 * time.Second})
	started := time.Now()
	_, _, _, err := RunGit(context.Background(), dir, []string{"status"}, 100*time.Millisecond, true)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err %v, want DeadlineExceeded", err)
	}
	if time.Since(started) > 5*time.Second {
		t.Errorf("a hanging git was not cut off: %v", time.Since(started))
	}
}

// A timeout of 0 (or less) adds no bound: ctx alone bounds the call, so a git runs to its end, and
// a cancelled ctx still stops one that hangs.
func TestRunGitEnvTimeoutZeroIsCtxOnly(t *testing.T) {
	dir := realTemp(t)
	gitEnv(t, filepath.Dir(dir))
	out, _, code, err := RunGitEnv(context.Background(), dir, nil, []string{"--version"}, 0)
	if err != nil || code != 0 || !strings.HasPrefix(string(out), "git version") {
		t.Fatalf("timeout 0: out %q, code %d, err %v", out, code, err)
	}
	fakegit.Install(t, fakegit.Rule{Sub: "*", Sleep: 30 * time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, _, _, err := RunGitEnv(ctx, dir, nil, []string{"status"}, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ctx deadline with timeout 0: err %v, want DeadlineExceeded", err)
	}
	if time.Since(started) > 5*time.Second {
		t.Errorf("a hanging git was not cut off by ctx: %v", time.Since(started))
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

func TestLenientKeepsTheVolumeOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("volume names exist only on Windows; POSIX behaviour is pinned by the tests above")
	}
	dir := realTemp(t)
	vol := filepath.VolumeName(dir)
	if vol == "" {
		t.Fatalf("no volume in %q", dir)
	}
	got := Lenient(filepath.ToSlash(filepath.Join(dir, "missing", "..", "a.ex")))
	if want := filepath.Join(dir, "a.ex"); !strings.EqualFold(got, want) {
		t.Errorf("Lenient = %q, want %q", got, want)
	}
	if got := Lenient(vol + `\`); !strings.EqualFold(got, vol+`\`) {
		t.Errorf("Lenient of the volume root = %q", got)
	}
}

// With HOME unset, ExpandUser must still find the account's home (it falls back to the password database on
// POSIX and to USERPROFILE on Windows) instead of leaving "~".
// Windows: os.UserHomeDir reads USERPROFILE and HomeDir() uses it the same way; the Windows branch
// is not exercised here (HOME has no meaning there).
func TestHomeDirFallsBackWhenHOMEIsUnset(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME is not the Windows source")
	}
	t.Setenv("HOME", "/set/home")
	if got := HomeDir(); got != "/set/home" {
		t.Fatalf("HomeDir with HOME set = %q", got)
	}
	t.Setenv("HOME", "")
	home := HomeDir()
	if home == "" {
		t.Skip("no account database home in this environment")
	}
	if got := ExpandUser("~"); got != home || strings.HasPrefix(got, "~") {
		t.Fatalf("ExpandUser(~) = %q, want HomeDir %q", got, home)
	}
	if got, want := ExpandUser("~/x"), filepath.Join(home, "x"); got != want {
		t.Fatalf("ExpandUser(~/x) = %q, want %q", got, want)
	}
}

func TestGitEnvDropsGitDirOnlyForALinkedWorktreeAdminDir(t *testing.T) {
	linked := t.TempDir()
	if err := os.WriteFile(filepath.Join(linked, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plain := t.TempDir()
	has := func(env []string, kv string) bool {
		for _, e := range env {
			if e == kv {
				return true
			}
		}
		return false
	}
	got := GitEnv([]string{"A=1", "GIT_DIR=" + linked, "GIT_INDEX_FILE=/x/index"})
	if has(got, "GIT_DIR="+linked) || !has(got, "GIT_INDEX_FILE=/x/index") || !has(got, "A=1") {
		t.Fatalf("linked: %v", got)
	}
	if got := GitEnv([]string{"GIT_DIR=" + plain}); !has(got, "GIT_DIR="+plain) {
		t.Fatalf("separate git dir must stay: %v", got)
	}
	if got := GitEnv([]string{"GIT_DIR=" + linked, "GIT_WORK_TREE=/w"}); !has(got, "GIT_DIR="+linked) {
		t.Fatalf("with a work tree it stays: %v", got)
	}
	// a relative GIT_DIR is read against the process folder
	t.Chdir(filepath.Dir(linked))
	if got := GitEnv([]string{"GIT_DIR=" + filepath.Base(linked)}); has(got, "GIT_DIR="+filepath.Base(linked)) {
		t.Fatalf("relative linked: %v", got)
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
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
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
