//go:build windows

package replace

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The target is held open WITHOUT FILE_SHARE_DELETE (Go's os.Open shares delete, so the handle is made
// with CreateFile), so the first renames fail with a sharing violation or access denied. The hook
// releases the handle after the third failed attempt: the rename must have retried and then succeed.
func TestRetryFiresWhileAnotherHandleHoldsTheTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")
	from := filepath.Join(dir, "tmp")
	if err := os.WriteFile(target, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(from, []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	held := true
	t.Cleanup(func() {
		if held {
			syscall.CloseHandle(h)
		}
	})
	retries := 0
	onRetry := func(attempt int) {
		retries = attempt
		if attempt == 3 && held {
			held = false
			syscall.CloseHandle(h)
		}
	}
	if err := renameRetrying(from, target, onRetry); err != nil {
		t.Fatalf("renameRetrying(%q, %q): %v (after %d retries)", from, target, err, retries)
	}
	if retries != 3 {
		t.Errorf("retried %d times, want 3 (the hold must have made the first renames fail)", retries)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "new\n" {
		t.Errorf("target %q, %v", data, err)
	}
}
