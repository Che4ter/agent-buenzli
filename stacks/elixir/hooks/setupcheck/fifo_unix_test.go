//go:build unix

package setupcheck

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

func mkfifo(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
}

func within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s blocked on a FIFO", what)
	}
}

// TestReadersNeverBlockOnAFIFO: a FIFO mix.lock, apps/*/mix.exs or rule file is skipped, never a
// blocking read that holds a detector past the setup deadline.
func TestReadersNeverBlockOnAFIFO(t *testing.T) {
	root := t.TempDir()
	mkfifo(t, filepath.Join(root, "mix.lock"))
	within(t, "PinnedVersion", func() {
		if _, err := PinnedVersion(root); !errors.Is(err, fileio.ErrNotRegular) {
			t.Errorf("PinnedVersion err = %v", err)
		}
	})
	if err := os.WriteFile(filepath.Join(root, "mix.exs"), []byte("defmodule A.MixProject do\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mkfifo(t, filepath.Join(root, "apps", "x", "mix.exs"))
	within(t, "hasDependency", func() {
		if hasDependency(context.Background(), root) {
			t.Error("no dependency in a FIFO")
		}
	})
	rule := filepath.Join(root, ".claude", "rules", "a.md")
	mkfifo(t, rule)
	within(t, "ruleHeader", func() {
		if ruleHeader(context.Background(), rule) != "" {
			t.Error("a FIFO has no header")
		}
	})
}
