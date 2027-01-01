// Package refreshtest holds the repository of the refresh tests and the snapshot that says whether
// anything of the user's changed. Only tests import it.
package refreshtest

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun/gitruntest"
)

const (
	gitTimeout = time.Minute
	maxFile    = 8 << 20 // bytes; the largest fixture is a CHANGELOG just over the cap of 4 MiB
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

// Fixture is the top of a new repository with its own identity, on branch main with two commits and
// a second branch "other": one staged change, one unstaged, an untracked file, an ignored file, two
// stash entries and a second worktree, the folder "linked" beside it. For the rest of the test Git
// reads an empty global config and no system config.
func Fixture(tb testing.TB) string {
	tb.Helper()
	return plain(tb)
}

var plain = fixtures(copyFixture, "HEAD")

// FixtureOf returns a function that makes a Fixture with one commit more on main: change puts it on
// a repository like that of Fixture, once, for the first call. What change puts beside the
// repository is beside each copy too. The folder "linked" stays without the commit.
func FixtureOf(change func(tb testing.TB, repo string)) func(tb testing.TB) string {
	return fixtures(func(tb testing.TB, repo string) {
		tb.Helper()
		copyFixture(tb, repo)
		change(tb, repo)
	}, "HEAD~1")
}

var withFiles = map[string]func(tb testing.TB) string{}

// FixtureWith is a Fixture with one commit more on main that holds files, by their paths from the
// top; without files it is Fixture. Each set of files is committed once. Not for parallel tests.
func FixtureWith(tb testing.TB, files map[string]string) string {
	tb.Helper()
	if len(files) == 0 {
		return Fixture(tb)
	}
	key := fmt.Sprintf("%q", files) // fmt sorts a map by its keys
	if withFiles[key] == nil {
		withFiles[key] = FixtureOf(func(tb testing.TB, repo string) {
			tb.Helper()
			names := slices.Sorted(maps.Keys(files))
			for _, name := range names {
				path := filepath.Join(repo, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					tb.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(files[name]), 0o600); err != nil {
					tb.Fatal(err)
				}
			}
			Git(tb, repo, append([]string{"add", "-f", "--"}, names...)...)
			Git(tb, repo, append([]string{"commit", "-q", "-m", "project", "--"}, names...)...)
		})
	}
	return withFiles[key](tb)
}

// fixtures returns a function that makes a copy of the repository that fill makes, with the
// worktree "linked" at the commit linked.
func fixtures(fill func(tb testing.TB, repo string), linked string) func(tb testing.TB) string {
	copyBoth := gitruntest.Copies(func(tb testing.TB, base string) {
		tb.Helper()
		if err := os.Mkdir(base, 0o700); err != nil {
			tb.Fatal(err)
		}
		repo := filepath.Join(base, "repo")
		fill(tb, repo)
		Git(tb, repo, "worktree", "add", "-q", "-b", "linked", filepath.Join(base, "linked"), linked)
	})
	return func(tb testing.TB) string {
		tb.Helper()
		base := tb.TempDir()
		config := filepath.Join(base, "gitconfig")
		if err := os.WriteFile(config, nil, 0o600); err != nil {
			tb.Fatal(err)
		}
		tb.Setenv("GIT_CONFIG_GLOBAL", config)
		tb.Setenv("GIT_CONFIG_NOSYSTEM", "1")
		copyBoth(tb, base)
		link(tb, base)
		return filepath.Join(base, "repo")
	}
}

// link makes the copied folders "repo" and "linked" in base worktrees of each other: the two files
// that say so hold absolute paths (gitrepository-layout(5), worktrees/<id>/gitdir), as Git writes
// them, with links resolved and slashes.
func link(tb testing.TB, base string) {
	tb.Helper()
	real, err := filepath.EvalSymlinks(base)
	if err != nil {
		tb.Fatal(err)
	}
	entry := filepath.Join(real, "repo", ".git", "worktrees", "linked")
	dotGit := filepath.Join(real, "linked", ".git")
	for path, text := range map[string]string{
		dotGit:                         "gitdir: " + filepath.ToSlash(entry) + "\n",
		filepath.Join(entry, "gitdir"): filepath.ToSlash(dotGit) + "\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			tb.Fatal(err)
		}
	}
}

// copyFixture makes the repository of Fixture at repo, without the second worktree.
var copyFixture = gitruntest.Copies(func(tb testing.TB, repo string) {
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
	before, registeredBefore := snapshot(tb, repo)
	return func(branch string) {
		tb.Helper()
		after, registered := snapshot(tb, repo)
		unchanged(tb, before, after, branch)
		if diff := cmp.Diff(registeredBefore, registered); diff != "" {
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
	unchanged(tb, before, Snapshot(tb, repo), branch)
}

func unchanged(tb testing.TB, before, after map[string]string, branch string) {
	tb.Helper()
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
//
// What Git keeps in a file is read there: starting Git is what costs time on Windows.
func Snapshot(tb testing.TB, repo string) map[string]string {
	tb.Helper()
	state, _ := snapshot(tb, repo)
	return state
}

// snapshot is Snapshot, and beside it what a refresh changes while it runs and a killed one leaves
// changed: the "config" of the repository and, per "worktree <name>", its entry and whether its folder
// is there.
func snapshot(tb testing.TB, repo string) (state, registered map[string]string) {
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
	kept := func(path string) string { // "" for none, as for a repository without a stash
		tb.Helper()
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			return ""
		}
		return contents(path)
	}
	var args []string
	files := []string{"index", "logs/HEAD", "logs/refs/stash", "config", "worktrees"}
	for _, name := range files {
		args = append(args, "--git-path", name)
	}
	parsed := strings.Split(read(append(append([]string{"rev-parse"}, args...), "HEAD", "--symbolic-full-name", "HEAD")...), "\n")
	if len(parsed) != len(files)+3 { // the commit and the branch, each line with its end
		tb.Fatalf("git rev-parse = %q, want the paths of %q, the commit and the branch", parsed, files)
	}
	paths := map[string]string{}
	for i, name := range files {
		paths[name] = parsed[i]
		if !filepath.IsAbs(parsed[i]) {
			paths[name] = filepath.Join(repo, parsed[i])
		}
	}
	registered = map[string]string{"config": kept(paths["config"])}
	entries, err := os.ReadDir(paths["worktrees"])
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		tb.Fatal(err)
	}
	for _, e := range entries {
		entry := func(name string) string { tb.Helper(); return kept(filepath.Join(paths["worktrees"], e.Name(), name)) }
		_, err := os.Stat(strings.TrimSuffix(entry("gitdir"), "\n"))
		registered["worktree "+e.Name()] = fmt.Sprintf("%q %q %q, there: %t", entry("gitdir"), entry("HEAD"), entry("locked"), err == nil)
	}
	out := map[string]string{
		"index":  contents(paths["index"]), // before any call that could write it
		"head":   parsed[len(files)],
		"branch": parsed[len(files)+1],
		"stash":  kept(paths["logs/refs/stash"]),
		"reflog": kept(paths["logs/HEAD"]),
		"status": read("status", "--porcelain=v2", "--untracked-files=all"),
	}
	refs := read("for-each-ref", "--format=%(refname) %(objectname) %(symref)")
	for line := range strings.SplitSeq(strings.TrimSuffix(refs, "\n"), "\n") {
		name, value, _ := strings.Cut(line, " ")
		out["ref "+name] = value
	}
	err = fs.WalkDir(os.DirFS(repo), ".", func(rel string, d fs.DirEntry, err error) error {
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
	return out, registered
}
