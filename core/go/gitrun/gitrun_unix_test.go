//go:build !windows

package gitrun

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
)

// readChildPID reads the pid the fake git wrote for its child and kills that child when the test ends.
func readChildPID(t *testing.T, pidFile string) int {
	t.Helper()
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the fake git never started its child: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

// startTime is a timeout that leaves the fake git time to start its child on a busy machine.
const startTime = 2 * time.Second

// git runs in the caller's process group, so a harness that kills the hook's group reaches git and
// every process git started.
func TestRunRunsInCallerGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	fakegit.Install(t, fakegit.Rule{Sub: "*", Sleep: 30 * time.Second, ChildPID: pidFile})
	_, _, _, err := Run(t.Context(), t.TempDir(), []string{"status"}, startTime, false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run(status) err = %v, want DeadlineExceeded", err)
	}
	pid := readChildPID(t, pidFile)
	got, err := syscall.Getpgid(pid)
	if err != nil {
		t.Fatalf("Getpgid(%d) of the timed-out git's child: %v", pid, err)
	}
	if want := syscall.Getpgrp(); got != want {
		t.Fatalf("Getpgid(%d) = %d, want the caller's group %d", pid, got, want)
	}
}

// A timed-out git returns within WaitDelay although a process it started still holds its stdout.
func TestRunTimeoutReturnsWithLeftoverChild(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	fakegit.Install(t, fakegit.Rule{Sub: "*", Sleep: 30 * time.Second, ChildPID: pidFile, ChildKeepsStdout: true})
	const timeout = startTime
	started := time.Now()
	_, _, code, err := Run(t.Context(), t.TempDir(), []string{"status"}, timeout, false)
	elapsed := time.Since(started)
	readChildPID(t, pidFile)
	if !errors.Is(err, context.DeadlineExceeded) || code != -1 {
		t.Fatalf("Run(status) err = %v, code %d, want DeadlineExceeded and -1", err, code)
	}
	if limit := timeout + gitWaitDelay + time.Second; elapsed > limit {
		t.Fatalf("Run(status) returned after %v, want at most %v", elapsed, limit)
	}
}

// A caller that cancels its context mid-call stops git like a timeout does and Run returns
// context.Canceled within WaitDelay, although a process git started still holds its stdout.
func TestRunParentCancelReturns(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	fakegit.Install(t, fakegit.Rule{Sub: "*", Sleep: 30 * time.Second, ChildPID: pidFile, ChildKeepsStdout: true})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cancelled := make(chan time.Time, 1)
	go func() {
		for range 100 {
			if _, err := os.Stat(pidFile); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		cancelled <- time.Now()
		cancel()
	}()
	_, _, code, err := Run(ctx, t.TempDir(), []string{"status"}, 20*time.Second, false)
	returned := time.Now()
	readChildPID(t, pidFile)
	if !errors.Is(err, context.Canceled) || code != -1 {
		t.Fatalf("Run(status) err = %v, code %d, want Canceled and -1", err, code)
	}
	if d, limit := returned.Sub(<-cancelled), gitWaitDelay+time.Second; d > limit {
		t.Fatalf("Run(status) returned %v after the cancel, want at most %v", d, limit)
	}
}

// A git that ends by SIGINT while the caller's ctx is cancelled a moment later (a terminal Ctrl-C
// reaches both) is reported as the cancel, not as a failed git.
func TestRunSignalledWaitsForCancel(t *testing.T) {
	if signal.Ignored(syscall.SIGINT) {
		t.Skip("SIGINT is ignored in this process (a background job of a shell without job control): the fake git inherits that and cannot end by SIGINT")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nkill -INT $$\nexec sleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	_, _, code, err := Run(ctx, t.TempDir(), []string{"status"}, 20*time.Second, false)
	if !errors.Is(err, context.Canceled) || code != -1 {
		t.Fatalf("Run(status) err = %v, code %d, want Canceled and -1", err, code)
	}
}
