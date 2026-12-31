package changes

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// rustFiles is a pathspec as a hook gives it.
const rustFiles = ":(glob)**/*.rs"

func TestLinesTouches(t *testing.T) {
	some := Lines{Set: map[int]bool{3: true, 7: true, 9: false}}
	cases := []struct {
		name        string
		lines       Lines
		first, last int
		want        bool
	}{
		{"first line of the range", some, 3, 5, true},
		{"last line of the range", some, 5, 7, true},
		{"one line", some, 7, 7, true},
		{"between", some, 4, 6, false},
		{"after", some, 8, 100, false},
		{"not set", some, 9, 9, false},
		{"all", Lines{All: true}, 1, 1, true},
		{"none", Lines{}, 1, 100, false},
		{"a range far past the file", some, 8, int(^uint(0) >> 1), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.lines.Touches(tc.first, tc.last); got != tc.want {
				t.Errorf("Touches(%d, %d) = %v, want %v", tc.first, tc.last, got, tc.want)
			}
		})
	}
}

func writeFiles(t *testing.T, root string, tree map[string]string) {
	t.Helper()
	for rel, text := range tree {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func checkFiles(t *testing.T, root, dir string, want ...string) {
	t.Helper()
	top, files, err := Files(t.Context(), dir, rustFiles)
	for i, rel := range want {
		want[i] = filepath.Join(root, filepath.FromSlash(rel))
	}
	if err != nil || top != root || !slices.Equal(files, want) {
		t.Errorf("Files = %q, %q, %v, want %q, %q", top, files, err, root, want)
	}
}

func TestFiles(t *testing.T) {
	root := gitRepo(t)
	writeFiles(t, root, map[string]string{
		".gitignore":      "ignored.rs\n",
		"Cargo.toml":      "[package]\n",
		"src/staged.rs":   "",
		"src/unstaged.rs": "",
		"src/gone.rs":     "",
		"src/same.rs":     "",
		"src/old.rs":      "fn moved() {}\n",
		"README.md":       "x\n",
	})
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "init")
	writeFiles(t, root, map[string]string{
		"src/staged.rs":   "fn a() {}\n",
		"src/unstaged.rs": "fn b() {}\n",
		"src/a b ü.rs":    "",
		"src/ignored.rs":  "",
		"README.md":       "y\n",
	})
	gitIn(t, root, "add", "src/staged.rs")
	gitIn(t, root, "mv", "src/old.rs", "src/new.rs")
	if err := os.Remove(filepath.Join(root, "src", "gone.rs")); err != nil {
		t.Fatal(err)
	}
	checkFiles(t, root, filepath.Join(root, "src"),
		"src/a b ü.rs", "src/gone.rs", "src/new.rs", "src/old.rs", "src/staged.rs", "src/unstaged.rs")
}

// Without a HEAD commit every tracked file counts, and an untracked one too.
func TestFilesWithoutACommit(t *testing.T) {
	root := gitRepo(t)
	writeFiles(t, root, map[string]string{"a.rs": "", "b.rs": "", "c.txt": ""})
	gitIn(t, root, "add", "a.rs", "c.txt")
	checkFiles(t, root, root, "a.rs", "b.rs")
}

// The pathspec must reach subfolders and name no more than .rs files, whatever the environment says
// about pathspecs.
func TestFilesPathspec(t *testing.T) {
	for _, env := range []string{"", "GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_ICASE_PATHSPECS"} {
		t.Run(env, func(t *testing.T) {
			root := gitRepo(t)
			writeFiles(t, root, map[string]string{
				"top.rs": "", "sub/deep/a.rs": "", "sub/staged.rs": "",
				"xrs": "", "B.RS": "", "d.rs/notes.txt": "",
			})
			gitIn(t, root, "add", "sub/staged.rs")
			if env != "" {
				t.Setenv(env, "1")
			}
			checkFiles(t, root, root, "sub/deep/a.rs", "sub/staged.rs", "top.rs")
		})
	}
}

// A file removed from the index and still there is both deleted against HEAD and untracked.
func TestFilesNamesAFileOnce(t *testing.T) {
	root := gitRepo(t)
	writeFiles(t, root, map[string]string{"a.rs": ""})
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "init")
	gitIn(t, root, "rm", "-q", "--cached", "a.rs")
	checkFiles(t, root, root, "a.rs")
}

