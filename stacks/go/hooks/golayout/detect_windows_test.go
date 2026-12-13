//go:build windows

package golayout

import (
	"context"
	"path/filepath"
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

// TestModuleRootHomeShortName: a start spelled with 8.3 short names under a long-named $HOME that
// holds go.mod stops below $HOME.
func TestModuleRootHomeShortName(t *testing.T) {
	base := build(t, map[string]string{"a home with a long name/go.mod": "module x\n", "a home with a long name/project folder/a/x.go": pkg("a")})
	home := filepath.Join(base, "a home with a long name")
	start := shortName(t, filepath.Join(home, "project folder", "a"))
	if start == filepath.Join(home, "project folder", "a") {
		t.Skip("8.3 short names are disabled on this volume")
	}
	setHome(t, home)
	if got, err := ModuleRoot(context.Background(), start, ""); err != nil || got != "" {
		t.Errorf("ModuleRoot(%s) = %q, %v; want \"\", nil", start, got, err)
	}
}
