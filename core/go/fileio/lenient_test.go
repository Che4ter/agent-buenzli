package fileio

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func realTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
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
