package gitrun

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A copy of the test binary named git is a child that prints its PWD and its GITRUN_KEPT and exits.
// It asks for no variable, so that a child that lost the environment does not run the tests again.
func init() {
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") != "git" {
		return
	}
	fmt.Print(os.Getenv("PWD"), "|", os.Getenv("GITRUN_KEPT"))
	os.Exit(0)
}

// installProbe puts the copy first on PATH.
func installProbe(t *testing.T) {
	t.Helper()
	self, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	defer self.Close()
	bin := t.TempDir()
	name := "git"
	if runtime.GOOS == "windows" {
		name = "git.exe"
	}
	out, err := os.OpenFile(filepath.Join(bin, name), os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, self); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
}

// The child of RunEnv gets the PWD of its folder; childenv holds the cases.
func TestRunEnvSetsPWD(t *testing.T) {
	installProbe(t)
	dir := realTemp(t)
	stale := realTemp(t)
	t.Setenv("PWD", stale)
	t.Setenv("GITRUN_KEPT", "yes")
	want := dir + "|yes"
	if runtime.GOOS == "windows" { // Windows has no PWD to keep: os/exec leaves it alone there
		want = stale + "|yes"
	}
	out, _, code, err := RunEnv(t.Context(), dir, os.Environ(), []string{"version"}, 0)
	if err != nil || code != 0 || string(out) != want {
		t.Errorf("RunEnv(%q) = %q, %d, %v, want %q", dir, out, code, err, want)
	}
}
