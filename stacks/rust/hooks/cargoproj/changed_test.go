package cargoproj

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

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

// TestNamed: the pathspec takes the files of the name in any folder, changed, new and deleted ones alike.
func TestNamed(t *testing.T) {
	root := gitRepo(t)
	writeFiles(t, root, map[string]string{"Cargo.toml": "a", "sub/Cargo.toml": "a", "sub/Cargo.lock": "a", "gone/Cargo.toml": "a", "other.toml": "a"})
	rusttest.Git(t, root, "add", ".")
	rusttest.Git(t, root, "commit", "-qm", "c")
	writeFiles(t, root, map[string]string{"sub/Cargo.toml": "b", "new/Cargo.lock": "a", "other.toml": "b", "myCargo.toml": "a"})
	if err := os.Remove(filepath.Join(root, "gone", "Cargo.toml")); err != nil {
		t.Fatal(err)
	}
	top, files, err := changes.Files(t.Context(), filepath.Join(root, "sub"), Named("Cargo.toml"), Named("Cargo.lock"))
	slices.Sort(files)
	want := []string{filepath.Join(root, "gone", "Cargo.toml"), filepath.Join(root, "new", "Cargo.lock"), filepath.Join(root, "sub", "Cargo.toml")}
	if err != nil || top != root || !slices.Equal(files, want) {
		t.Errorf("Files = %q, %q, %v, want %q, %q", top, files, err, root, want)
	}
	tracked, err := changes.Tracked(t.Context(), root, Named("Cargo.toml"))
	slices.Sort(tracked)
	want = []string{filepath.Join(root, "Cargo.toml"), filepath.Join(root, "gone", "Cargo.toml"), filepath.Join(root, "sub", "Cargo.toml")}
	if err != nil || !slices.Equal(tracked, want) {
		t.Errorf("Tracked = %q, %v, want %q", tracked, err, want)
	}
}
