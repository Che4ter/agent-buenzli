//go:build windows

package logappend

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// holdUnshared opens path without sharing it and returns the function that lets it go.
func holdUnshared(t *testing.T, path string) (release func()) {
	t.Helper()
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	held := true
	release = func() {
		if held {
			held = false
			_ = syscall.CloseHandle(h) // a test handle opened for reading
		}
	}
	t.Cleanup(release)
	return release
}

// TestLineWaitsForAHeldFile: a file that another handle holds unshared is written once it is free,
// and one that stays held is given up after the bound.
func TestLineWaitsForAHeldFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hook.log")
	if err := os.WriteFile(path, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	release := holdUnshared(t, path)
	retries := 0
	err := appendRetrying(path, []byte("new\n"), func(attempt int) {
		if retries = attempt; attempt == 3 {
			release()
		}
	})
	if err != nil || retries != 3 {
		t.Errorf("appendRetrying(held for 3 attempts) = %v after %d retries, want nil after 3", err, retries)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "old\nnew\n" {
		t.Errorf("the log holds %q, %v, want both lines", data, err)
	}
	holdUnshared(t, path)
	retries = 0
	if err := appendRetrying(path, []byte("lost\n"), func(attempt int) { retries = attempt }); err == nil || retries != attempts {
		t.Errorf("appendRetrying(held for good) = %v after %d retries, want an error after %d", err, retries, attempts)
	}
}