// A required filter that is not installed makes `git diff` fail for the files it covers.
func TestFilesWithAFailingDiff(t *testing.T) {
	repoWith := func(t *testing.T, attributes string) string {
		root := gitRepo(t)
		writeFiles(t, root, map[string]string{".gitattributes": attributes, "logo.png": "a", "a.rs": "", "b.rs": ""})
		gitIn(t, root, "add", "-A")
		gitIn(t, root, "commit", "-q", "-m", "init")
		gitIn(t, root, "config", "filter.lfs.clean", "nonesuch-lfs clean")
		gitIn(t, root, "config", "filter.lfs.required", "true")
		writeFiles(t, root, map[string]string{"logo.png": "bb", "b.rs": "fn b() {}\n"})
		return root
	}
	t.Run("on another file", func(t *testing.T) {
		root := repoWith(t, "*.png filter=lfs\n")
		checkFiles(t, root, root, "b.rs")
	})
	t.Run("on a Rust file", func(t *testing.T) {
		root := repoWith(t, "*.rs filter=lfs\n")
		_, files, err := Files(t.Context(), root, rustFiles)
		if err == nil || files != nil || !strings.Contains(err.Error(), "nonesuch-lfs") || strings.Contains(err.Error(), "\n") {
			t.Errorf("Files = %q, %v, want one line about the filter", files, err)
		}
	})
}

// The hook tells a run out of time by errors.Is.
func TestFilesOutputKeepsTheContextError(t *testing.T) {
	root := gitRepo(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, _, err := filesOutput(ctx, root, "diff"); !errors.Is(err, context.Canceled) {
		t.Errorf("filesOutput(cancelled) = %v, want context.Canceled", err)
	}
}

func TestFilesWithoutAnAnswer(t *testing.T) {
	root := gitRepo(t)
	if top, files, err := Files(t.Context(), t.TempDir(), rustFiles); top != "" || files != nil || err != nil {
		t.Errorf("Files(no repository) = %q, %q, %v, want none", top, files, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Files(ctx, root, rustFiles); !errors.Is(err, context.Canceled) {
		t.Errorf("Files(cancelled) = %v, want context.Canceled", err)
	}
	writeFiles(t, root, map[string]string{".git/index": "not an index"})
	if _, _, err := Files(t.Context(), root, rustFiles); err == nil {
		t.Error("Files(broken index) = nil error")
	}
}

// gitRepo is an empty repository, with its links resolved as git names it.
func gitRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "init", "-q")
	return root
}

// committed is a gitRepo with the files of tree in its one commit.
func committed(t *testing.T, tree map[string]string) string {
	t.Helper()
	root := gitRepo(t)
	writeFiles(t, root, tree)
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "init")
	return root
}

// gitThat puts a git on PATH that runs the shell lines before the real one, with "$*" padded in $a.
func gitThat(t *testing.T, lines string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake git is a shell script")
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\na=\" $* \"\n" + lines + "\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

// A call that fails is an error with git's own words, never a shorter list: the listings, and a diff
// unless rev-parse says with exit 1 that there is no commit yet.
func TestFilesWithAFailingCall(t *testing.T) {
	for _, tc := range []struct{ name, lines, want string }{
		{"diff, and HEAD is not known", `case "$a" in *" diff "*) echo "fatal: diff broke" >&2; exit 128;; *" --verify "*) exit 128;; esac`, "diff broke"},
		{"no commit yet, and the tracked files", `case "$a" in *" diff "*) exit 128;; *" --verify "*) exit 1;; *" --cached "*) echo "fatal: listing broke" >&2; exit 128;; esac`, "listing broke"},
		{"the untracked files", `case "$a" in *" --others "*) echo "fatal: listing broke" >&2; exit 128;; esac`, "listing broke"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := committed(t, map[string]string{"a.rs": ""})
			writeFiles(t, root, map[string]string{"a.rs": "fn a() {}\n"})
			gitThat(t, tc.lines)
			if _, files, err := Files(t.Context(), root, rustFiles); err == nil || !strings.Contains(err.Error(), tc.want) || files != nil {
				t.Errorf("Files = %q, %v, want no files and %q", files, err, tc.want)
			}
		})
	}
}

