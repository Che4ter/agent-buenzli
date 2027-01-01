//go:build unix

package fetchrules

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
)

func TestWriteFileModeFollowsTheUmask(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	path := filepath.Join(t.TempDir(), "x.md")
	if err := writeFile(path, "a\n"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o644 { // mkstemp's 0600 would be wrong: 0666 & ~umask
		t.Errorf("mode %v, %v", fi.Mode(), err)
	}
}

// TestConfigFIFOIsRefused: a FIFO named buenzli.toml is refused, never a blocking read.
func TestConfigFIFOIsRefused(t *testing.T) {
	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, projconfig.Name), 0o644); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() { _, err := projconfig.Load(root); done <- err }()
	select {
	case err := <-done:
		if err == nil || err.Error() != "buenzli.toml is not a regular file" {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Load blocked on a FIFO")
	}
}

// TestRemoveStaleNamesTheFolder: a stale cache folder that cannot be removed is an error naming it, not a later rename failure.
func TestRemoveStaleNamesTheFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes anything")
	}
	target := filepath.Join(t.TempDir(), "stale")
	locked := filepath.Join(target, "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	err := removeStale(target)
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("err = %v", err)
	}
	if err := os.Chmod(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := removeStale(target); err != nil || lexists(target) {
		t.Fatalf("removable: %v", err)
	}
}

// TestPlaceFolderNamesAStaleTargetItCannotRemove: placeFolder over a stale cache folder that
// cannot be removed (a 0500 subfolder) returns the error naming that folder, instead of dropping
// it and failing later on the rename.
func TestPlaceFolderNamesAStaleTargetItCannotRemove(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes anything")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	dest, out, p := t.TempDir(), t.TempDir(), "core/rules"
	if err := os.MkdirAll(filepath.Join(out, p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, p, "a.md"), []byte("# fresh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want, err := treeSHAOf(context.Background(), out, p)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dest, p)
	locked := filepath.Join(target, "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "f"), []byte("stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	err = fetcher{}.placeFolder(context.Background(), dest, out, p, "0123456789abcdef0123456789abcdef01234567", want)
	// the old code went on to the rename, whose error names the extracted folder and the target
	if err == nil || !strings.Contains(err.Error(), "permission denied") || !strings.Contains(err.Error(), target) || strings.Contains(err.Error(), out) {
		t.Fatalf("err = %v, want the removal error naming only %s", err, target)
	}
}

// A generated file that cannot be read is not called hand-written: its header is not known.
func TestUnreadableGeneratedFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	repo, _ := playbook(t)
	cacheEnv(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	root := androidProject(t, repo)
	if code, _, errs := runMain(t, root); code != 0 {
		t.Fatalf("write = %d %q", code, errs)
	}
	if err := os.Chmod(filepath.Join(root, ".claude", "rules", "android-b.md"), 0); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"--check"}} {
		code, _, errs := runMain(t, root, args...)
		if code != 2 || strings.Contains(errs, "hand-written") || !strings.Contains(errs, "fetch-rules: open ") || !strings.Contains(errs, "android-b.md: permission denied") {
			t.Errorf("fetch-rules %v = %d %q, want 2 and why the file cannot be read", args, code, errs)
		}
	}
}
