//go:build unix

package mixscan

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

// TestUmbrellaFileNeverBlocksOnAFIFO: a FIFO named mix.exs is an error, never a blocking read
// (GO-20: an Elixir-mode fetch-rules hung there).
func TestUmbrellaFileNeverBlocksOnAFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mix.exs")
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() { _, err := UmbrellaFile(path); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, fileio.ErrNotRegular) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("UmbrellaFile blocked on a FIFO")
	}
}
