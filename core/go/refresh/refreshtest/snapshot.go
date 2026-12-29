// Package refreshtest holds the repository of the refresh tests and the snapshot that says whether
// anything of the user's changed. Only tests import it.
package refreshtest

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
)

const (
	gitTimeout = time.Minute
	maxFile    = 1 << 20 // bytes; the fixtures are small
)

// Git runs `git <args>` in dir, whatever a hook's variables say, and returns its stdout; a failure
// ends the test.
func Git(tb testing.TB, dir string, args ...string) string {
	tb.Helper()
	out, errOut, code, err := gitrun.RunEnv(tb.Context(), dir, gitrun.ForeignEnv(os.Environ()), args, gitTimeout)
	if err != nil || code != 0 {
		tb.Fatalf("git %s: exit %d, %v: %s", strings.Join(args, " "), code, err, errOut)
	}
	return string(out)
}

// CommitBranch makes the branch name with a commit of its own on top of HEAD, as a refresh does, and
// returns that commit. The current branch stays as it is.
func CommitBranch(tb testing.TB, repo, name string) string {
	tb.Helper()
	commit := strings.TrimSpace(Git(tb, repo, "commit-tree", "-p", "HEAD", "-m", "refresh", "HEAD^{tree}"))
	Git(tb, repo, "branch", name, commit)
	return commit
}

// CommitOn puts a commit of its own on top of the one the ref from names into the ref to, a full name.
// The current branch stays as it is, unless to is HEAD.
func CommitOn(tb testing.TB, repo, from, to string) {
	tb.Helper()
	commit := Git(tb, repo, "commit-tree", "-p", from, "-m", "more for "+to, from+"^{tree}")
	Git(tb, repo, "update-ref", to, strings.TrimSpace(commit))
}

// Copies returns a function that puts a copy of the folder build makes at dst, which must not
// exist or be empty. build runs once, for the first copy: starting Git is what costs time on
// Windows. The files of the copy are writable. Not for parallel tests.
func Copies(build func(tb testing.TB, dir string)) func(tb testing.TB, dst string) {
	var made fstest.MapFS
	return func(tb testing.TB, dst string) {
		tb.Helper()
		if made == nil {
			dir := filepath.Join(tb.TempDir(), "made")
			build(tb, dir)
			made = load(tb, dir)
		}
		if err := os.CopyFS(dst, made); err != nil {
			tb.Fatal(err)
		}
	}
}

// load reads the files and folders below dir.
func load(tb testing.TB, dir string) fstest.MapFS {
	tb.Helper()
	files := fstest.MapFS{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		f := &fstest.MapFile{Mode: info.Mode()}
		if !d.IsDir() {
			f.Data, err = fileio.Read(filepath.Join(dir, filepath.FromSlash(name)), maxFile)
		}
		files[name] = f
		return err
	})
	if err != nil {
		tb.Fatal(err)
	}
	return files
}

// Fixture is the top of a new repository with its own identity, on branch main with two commits and
// a second branch "other": one staged change, one unstaged, an untracked file, an ignored file, two
// stash entries and a second worktree, the folder "linked" beside it. For the rest of the test Git
// reads an empty global config and no system config.
func Fixture(tb testing.TB) string {
	tb.Helper()
	base := tb.TempDir()
	config := filepath.Join(base, "gitconfig")
	repo := filepath.Join(base, "repo")
	if err := os.WriteFile(config, nil, 0o600); err != nil {
		tb.Fatal(err)
	}
	tb.Setenv("GIT_CONFIG_GLOBAL", config)
	tb.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	copyFixture(tb, repo)
	// not in the copy: Git writes absolute paths for it
	Git(tb, repo, "worktree", "add", "-q", "-b", "linked", filepath.Join(base, "linked"))
	return repo
}

