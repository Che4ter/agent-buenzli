package proctree

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// helperEnv makes the test binary act as a child process of these tests: "tree" starts "leaf" and
// waits for it, "tree-pipes" does so with a leaf that inherits stdout, "launch" starts "leaf" and
// exits, "leaf" sleeps for a minute. helperPID names the file that gets the leaf's process id.
const (
	helperEnv = "PROCTREE_TEST_HELPER"
	helperPID = "PROCTREE_TEST_PID"
)

func TestMain(m *testing.M) {
	if role := os.Getenv(helperEnv); role != "" {
		if err := helper(role); err != nil {
			fmt.Fprintln(os.Stderr, "proctree helper:", err)
			os.Exit(99)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func helper(role string) error {
	if role == "leaf" {
		time.Sleep(time.Minute)
		return nil
	}
	// Run on Windows puts this process into its job right after the start; a leaf started before
	// that would be outside (the race window named in proctree_windows.go).
	time.Sleep(100 * time.Millisecond)
	self, err := os.Executable()
	if err != nil {
		return err
	}
	leaf := exec.Command(self)
	leaf.Env = append(os.Environ(), helperEnv+"=leaf")
	if role == "tree-pipes" {
		leaf.Stdout = os.Stdout
	}
	if err := leaf.Start(); err != nil {
		return err
	}
	// A rename, so that a reader never sees half a number.
	file := os.Getenv(helperPID)
	if err := os.WriteFile(file+".tmp", []byte(strconv.Itoa(leaf.Process.Pid)), 0o600); err != nil {
		return err
	}
	if err := os.Rename(file+".tmp", file); err != nil {
		return err
	}
	if role == "launch" {
		return nil
	}
	return leaf.Wait()
}

// helperCmd is the test binary in the given role under ctx, with its stdout read through a pipe,
// and the file its leaf's process id goes to.
func helperCmd(ctx context.Context, t *testing.T, role string) (cmd *exec.Cmd, pidFile string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pidFile = filepath.Join(t.TempDir(), "leaf.pid")
	cmd = exec.CommandContext(ctx, self)
	cmd.Env = append(os.Environ(), helperEnv+"="+role, helperPID+"="+pidFile)
	cmd.Stdout = io.Discard // not a file: exec reads the child through a pipe
	return cmd, pidFile
}

// leafPID reads the leaf's process id and ends the leaf when the test ends.
func leafPID(t *testing.T, pidFile string) int {
	t.Helper()
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the child never started its leaf: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !alive(pid) {
			return
		}
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill() // it may have ended since; it ends by itself within a minute
		}
	})
	return pid
}

// goneWithin reports whether the process pid ends within d.
func goneWithin(pid int, d time.Duration) bool {
	for end := time.Now().Add(d); alive(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

// deadline is long enough for a child to start its leaf on a slow machine.
const deadline = 3 * time.Second

// TestRunKillsTree: with Group and Session, the deadline ends what the child started, too.
func TestRunKillsTree(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		scope Scope
	}{{"Group", Group}, {"Session", Session}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), deadline)
			defer cancel()
			cmd, pidFile := helperCmd(ctx, t, "tree")
			cmd.WaitDelay = 2 * time.Second
			if err := Run(ctx, cmd, c.scope); err == nil {
				t.Errorf("Run(tree, %s) = nil, want the error of a killed child", c.name)
			}
			if pid := leafPID(t, pidFile); !goneWithin(pid, 3*time.Second) {
				t.Errorf("Run(tree, %s): the leaf (pid %d) survived the deadline", c.name, pid)
			}
		})
	}
}

// TestRunReturnsAfterDeadline: Run returns within WaitDelay after the deadline, although a leaf
// holds the child's stdout.
func TestRunReturnsAfterDeadline(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		scope Scope
	}{{"Process", Process}, {"Group", Group}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), deadline)
			defer cancel()
			cmd, pidFile := helperCmd(ctx, t, "tree-pipes")
			cmd.WaitDelay = 500 * time.Millisecond
			t0 := time.Now()
			err := Run(ctx, cmd, c.scope)
			took := time.Since(t0)
			leafPID(t, pidFile)
			if err == nil || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Errorf("Run(tree-pipes, %s) = %v with ctx.Err() %v, want an error and DeadlineExceeded", c.name, err, ctx.Err())
			}
			if limit := deadline + cmd.WaitDelay + 2*time.Second; took > limit {
				t.Errorf("Run(tree-pipes, %s) took %v, want at most %v", c.name, took, limit)
			}
		})
	}
}

// TestRunLeavesBackgroundProcess: a child that exits by itself leaves what it started in the
// background alive (git's fsmonitor daemon).
func TestRunLeavesBackgroundProcess(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		scope Scope
	}{{"Process", Process}, {"Group", Group}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cmd, pidFile := helperCmd(t.Context(), t, "launch")
			cmd.WaitDelay = 2 * time.Second
			if err := Run(t.Context(), cmd, c.scope); err != nil {
				t.Errorf("Run(launch, %s) = %v, want nil", c.name, err)
			}
			if pid := leafPID(t, pidFile); goneWithin(pid, 300*time.Millisecond) {
				t.Errorf("Run(launch, %s): the background process (pid %d) ended with the child", c.name, pid)
			}
		})
	}
}

// TestRunStartFailure: a program that does not exist is exec's own error, which is another one on Windows.
func TestRunStartFailure(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), filepath.Join(t.TempDir(), "missing"))
	cmd.WaitDelay = time.Second
	if err := Run(t.Context(), cmd, Group); !errors.Is(err, os.ErrNotExist) && !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("Run(missing) = %v, want os.ErrNotExist or exec.ErrNotFound", err)
	}
}
