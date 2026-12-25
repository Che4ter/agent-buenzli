package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A link to the test binary named git is a child that prints its PWD and exits.
func init() {
	if filepath.Base(os.Args[0]) != "git" {
		return
	}
	fmt.Print(os.Getenv("PWD"))
	os.Exit(0)
}

func TestGitInSetsPWD(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a link named git, and Windows has no PWD to keep")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, dir := t.TempDir(), t.TempDir()
	if err := os.Symlink(self, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("PWD", bin)
	if got, err := gitIn(t.Context(), dir, "version"); got != dir || err != nil {
		t.Errorf("PWD of git in %q = %q, %v, want the folder", dir, got, err)
	}
}