// Every listing call carries the pathspec, so that a large tree of other files is not read into
// memory.
func TestFilesAsksForItsFilesOnly(t *testing.T) {
	root := gitRepo(t) // no commit: all three listing calls run
	calls := filepath.Join(t.TempDir(), "calls")
	gitThat(t, `echo "$*" >>'`+calls+`'`)
	if _, _, err := Files(t.Context(), root, rustFiles); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	listed := 0
	for line := range strings.Lines(string(data)) {
		if strings.Contains(line, " diff ") || strings.Contains(line, " ls-files ") {
			listed++
			if !strings.HasSuffix(line, " -- "+rustFiles+"\n") {
				t.Errorf("git %s: want the pathspec %s", line, rustFiles)
			}
		}
	}
	if listed != 3 {
		t.Errorf("%d listing calls, want 3:\n%s", listed, data)
	}
}

// A file with a new time and the same content is not changed. A file git treats as binary (here by
// the attribute -diff) is named either way, since git does not compare its content.
func TestFilesSkipsTouchedFile(t *testing.T) {
	root := committed(t, map[string]string{
		".gitattributes": "gen/*.go -diff\n",
		"touched.go":     "package a\n",
		"edited.go":      "package a\n",
		"old.go":         "package a\n\nfunc moved() {}\n",
		"mode.go":        "package a\n",
		"gen/edited.go":  "package g\n",
		"gen/touched.go": "package g\n",
	})
	writeFiles(t, root, map[string]string{"edited.go": "package a\n\nvar x int\n", "gen/edited.go": "package g\n\nvar x int\n", "empty.go": ""})
	gitIn(t, root, "add", "empty.go")
	gitIn(t, root, "mv", "old.go", "new.go")
	gitIn(t, root, "update-index", "--chmod=+x", "mode.go")
	if err := os.Chmod(filepath.Join(root, "mode.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour) // TIME-01: a file time, so that the index holds another one
	for _, name := range []string{"touched.go", "gen/touched.go"} {
		if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(name)), past, past); err != nil {
			t.Fatal(err)
		}
	}
	_, files, err := Files(t.Context(), root, ":(glob)**/*.go")
	var got []string
	for _, f := range files {
		got = append(got, filepath.ToSlash(relativeTo(root, f)))
	}
	want := []string{"edited.go", "empty.go", "gen/edited.go", "gen/touched.go", "mode.go", "new.go", "old.go"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Files = %q, %v, want %q", got, err, want)
	}
}

func TestTrackedNamed(t *testing.T) {
	root := gitRepo(t)
	writeFiles(t, root, map[string]string{
		"go.mod": "", "a/go.mod": "", "a/not-go.mod": "", "a/gone/go.mod": "", "vendor/x/go.mod": "", "a/testdata/go.mod": "", "vendored/go.mod": "",
	})
	gitIn(t, root, "add", "-A")
	writeFiles(t, root, map[string]string{"new/go.mod": ""})
	if err := os.Remove(filepath.Join(root, "a", "gone", "go.mod")); err != nil {
		t.Fatal(err)
	}
	got, err := TrackedNamed(t.Context(), root, "go.mod", "vendor", "testdata")
	want := []string{filepath.Join(root, "a", "go.mod"), filepath.Join(root, "go.mod"), filepath.Join(root, "vendored", "go.mod")}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("TrackedNamed(go.mod) = %q, %v, want %q", got, err, want)
	}
	if got, err := TrackedNamed(t.Context(), filepath.Join(root, "missing"), "go.mod"); err == nil {
		t.Errorf("TrackedNamed(no folder) = %q, nil, want an error", got)
	}
}
