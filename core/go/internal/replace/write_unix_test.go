//go:build linux || darwin

package replace

import (
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
)

// limitFileSize makes a write past limit bytes fail with EFBIG, for this test.
func limitFileSize(t *testing.T, limit uint64) {
	t.Helper()
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	signal.Ignore(syscall.SIGXFSZ) // the default action of the signal ends the process
	low := old
	low.Cur = limit
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &low); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
			t.Error(err)
		}
		signal.Reset(syscall.SIGXFSZ)
	})
}

func TestWriteModes(t *testing.T) {
	old := syscall.Umask(0o022)
	t.Cleanup(func() { syscall.Umask(old) })
	for _, row := range []struct {
		name            string
		parents, parent os.FileMode
	}{
		{"open parents", 0o777, 0o755},
		{"private parents", 0o700, 0o700},
	} {
		t.Run(row.name, func(t *testing.T) {
			base := t.TempDir()
			dir := filepath.Join(base, "parent", "state")
			if err := Write(dir, "s.json", []byte("{}"), row.parents); err != nil {
				t.Fatalf("Write: %v", err)
			}
			for path, want := range map[string]os.FileMode{
				filepath.Join(base, "parent"): row.parent,
				dir:                           0o700,
				filepath.Join(dir, "s.json"):  0o600,
			} {
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if got := info.Mode().Perm(); got != want {
					t.Errorf("mode of %s = %o, want %o", path, got, want)
				}
			}
		})
	}
	t.Run("existing folder keeps its mode", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "state")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := Write(dir, "s.json", []byte("{}"), 0o700); err != nil {
			t.Fatalf("Write: %v", err)
		}
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o755 {
			t.Errorf("mode of an existing folder = %o, want 755", got)
		}
	})
	// The temp file is made under the umask, so only the chmod gives the documented mode here.
	t.Run("umask that masks the owner", func(t *testing.T) {
		dir := t.TempDir()
		prev := syscall.Umask(0o400)
		t.Cleanup(func() { syscall.Umask(prev) })
		if err := Write(dir, "s.json", []byte("{}"), 0o700); err != nil {
			t.Fatalf("Write: %v", err)
		}
		info, err := os.Stat(filepath.Join(dir, "s.json"))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("mode of s.json = %o, want 600", got)
		}
	})
}
