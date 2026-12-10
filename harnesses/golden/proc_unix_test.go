//go:build unix

package golden

import (
	"bytes"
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

// confine starts cmd in its own process group and makes its context's cancel kill the whole group,
// so a background grandchild of a fake tool (`sleep 60 &`) dies with it (GO-28).
func confine(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err != nil && !errors.Is(err, syscall.ESRCH) {
			return cmd.Process.Kill()
		}
		return err
	}
	cmd.WaitDelay = waitDelay
}

// TestRunBoundedKillsTheGroup: a runner subprocess that outlives its time is killed with its
// background child and reported as a timeout, never left to Go's 10-minute test timeout (GO-28).
func TestRunBoundedKillsTheGroup(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "child.pid")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 60 &\necho $! > '"+marker+"'\nwait")
	var out bytes.Buffer
	cmd.Stdout = &out
	t0 := time.Now()
	if err := runBounded(ctx, cmd); !errors.Is(err, errStepTimeout) {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(t0); d > 4*time.Second {
		t.Fatalf("took %v", d)
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	for i := 0; i < 20; i++ {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatal("the background child survived")
}
