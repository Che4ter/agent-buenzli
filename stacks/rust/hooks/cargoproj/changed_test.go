package cargoproj

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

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

// gitRepo is an empty repository, with its links resolved as git names it.
func gitRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rusttest.Git(t, root, "init", "-q")
	return root
}

func checkChanged(t *testing.T, root, dir string, want ...string) {
	t.Helper()
	top, files, err := ChangedFiles(t.Context(), dir)
	for i, rel := range want {
		want[i] = filepath.Join(root, filepath.FromSlash(rel))
	}
	if err != nil || top != root || !slices.Equal(files, want) {
		t.Errorf("ChangedFiles = %q, %q, %v, want %q, %q", top, files, err, root, want)
	}
}

func TestChangedFiles(t *testing.T) {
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
	rusttest.Git(t, root, "add", "-A")
	rusttest.Git(t, root, "commit", "-q", "-m", "init")
	writeFiles(t, root, map[string]string{
		"src/staged.rs":     "fn a() {}\n",
		"src/unstaged.rs":   "fn b() {}\n",
		"src/a b ü.rs":      "",
		"src/ignored.rs":    "",
		"src/target/mod.rs": "",
		"target/debug/x.rs": "",
		"m/Cargo.toml":      "[package]\n",
		"m/target/y.rs":     "",
		"README.md":         "y\n",
	})
	rusttest.Git(t, root, "add", "src/staged.rs")
	rusttest.Git(t, root, "mv", "src/old.rs", "src/new.rs")
	if err := os.Remove(filepath.Join(root, "src", "gone.rs")); err != nil {
		t.Fatal(err)
	}
	checkChanged(t, root, filepath.Join(root, "src"),
		"src/a b ü.rs", "src/gone.rs", "src/new.rs", "src/old.rs", "src/staged.rs", "src/target/mod.rs", "src/unstaged.rs")
}

// Without a HEAD commit every tracked file counts, and an untracked one too.
func TestChangedFilesWithoutACommit(t *testing.T) {
	root := gitRepo(t)
	writeFiles(t, root, map[string]string{"a.rs": "", "b.rs": "", "c.txt": ""})
	rusttest.Git(t, root, "add", "a.rs", "c.txt")
	checkChanged(t, root, root, "a.rs", "b.rs")
}

// The pathspec must reach subfolders and name no more than .rs files, whatever the environment says
// about pathspecs.
func TestChangedFilesPathspec(t *testing.T) {
	for _, env := range []string{"", "GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_ICASE_PATHSPECS"} {
		t.Run(env, func(t *testing.T) {
			root := gitRepo(t)
			writeFiles(t, root, map[string]string{
				"top.rs": "", "sub/deep/a.rs": "", "sub/staged.rs": "",
				"xrs": "", "B.RS": "", "d.rs/notes.txt": "",
			})
			rusttest.Git(t, root, "add", "sub/staged.rs")
			if env != "" {
				t.Setenv(env, "1")
			}
			checkChanged(t, root, root, "sub/deep/a.rs", "sub/staged.rs", "top.rs")
		})
	}
}

// A file removed from the index and still there is both deleted against HEAD and untracked.
func TestChangedFilesNamesAFileOnce(t *testing.T) {
	root := gitRepo(t)
	writeFiles(t, root, map[string]string{"a.rs": ""})
	rusttest.Git(t, root, "add", "-A")
	rusttest.Git(t, root, "commit", "-q", "-m", "init")
	rusttest.Git(t, root, "rm", "-q", "--cached", "a.rs")
	checkChanged(t, root, root, "a.rs")
}

