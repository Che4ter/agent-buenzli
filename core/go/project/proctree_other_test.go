//go:build !windows

package project

import (
	"context"
	"errors"
	"os"
	"os/exec"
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

// git runs in the caller's process group, so a harness that kills the hook's group reaches git and
// every process git started.
func TestRunGitRunsInCallerGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	fakegit.Install(t, fakegit.Rule{Sub: "*", Sleep: 30 * time.Second, ChildPID: pidFile})
	_, _, _, err := RunGit(t.Context(), t.TempDir(), []string{"status"}, 300*time.Millisecond, false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("RunGit(status) err = %v, want DeadlineExceeded", err)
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
func TestRunGitTimeoutReturnsWithLeftoverChild(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	fakegit.Install(t, fakegit.Rule{Sub: "*", Sleep: 30 * time.Second, ChildPID: pidFile, ChildKeepsStdout: true})
	const timeout = 300 * time.Millisecond
	started := time.Now()
	_, _, code, err := RunGit(t.Context(), t.TempDir(), []string{"status"}, timeout, false)
	elapsed := time.Since(started)
	readChildPID(t, pidFile)
	if !errors.Is(err, context.DeadlineExceeded) || code != -1 {
		t.Fatalf("RunGit(status) err = %v, code %d, want DeadlineExceeded and -1", err, code)
	}
	if limit := timeout + gitWaitDelay + time.Second; elapsed > limit {
		t.Fatalf("RunGit(status) returned after %v, want at most %v", elapsed, limit)
	}
}

// A caller that cancels its context mid-call stops git like a timeout does and RunGit returns
// context.Canceled within WaitDelay, although a process git started still holds its stdout.
func TestRunGitParentCancelReturns(t *testing.T) {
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
	_, _, code, err := RunGit(ctx, t.TempDir(), []string{"status"}, 20*time.Second, false)
	returned := time.Now()
	readChildPID(t, pidFile)
	if !errors.Is(err, context.Canceled) || code != -1 {
		t.Fatalf("RunGit(status) err = %v, code %d, want Canceled and -1", err, code)
	}
	if d, limit := returned.Sub(<-cancelled), gitWaitDelay+time.Second; d > limit {
		t.Fatalf("RunGit(status) returned %v after the cancel, want at most %v", d, limit)
	}
}

// A git that ends by SIGINT while the caller's ctx is cancelled a moment later (a terminal Ctrl-C
// reaches both) is reported as the cancel, not as a failed git.
func TestRunGitSignalledWaitsForCancel(t *testing.T) {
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
	_, _, code, err := RunGit(ctx, t.TempDir(), []string{"status"}, 20*time.Second, false)
	if !errors.Is(err, context.Canceled) || code != -1 {
		t.Fatalf("RunGit(status) err = %v, code %d, want Canceled and -1", err, code)
	}
}

// TestAfterExit: AfterExit waits for the caller's cancel only for a child that a Ctrl-C may have
// ended (by a signal; with anyFailure also by a non-zero code) while ctx is live, at most signalGrace.
func TestAfterExit(t *testing.T) {
	if signal.Ignored(syscall.SIGINT) {
		t.Skip("SIGINT is ignored in this process (a background job of a shell without job control): the child inherits that and cannot end by SIGINT")
	}
	run := func(script string) error { return exec.Command("sh", "-c", script).Run() }
	exit1, signalled := run("exit 1"), run("kill -INT $$")
	done, cancelDone := context.WithCancel(t.Context())
	cancelDone()
	for _, c := range []struct {
		name       string
		runErr     error
		anyFailure bool
		ctx        func(t *testing.T) context.Context
		min, max   time.Duration
		wantErr    error
	}{
		{"a non-zero exit without anyFailure returns at once", exit1, false, live, 0, 200 * time.Millisecond, nil},
		{"a clean exit returns at once", nil, true, live, 0, 200 * time.Millisecond, nil},
		{"a done ctx returns at once", exit1, true, func(*testing.T) context.Context { return done }, 0, 200 * time.Millisecond, context.Canceled},
		{"a non-zero exit with anyFailure waits for the cancel", exit1, true, cancelledAfter100ms, 50 * time.Millisecond, 400 * time.Millisecond, context.Canceled},
		{"a non-zero exit with anyFailure and no cancel waits the grace", exit1, true, live, 400 * time.Millisecond, 1500 * time.Millisecond, nil},
		{"a signalled exit without anyFailure waits the grace", signalled, false, live, 400 * time.Millisecond, 1500 * time.Millisecond, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := c.ctx(t)
			t0 := time.Now()
			AfterExit(ctx, c.runErr, c.anyFailure)
			if d := time.Since(t0); d < c.min || d > c.max {
				t.Errorf("AfterExit took %v, want between %v and %v", d, c.min, c.max)
			}
			if err := ctx.Err(); !errors.Is(err, c.wantErr) {
				t.Errorf("ctx.Err() after AfterExit = %v, want %v", err, c.wantErr)
			}
		})
	}
}

// live is t.Context(): no cancel comes.
func live(t *testing.T) context.Context { return t.Context() }

// cancelledAfter100ms is t.Context() cancelled 100 ms from now.
func cancelledAfter100ms(t *testing.T) context.Context {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	time.AfterFunc(100*time.Millisecond, cancel)
	return ctx
}
