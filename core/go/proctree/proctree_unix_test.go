//go:build !windows

package proctree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// alive reports whether the process pid exists.
func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// TestRunKillsProcessOnly: with Process, the child runs in the caller's process group (a harness
// that kills the hook's group reaches it) and the deadline ends the child alone.
func TestRunKillsProcessOnly(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), deadline)
	defer cancel()
	cmd, pidFile := helperCmd(ctx, t, "tree")
	cmd.WaitDelay = 2 * time.Second
	if err := Run(ctx, cmd, Process); err == nil {
		t.Error("Run(tree, Process) = nil, want the error of a killed child")
	}
	pid := leafPID(t, pidFile)
	got, err := syscall.Getpgid(pid)
	if err != nil {
		t.Fatalf("Getpgid(%d) of the leaf after the deadline: %v, want it alive", pid, err)
	}
	if want := syscall.Getpgrp(); got != want {
		t.Errorf("Getpgid(%d) = %d, want the caller's group %d", pid, got, want)
	}
}

// TestCancelAfterExitIsProcessDone: a cancel once the group is gone reports os.ErrProcessDone, the
// error exec.Cmd.Cancel expects for a process that already ended.
func TestCancelAfterExitIsProcessDone(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "exit 0")
	cmd.WaitDelay = time.Second
	if err := Run(t.Context(), cmd, Group); err != nil {
		t.Fatalf("Run(exit 0) = %v", err)
	}
	if err := cmd.Cancel(); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("Cancel() after exit = %v, want os.ErrProcessDone", err)
	}
}
