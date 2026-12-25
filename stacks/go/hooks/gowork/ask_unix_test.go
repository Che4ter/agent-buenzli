//go:build unix

package gowork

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

// fakeGo puts a `go` first on PATH that runs the shell text script; dir holds it.
func fakeGo(t *testing.T, script string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/bin:/usr/bin")
	return dir
}

// childPID is the process id that the fake go wrote to child.pid in dir.
func childPID(t *testing.T, dir string) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "child.pid"))
	if err != nil {
		t.Fatalf("the fake go never started its child: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// startChild starts a child of the fake go that lives for a minute and holds its stdout.
const startChild = "sleep 60 &\necho $! > \"${0%/*}/child.pid\"\n"

// TestExcludesEndsAtLimit: a go that hangs ends at the limit with an error, its children with it.
func TestExcludesEndsAtLimit(t *testing.T) {
	dir := fakeGo(t, startChild+"wait\n")
	start := time.Now()
	got, err := excludes(t.Context(), dir, goEnv(), 2*time.Second)
	if got || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("excludes(hanging go) = %v, %v, want false, context.DeadlineExceeded", got, err)
	}
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("excludes(hanging go, 2 s) took %v, want it ended near the limit", took)
	}
	pid := childPID(t, dir)
	for range 50 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL) // clean up; the test has failed already
	t.Error("the child of the hanging go survived the limit")
}

// TestExcludesDoesNotWaitForALeftChild: a go that exits and leaves a child holding its stdout is
// waited for no longer than the wait delay of gotool.
func TestExcludesDoesNotWaitForALeftChild(t *testing.T) {
	dir := fakeGo(t, startChild+"echo off\n")
	got, err := excludes(t.Context(), dir, goEnv(), 20*time.Second)
	if got || !errors.Is(err, exec.ErrWaitDelay) {
		t.Errorf("excludes(go that leaves a child) = %v, %v, want false, exec.ErrWaitDelay", got, err)
	}
	_ = syscall.Kill(childPID(t, dir), syscall.SIGKILL) // clean up; it may have ended with the run
}

// TestWorkFileKeepsABoundedOutput: of an output larger than outputCap only the first bytes stay.
func TestWorkFileKeepsABoundedOutput(t *testing.T) {
	dir := fakeGo(t, "head -c "+strconv.Itoa(3*outputCap)+" /dev/zero | tr '\\0' a\n")
	got, err := workFile(t.Context(), dir, goEnv(), 20*time.Second)
	if err != nil || len(got) != outputCap {
		t.Errorf("workFile(go printing %d bytes) = %d bytes, %v, want %d, nil", 3*outputCap, len(got), err, outputCap)
	}
}
