//go:build !windows

package credochanged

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
)

func TestTimeoutKillsTheWholeProcessGroup(t *testing.T) {
	s := newSandbox(t)
	marker := filepath.Join(s.root, "child.pid")
	s.mix("sleep 60 &\necho $! > '" + marker + "'\nwait")
	t0 := time.Now()
	_, _, err := runCredo(s.root, "lib/a.ex", time.Second, []string{"mix"}, "mix")
	elapsed := time.Since(t0)
	if !errors.Is(err, errTimeout) {
		t.Fatalf("err = %v", err)
	}
	raw, rerr := os.ReadFile(marker)
	if rerr != nil {
		t.Fatal(rerr)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	alive := true
	for i := 0; i < 20; i++ { // SIGKILL is delivered at once; allow the reparented child to be reaped
		if syscall.Kill(pid, 0) != nil {
			alive = false
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if alive {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Error("grandchild survived the timeout")
	}
	if elapsed > 5*time.Second {
		t.Errorf("runCredo took %v after a 1 s budget", elapsed)
	}
}

// TestProbeTimeoutKillsTheWholeProcessGroup: a Mise probe that times out takes its children with it
// (GO-24: only Mise itself was killed, a backend it started was left behind on every edit).
func TestProbeTimeoutKillsTheWholeProcessGroup(t *testing.T) {
	s := newSandbox(t)
	marker := filepath.Join(s.root, "child.pid")
	script := filepath.Join(s.bin, "fake-mise")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 60 &\necho $! > '"+marker+"'\nwait\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	_, _, err := probe(s.root, time.Second, script, "ls")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	raw, rerr := os.ReadFile(marker)
	if rerr != nil {
		t.Fatal(rerr)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	alive := true
	for i := 0; i < 20; i++ {
		if syscall.Kill(pid, 0) != nil {
			alive = false
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if alive {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Error("the probe's child survived the timeout")
	}
	if elapsed := time.Since(t0); elapsed > 5*time.Second {
		t.Errorf("probe took %v after a 1 s budget", elapsed)
	}
}
