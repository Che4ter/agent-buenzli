//go:build !windows

package proctree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestConfineKillsGrandchildren: after the deadline the child's background process is gone too.
func TestConfineKillsGrandchildren(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "child.pid")
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 60 &\necho $! > '"+marker+"'\nwait")
	Confine(cmd)
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err == nil {
		t.Fatal("Run() = nil, want a kill error")
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	for range 30 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatal("the grandchild survived the deadline")
}

// TestCancelAfterExitIsProcessDone: a cancel once the group is gone reports os.ErrProcessDone, the
// error exec.Cmd.Cancel expects for a process that already ended.
func TestCancelAfterExitIsProcessDone(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "exit 0")
	Confine(cmd)
	if err := cmd.Run(); err != nil {
		t.Fatalf("Run() = %v", err)
	}
	if err := cmd.Cancel(); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("Cancel() after exit = %v, want os.ErrProcessDone", err)
	}
}
