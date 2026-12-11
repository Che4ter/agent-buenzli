//go:build !windows

package project

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
)

// A timed-out git must not leave the processes it started behind (a hook or alias child).
func TestRunGitTimeoutKillsChildren(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	fakegit.Install(t, fakegit.Rule{Sub: "*", Sleep: 30 * time.Second, ChildPID: pidFile})
	_, _, _, err := RunGit(context.Background(), t.TempDir(), []string{"status"}, 300*time.Millisecond, false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	raw, rerr := os.ReadFile(pidFile)
	if rerr != nil {
		t.Fatalf("the fake git never started its child: %v", rerr)
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if perr != nil {
		t.Fatal(perr)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("child %d of the timed-out git is still running", pid)
}

// A caller that cancels its context mid-call stops git like a timeout does: the process group is
// killed and RunGit returns context.Canceled (IDIOM-3; the per-call timeout stays the bound).
func TestRunGitParentCancelKillsChildren(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	fakegit.Install(t, fakegit.Rule{Sub: "*", Sleep: 30 * time.Second, ChildPID: pidFile})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for range 100 {
			if _, err := os.Stat(pidFile); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		cancel()
	}()
	started := time.Now()
	_, _, code, err := RunGit(ctx, t.TempDir(), []string{"status"}, 20*time.Second, false)
	if !errors.Is(err, context.Canceled) || code != -1 {
		t.Fatalf("err = %v, code %d, want Canceled and -1", err, code)
	}
	if d := time.Since(started); d > 10*time.Second {
		t.Fatalf("a cancelled git ran on for %v", d)
	}
	raw, rerr := os.ReadFile(pidFile)
	if rerr != nil {
		t.Fatalf("the fake git never started its child: %v", rerr)
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if perr != nil {
		t.Fatal(perr)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("child %d of the cancelled git is still running", pid)
}
