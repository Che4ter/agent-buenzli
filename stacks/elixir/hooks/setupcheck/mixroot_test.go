package setupcheck

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMixRootFindsTheNearestAndTheUmbrellaRoot(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(base, "mix.exs"), "defmodule U.MixProject do\n  def project, do: [apps_path: \"apps\"]\nend\n")
	writeFile(t, filepath.Join(base, "apps", "web", "mix.exs"), "")
	writeFile(t, filepath.Join(base, "backend", "mix.exs"), "")
	if err := os.MkdirAll(filepath.Join(base, "backend", "lib", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	// top = base plays the Git toplevel
	for start, want := range map[string]string{
		filepath.Join(base, "apps", "web"): base,
		filepath.Join(base, "apps"):        base,
	} {
		t.Run(filepath.Base(start), func(t *testing.T) {
			os.MkdirAll(start, 0o755)
			if got, err := MixRoot(context.Background(), start, base); err != nil || got != want {
				t.Errorf("MixRoot(context.Background(), %s) = %q, %v; want %q", start, got, err, want)
			}
		})
	}
	if got, err := MixRoot(context.Background(), base+"/backend/lib/x", base); err != nil || got != filepath.Join(base, "backend") {
		t.Errorf("nearest root: %q, %v", got, err)
	}
}

func TestMixRootNoMixExsAndNoDirectoryAreAbsentWithoutError(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	if got, err := MixRoot(context.Background(), base, base); got != "" || err != nil {
		t.Errorf("no mix.exs: %q, %v", got, err)
	}
	if got, err := MixRoot(context.Background(), filepath.Join(base, "missing"), base); got != "" || err != nil {
		t.Errorf("no folder: %q, %v", got, err)
	}
	writeFile(t, filepath.Join(base, "afile"), "x")
	if got, err := MixRoot(context.Background(), filepath.Join(base, "afile"), base); got != "" || err != nil {
		t.Errorf("a file as start: %q, %v", got, err)
	}
}

// A folder that cannot be searched is an error (rule INPUT-01), not a silent "absent".
func TestMixRootStatErrorIsReturned(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder permission that holds")
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	sub := filepath.Join(base, "sub")
	writeFile(t, filepath.Join(sub, "mix.exs"), "")
	if err := os.Chmod(sub, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(sub, 0o755) })
	if got, err := MixRoot(context.Background(), sub, base); got != "" || err == nil {
		t.Errorf("got %q, %v; want an error", got, err)
	}
}

func TestMixRootFoundDespiteAnErrorWins(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder permission that holds")
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	writeFile(t, filepath.Join(base, "mix.exs"), "")
	sub := filepath.Join(base, "sub")
	writeFile(t, filepath.Join(sub, "x"), "")
	os.Chmod(sub, 0)
	t.Cleanup(func() { os.Chmod(sub, 0o755) })
	if got, err := MixRoot(context.Background(), sub, base); got != base || err != nil {
		t.Errorf("got %q, %v", got, err)
	}
}

// A start folder that cannot be reached is an error too (rule INPUT-01), not a silent "absent".
func TestMixRootUnreachableStartIsAnError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder permission that holds")
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	parent := filepath.Join(base, "locked")
	writeFile(t, filepath.Join(parent, "sub", "x"), "")
	os.Chmod(parent, 0)
	t.Cleanup(func() { os.Chmod(parent, 0o755) })
	if got, err := MixRoot(context.Background(), filepath.Join(parent, "sub"), base); got != "" || err == nil {
		t.Errorf("got %q, %v; want an error", got, err)
	}
}

// TestWalkStopsBelowTheHomeOfProjectHomeDir: outside Git the walk stops below the home folder of
// project.HomeDir, the one home lookup: $HOME, else USERPROFILE on Windows.
func TestWalkStopsBelowTheHomeOfProjectHomeDir(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, "mix.exs"), "")
	start := filepath.Join(home, "notes", "x")
	if err := os.MkdirAll(start, 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", home)
	} else {
		t.Setenv("HOME", home)
	}
	if root, err := MixRoot(context.Background(), start, ""); root != "" || err != nil {
		t.Fatalf("MixRoot = %q, %v: the home folder is never a Mix root", root, err)
	}
}