// A required filter that is not installed makes `git diff` fail for the files it covers.
func TestChangedFilesWithAFailingDiff(t *testing.T) {
	repoWith := func(t *testing.T, attributes string) string {
		root := gitRepo(t)
		writeFiles(t, root, map[string]string{".gitattributes": attributes, "logo.png": "a", "a.rs": "", "b.rs": ""})
		rusttest.Git(t, root, "add", "-A")
		rusttest.Git(t, root, "commit", "-q", "-m", "init")
		rusttest.Git(t, root, "config", "filter.lfs.clean", "nonesuch-lfs clean")
		rusttest.Git(t, root, "config", "filter.lfs.required", "true")
		writeFiles(t, root, map[string]string{"logo.png": "bb", "b.rs": "fn b() {}\n"})
		return root
	}
	t.Run("on another file", func(t *testing.T) {
		root := repoWith(t, "*.png filter=lfs\n")
		checkChanged(t, root, root, "b.rs")
	})
	t.Run("on a Rust file", func(t *testing.T) {
		root := repoWith(t, "*.rs filter=lfs\n")
		_, files, err := ChangedFiles(t.Context(), root)
		if err == nil || files != nil || !strings.Contains(err.Error(), "nonesuch-lfs") || strings.Contains(err.Error(), "\n") {
			t.Errorf("ChangedFiles = %q, %v, want one line about the filter", files, err)
		}
	})
}

// The hook tells a run out of time by errors.Is.
func TestGitOutputKeepsTheContextError(t *testing.T) {
	root := gitRepo(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, _, err := gitOutput(ctx, root, "diff"); !errors.Is(err, context.Canceled) {
		t.Errorf("gitOutput(cancelled) = %v, want context.Canceled", err)
	}
}

func TestChangedFilesWithoutAnAnswer(t *testing.T) {
	root := gitRepo(t)
	if top, files, err := ChangedFiles(t.Context(), t.TempDir()); top != "" || files != nil || err != nil {
		t.Errorf("ChangedFiles(no repository) = %q, %q, %v, want none", top, files, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := ChangedFiles(ctx, root); !errors.Is(err, context.Canceled) {
		t.Errorf("ChangedFiles(cancelled) = %v, want context.Canceled", err)
	}
	writeFiles(t, root, map[string]string{".git/index": "not an index"})
	if _, _, err := ChangedFiles(t.Context(), root); err == nil {
		t.Error("ChangedFiles(broken index) = nil error")
	}
}

// TestChangedNamed: files of the names in any folder, changed, new and deleted ones alike.
func TestChangedNamed(t *testing.T) {
	root := gitRepo(t)
	writeFiles(t, root, map[string]string{"Cargo.toml": "a", "sub/Cargo.toml": "a", "sub/Cargo.lock": "a", "gone/Cargo.toml": "a", "other.toml": "a"})
	rusttest.Git(t, root, "add", ".")
	rusttest.Git(t, root, "commit", "-qm", "c")
	writeFiles(t, root, map[string]string{"sub/Cargo.toml": "b", "new/Cargo.lock": "a", "other.toml": "b", "myCargo.toml": "a"})
	if err := os.Remove(filepath.Join(root, "gone", "Cargo.toml")); err != nil {
		t.Fatal(err)
	}
	top, files, err := ChangedNamed(t.Context(), filepath.Join(root, "sub"), "Cargo.toml", "Cargo.lock")
	slices.Sort(files)
	want := []string{filepath.Join(root, "gone", "Cargo.toml"), filepath.Join(root, "new", "Cargo.lock"), filepath.Join(root, "sub", "Cargo.toml")}
	if err != nil || top != root || !slices.Equal(files, want) {
		t.Errorf("ChangedNamed = %q, %q, %v, want %q, %q", top, files, err, root, want)
	}
	tracked, err := TrackedNamed(t.Context(), root, "Cargo.toml")
	slices.Sort(tracked)
	want = []string{filepath.Join(root, "Cargo.toml"), filepath.Join(root, "gone", "Cargo.toml"), filepath.Join(root, "sub", "Cargo.toml")}
	if err != nil || !slices.Equal(tracked, want) {
		t.Errorf("TrackedNamed = %q, %v, want %q", tracked, err, want)
	}
}