var copyFixture = Copies(func(tb testing.TB, repo string) {
	tb.Helper()
	write := func(name, text string) {
		tb.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o600); err != nil {
			tb.Fatal(err)
		}
	}
	Git(tb, filepath.Dir(repo), "init", "-q", "-b", "main", repo)
	for _, kv := range [][2]string{{"user.name", "Test"}, {"user.email", "test@example.com"}, {"commit.gpgsign", "false"}, {"core.autocrlf", "false"}} {
		Git(tb, repo, "config", kv[0], kv[1])
	}
	for _, name := range []string{"committed.txt", "staged.txt", "unstaged.txt"} {
		write(name, "one\n")
	}
	write(".gitignore", "ignored.txt\n")
	Git(tb, repo, "add", ".")
	Git(tb, repo, "commit", "-q", "-m", "first")
	Git(tb, repo, "commit", "-q", "--allow-empty", "-m", "second")
	Git(tb, repo, "branch", "other")
	for _, text := range []string{"stash one\n", "stash two\n"} {
		write("committed.txt", text)
		Git(tb, repo, "stash", "push", "-q")
	}
	write("staged.txt", "two\n")
	Git(tb, repo, "add", "staged.txt")
	write("unstaged.txt", "two\n")
	write("untracked.txt", "new\n")
	write("ignored.txt", "secret\n")
})

// Watch reads the state of the work tree at repo before a refresh whose temp folder is temp. The
// function it returns checks after the refresh what holds for every outcome: the user's state is as
// it was but for the new branch ("" for none), the registered worktrees and the repository's config
// too, and temp is empty.
func Watch(tb testing.TB, repo, temp string) func(branch string) {
	tb.Helper()
	config := func() string {
		tb.Helper()
		return Git(tb, repo, "worktree", "list", "--porcelain") + Git(tb, repo, "config", "--list", "--local")
	}
	before, configBefore := Snapshot(tb, repo), config()
	return func(branch string) {
		tb.Helper()
		Unchanged(tb, repo, before, branch)
		if diff := cmp.Diff(configBefore, config()); diff != "" {
			tb.Errorf("worktrees and config changed (-before +after):\n%s", diff)
		}
		if entries, err := os.ReadDir(temp); err != nil || len(entries) != 0 {
			tb.Errorf("temp folder after the refresh = %v, %v, want empty", entries, err)
		}
	}
}

// Unchanged compares the Snapshot of repo with before, but for the new branch ("" for none).
func Unchanged(tb testing.TB, repo string, before map[string]string, branch string) {
	tb.Helper()
	after := Snapshot(tb, repo)
	if branch != "" {
		ref := "ref refs/heads/" + branch
		if after[ref] == "" || before[ref] != "" {
			tb.Errorf("%s = %q before and %q after, want it new", ref, before[ref], after[ref])
		}
		delete(after, ref)
	}
	if diff := cmp.Diff(before, after); diff != "" {
		tb.Errorf("the user's state changed (-before +after):\n%s", diff)
	}
}

// Snapshot is what a refresh must leave as it is in the work tree at repo, by name: every ref,
// "head", the current "branch", the bytes of the "index", the "stash" list, the "reflog" of HEAD,
// the "status", and per "file <path>" outside .git its mode and bytes (a link: its target).
func Snapshot(tb testing.TB, repo string) map[string]string {
	tb.Helper()
	read := func(args ...string) string {
		tb.Helper()
		return Git(tb, repo, gitrun.ReadOnly(args...)...)
	}
	contents := func(path string) string {
		tb.Helper()
		data, err := fileio.Read(path, maxFile)
		if err != nil {
			tb.Fatal(err)
		}
		return string(data)
	}
	index := strings.TrimSuffix(read("rev-parse", "--git-path", "index"), "\n")
	if !filepath.IsAbs(index) {
		index = filepath.Join(repo, index)
	}
	out := map[string]string{
		"index":  contents(index), // before any call that could write it
		"head":   read("rev-parse", "HEAD"),
		"branch": read("rev-parse", "--symbolic-full-name", "HEAD"),
		"stash":  read("stash", "list", "--format=%H %gs"),
		"reflog": read("log", "-g", "--format=%H %gs", "HEAD"),
		"status": read("status", "--porcelain=v2", "--untracked-files=all"),
	}
	refs := read("for-each-ref", "--format=%(refname) %(objectname) %(symref)")
	for line := range strings.SplitSeq(strings.TrimSuffix(refs, "\n"), "\n") {
		name, value, _ := strings.Cut(line, " ")
		out["ref "+name] = value
	}
	err := fs.WalkDir(os.DirFS(repo), ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		path, value := filepath.Join(repo, rel), ""
		switch {
		case info.Mode().IsRegular():
			value = contents(path)
		case info.Mode()&fs.ModeSymlink != 0:
			if value, err = os.Readlink(path); err != nil {
				return err
			}
		}
		out["file "+rel] = fmt.Sprintf("%v %q", info.Mode(), value)
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	return out
}
