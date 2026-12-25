//go:build unix

package fetchrules

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A cache folder keeps the umask's mode; the stamp in it is owner-only.
func TestWriteStampModes(t *testing.T) {
	old := syscall.Umask(0o022)
	t.Cleanup(func() { syscall.Umask(old) })
	dest := filepath.Join(t.TempDir(), "cache")
	if err := writeStamp(dest, "core", strings.Repeat("0", 40)); err != nil {
		t.Fatalf("writeStamp: %v", err)
	}
	for path, want := range map[string]os.FileMode{
		dest:                                  0o755,
		filepath.Dir(stampPath(dest, "core")): 0o755,
		stampPath(dest, "core"):               0o600,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("mode of %s = %o, want %o", path, got, want)
		}
	}
}
