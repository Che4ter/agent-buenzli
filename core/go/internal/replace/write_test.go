package replace

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestWriteReplacesTheTarget(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data", "state")
	for _, text := range []string{"first\n", "second\n"} {
		if err := Write(dir, "s.json", []byte(text), 0o700); err != nil {
			t.Fatalf("Write(%q): %v", text, err)
		}
		if got, err := os.ReadFile(filepath.Join(dir, "s.json")); err != nil || string(got) != text {
			t.Errorf("file = %q, %v, want %q", got, err, text)
		}
	}
	if got := names(t, dir); !slices.Equal(got, []string{"s.json"}) {
		t.Errorf("folder holds %v, want only s.json", got)
	}
}

func TestWriteLeavesNoTempFile(t *testing.T) {
	t.Run("failed rename", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "s.json", "taken"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := Write(dir, "s.json", []byte("new\n"), 0o700); err == nil {
			t.Fatal("Write over a folder: no error")
		}
		if got := names(t, dir); !slices.Equal(got, []string{"s.json"}) {
			t.Errorf("folder holds %v, want only the folder in the way", got)
		}
	})
	t.Run("failed write", func(t *testing.T) {
		dir := t.TempDir()
		limitFileSize(t, 4)
		if err := Write(dir, "s.json", []byte(strings.Repeat("x", 64)), 0o700); err == nil {
			t.Fatal("Write over the file size limit: no error")
		}
		if got := names(t, dir); len(got) != 0 {
			t.Errorf("folder holds %v, want nothing", got)
		}
	})
}

func TestPruneKeepsNamed(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-2 * time.Hour) // TIME-01: file mtimes are wall-clock, so is their age
	for _, name := range []string{"old", "old.lock", "fresh"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"old", "old.lock", "folder"} {
		if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	keep := func(name string) bool { return strings.HasSuffix(name, ".lock") }
	if err := Prune(dir, time.Hour, keep); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if got, want := names(t, dir), []string{"folder", "fresh", "old.lock"}; !slices.Equal(got, want) {
		t.Errorf("Prune left %v, want %v", got, want)
	}
	if err := Prune(dir, time.Hour, nil); err != nil {
		t.Fatalf("Prune without keep: %v", err)
	}
	if got, want := names(t, dir), []string{"folder", "fresh"}; !slices.Equal(got, want) {
		t.Errorf("Prune without keep left %v, want %v", got, want)
	}
}
