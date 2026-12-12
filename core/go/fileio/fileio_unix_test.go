//go:build unix

package fileio

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Mkfifo makes a FIFO at path; a test of a reader that must not block on one.
func mkfifo(t *testing.T, path string) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
}

func TestReadAndHeadNeverBlockOnAFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "buenzli.toml")
	mkfifo(t, path)
	done := make(chan [2]error, 1)
	go func() {
		_, e1 := Read(path, 10)
		_, e2 := Head(path, 10)
		done <- [2]error{e1, e2}
	}()
	select {
	case errs := <-done:
		for _, err := range errs {
			if !errors.Is(err, ErrNotRegular) {
				t.Fatalf("err = %v, want ErrNotRegular", err)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a reader blocked on a FIFO")
	}
}

func TestReadDirNNeverBlocksOnAFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules")
	mkfifo(t, path)
	done := make(chan error, 1)
	go func() {
		_, _, err := ReadDirN(path, 3)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, syscall.ENOTDIR) {
			t.Fatalf("err = %v, want ENOTDIR", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadDirN blocked on a FIFO")
	}
}
