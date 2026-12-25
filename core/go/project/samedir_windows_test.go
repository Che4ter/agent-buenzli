//go:build windows

package project

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// shortName is the 8.3 spelling of the existing path long.
func shortName(t *testing.T, long string) string {
	t.Helper()
	p, err := syscall.UTF16PtrFromString(long)
	if err != nil {
		t.Fatal(err)
	}
	n, err := syscall.GetShortPathName(p, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, n)
	n, err = syscall.GetShortPathName(p, &buf[0], uint32(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	return syscall.UTF16ToString(buf[:n])
}

func TestSameDirShortName(t *testing.T) {
	long := filepath.Join(t.TempDir(), "a folder with a long name")
	if err := os.MkdirAll(long, 0o755); err != nil {
		t.Fatal(err)
	}
	short := shortName(t, long)
	if short == long {
		t.Skip("8.3 short names are disabled on this volume")
	}
	if !SameDir(long)(short) {
		t.Errorf("SameDir(%s)(%s) = false", long, short)
	}
}

func TestRelLetterCase(t *testing.T) {
	root := t.TempDir()
	if got, ok := Rel(strings.ToUpper(root), filepath.Join(strings.ToLower(root), "sub", "a.go")); !ok || got != "sub/a.go" {
		t.Errorf("Rel = %q, %v, want sub/a.go, true", got, ok)
	}
}
