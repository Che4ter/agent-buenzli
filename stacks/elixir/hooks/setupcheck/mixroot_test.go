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

// TestWalkStopsBelowTheHomeOfUserdirsHome: outside Git the walk stops below the home folder of
// userdirs.Home, the one home lookup: $HOME, else USERPROFILE on Windows.
func TestWalkStopsBelowTheHomeOfUserdirsHome(t *testing.T) {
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

// symlink links name to target, or skips the test where the OS refuses (Windows without the
// privilege).
func symlink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("no symlink: %v", err)
	}
}

func setHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

const umbrellaMix = "defmodule U.MixProject do\n  def project, do: [apps_path: \"apps\"]\nend\n"

// TestWalkStopsBelowHomeOtherSpelling: without Git the walk, the umbrella climb included, stops
// below $HOME however the start or $HOME is spelled (here through a link).
func TestWalkStopsBelowHomeOtherSpelling(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, link := filepath.Join(base, "home"), filepath.Join(base, "link")
	writeFile(t, filepath.Join(home, "mix.exs"), umbrellaMix)
	writeFile(t, filepath.Join(home, "apps", "web", "mix.exs"), "")
	for _, d := range []string{filepath.Join(home, "notes", "x"), filepath.Join(home, "apps", "web", "lib")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	symlink(t, home, link)
	for _, c := range []struct{ name, home, start, want string }{
		{"HOME=home, start through the link", home, filepath.Join(link, "notes", "x"), ""},
		{"HOME=link, start under home", link, filepath.Join(home, "notes", "x"), ""},
		{"umbrella in HOME not taken", home, filepath.Join(link, "apps", "web", "lib"), filepath.Join(link, "apps", "web")},
	} {
		t.Run(c.name, func(t *testing.T) {
			setHome(t, c.home)
			if root, err := MixRoot(context.Background(), c.start, ""); root != c.want || err != nil {
				t.Errorf("MixRoot(%s) = %q, %v; want %q", c.start, root, err, c.want)
			}
		})
	}
}

// TestWalkStopsAtTopOtherSpelling: the walk stops at the Git top however the start spells it; the
// link sits beside repo inside outer, so a string compare climbs on to outer/mix.exs.
func TestWalkStopsAtTopOtherSpelling(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outer := filepath.Join(base, "outer")
	repo, link := filepath.Join(outer, "repo"), filepath.Join(outer, "link")
	writeFile(t, filepath.Join(outer, "mix.exs"), "")
	if err := os.MkdirAll(filepath.Join(repo, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	symlink(t, repo, link)
	if root, err := MixRoot(context.Background(), filepath.Join(link, "a"), repo); root != "" || err != nil {
		t.Errorf("MixRoot = %q, %v; want the walk to stop at the top", root, err)
	}
}

// TestWalkHomeMissing: a $HOME that does not exist bounds nothing; the walk finds the root.
func TestWalkHomeMissing(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(base, "mix.exs"), "")
	start := filepath.Join(base, "a", "b")
	if err := os.MkdirAll(start, 0o755); err != nil {
		t.Fatal(err)
	}
	setHome(t, filepath.Join(base, "missing"))
	if root, err := MixRoot(context.Background(), start, ""); root != base || err != nil {
		t.Errorf("MixRoot = %q, %v; want %q", root, err, base)
	}
}

// TestWalkNeverProbesFSRoot: without Git a start outside $HOME climbs to, but never probes, the
// file-system root.
func TestWalkNeverProbesFSRoot(t *testing.T) {
	setHome(t, t.TempDir())
	start := filepath.Join(t.TempDir(), "a", "b")
	if err := os.MkdirAll(start, 0o755); err != nil {
		t.Fatal(err)
	}
	var probed []string
	walkRoot(context.Background(), start, "", func(p string) bool {
		probed = append(probed, p)
		return false
	})
	if len(probed) == 0 {
		t.Fatal("nothing probed")
	}
	for _, p := range probed {
		if d := filepath.Dir(p); filepath.Dir(d) == d {
			t.Errorf("probed %s in the file-system root", p)
		}
	}
}

func TestMixRootAppsPathSpellings(t *testing.T) {
	for _, value := range []string{"apps", "apps/", "./apps", ""} {
		t.Run(value, func(t *testing.T) {
			base := t.TempDir()
			writeFile(t, filepath.Join(base, "mix.exs"), "defmodule U.MixProject do\n  def project, do: [apps_path: \""+value+"\"]\nend\n")
			writeFile(t, filepath.Join(base, "apps", "x", "mix.exs"), "defmodule X.MixProject do\nend\n")
			start := filepath.Join(base, "apps", "x")
			if got, err := MixRoot(t.Context(), start, base); err != nil || got != base {
				t.Errorf("MixRoot(%s) = %q, %v; want %q", start, got, err, base)
			}
		})
	}
}
