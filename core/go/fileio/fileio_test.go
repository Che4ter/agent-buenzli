package fileio

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// globSyntaxDir is a folder whose name a glob reads as syntax (`*` and `?` are not valid in a
// Windows file name, so only `[` there).
func globSyntaxDir(t *testing.T) string {
	t.Helper()
	name := "app[1]*?"
	if runtime.GOOS == "windows" {
		name = "app[1]"
	}
	return filepath.Join(t.TempDir(), name)
}

func TestListUnderARootWithGlobSyntax(t *testing.T) {
	dir := filepath.Join(globSyntaxDir(t), "rules")
	write(t, filepath.Join(dir, "b.md"), "b")
	write(t, filepath.Join(dir, "a.md"), "a")
	write(t, filepath.Join(dir, "c.yml"), "c")
	write(t, filepath.Join(dir, "d.txt"), "d")
	if m, _ := filepath.Glob(filepath.Join(dir, "*.md")); len(m) != 0 {
		t.Fatalf("the probe needs a root a glob misreads, got %v", m)
	}
	got, err := List(dir, ".md", ".yml")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "a.md"), filepath.Join(dir, "b.md"), filepath.Join(dir, "c.yml")}
	if !slices.Equal(got, want) {
		t.Fatalf("List = %v, want %v", got, want)
	}
}

func TestListMissingFolder(t *testing.T) {
	got, err := List(filepath.Join(t.TempDir(), "none"), ".md")
	if got != nil || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("List = %v, %v", got, err)
	}
}

func TestReadCapsAndRefusesAFolder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	write(t, path, "12345")
	if data, err := Read(path, 5); err != nil || string(data) != "12345" {
		t.Fatalf("Read at the cap = %q, %v", data, err)
	}
	var big *TooLargeError
	if _, err := Read(path, 4); !errors.As(err, &big) || big.Limit != 4 || err.Error() != "f is larger than 4 bytes" {
		t.Fatalf("Read over the cap = %v", err)
	}
	if data, err := Head(path, 2); err != nil || string(data) != "12" {
		t.Fatalf("Head = %q, %v", data, err)
	}
	if _, err := Read(dir, 10); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("Read of a folder = %v", err)
	}
	if _, err := Read(filepath.Join(dir, "none"), 10); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Read of a missing file = %v", err)
	}
}

func TestReadDirN(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"b", "a", "c"} {
		write(t, filepath.Join(dir, name), name)
	}
	names := func(entries []os.DirEntry) []string {
		out := []string{}
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	entries, more, err := ReadDirN(dir, 3)
	if err != nil || more || !slices.Equal(names(entries), []string{"a", "b", "c"}) {
		t.Fatalf("ReadDirN(3) = %v, %v, %v", names(entries), more, err)
	}
	if _, more, err := ReadDirN(dir, 2); err != nil || !more {
		t.Fatalf("ReadDirN(2): more = %v, err = %v", more, err)
	}
	if _, more, err := ReadDirN(dir, 0); err != nil || !more {
		t.Fatalf("ReadDirN(0) of a full folder: more = %v, err = %v", more, err)
	}
	empty := t.TempDir()
	for _, n := range []int{0, 3} {
		if entries, more, err := ReadDirN(empty, n); len(entries) != 0 || more || err != nil {
			t.Fatalf("ReadDirN(empty, %d) = %v, %v, %v", n, entries, more, err)
		}
	}
	if _, _, err := ReadDirN(filepath.Join(dir, "a"), 3); !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("ReadDirN of a file = %v, want ENOTDIR", err)
	}
	if _, _, err := ReadDirN(filepath.Join(dir, "none"), 3); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ReadDirN of a missing folder = %v", err)
	}
}
