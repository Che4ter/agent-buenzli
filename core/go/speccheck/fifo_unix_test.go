//go:build unix

package speccheck

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestLoadGlobsNeverBlocksOnAFIFO: a FIFO named buenzli.toml is an error and the defaults, never a
// blocking read (GO-3: core.spec_phase reads it on every post_edit and hung until the harness
// timeout); a FIFO spec is a note, not a hang.
func TestLoadGlobsNeverBlocksOnAFIFO(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"buenzli.toml", "s.md"} {
		if err := syscall.Mkfifo(filepath.Join(root, name), 0o644); err != nil {
			t.Skipf("mkfifo: %v", err)
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := LoadGlobs(root); err == nil {
			t.Error("a FIFO config is an error")
		}
		if _, _, err := ReadCapped(filepath.Join(root, "s.md")); err == nil {
			t.Error("a FIFO spec is an error")
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a reader blocked on a FIFO")
	}
}
