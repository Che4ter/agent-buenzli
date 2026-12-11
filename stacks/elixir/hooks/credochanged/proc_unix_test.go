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

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
)

func TestTimeoutKillsTheWholeProcessGroup(t *testing.T) {
	s := newSandbox(t)
	marker := filepath.Join(s.root, "child.pid")
	s.mix("sleep 60 &\necho $! > '" + marker + "'\nwait")
	t0 := time.Now()
	_, _, err := runCredo(context.Background(), s.root, "lib/a.ex", time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}})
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

// TestProbeTimeoutKillsTheWholeProcessGroup: a Mise probe that times out takes its children with it.
func TestProbeTimeoutKillsTheWholeProcessGroup(t *testing.T) {
	s := newSandbox(t)
	marker := filepath.Join(s.root, "child.pid")
	script := filepath.Join(s.bin, "fake-mise")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 60 &\necho $! > '"+marker+"'\nwait\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	_, _, err := probe(context.Background(), s.root, time.Second, script, "ls")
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

// TestCallerCancelKillsCredoLikeATimeout: a caller that cancels its context mid-run kills the
// Credo run's whole process group and takes the timeout branch (errTimeout), well inside the
// budget; a probe cancelled so is named as a timeout in the log.
func TestCallerCancelKillsCredoLikeATimeout(t *testing.T) {
	s := newSandbox(t)
	marker := filepath.Join(s.root, "child.pid")
	s.mix("sleep 60 &\necho $! > '" + marker + "'\nwait")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go cancelOnMarker(marker, cancel) // cancel once the fake mix runs, never after a fixed sleep
	t0 := time.Now()
	_, _, err := runCredo(ctx, s.root, "lib/a.ex", 30*time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}})
	if !errors.Is(err, errTimeout) {
		t.Fatalf("err = %v, want errTimeout", err)
	}
	if elapsed := time.Since(t0); elapsed > 10*time.Second {
		t.Errorf("runCredo took %v after the cancel", elapsed)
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
		t.Error("grandchild survived the cancel")
	}

	script := filepath.Join(s.bin, "fake-mise")
	started := filepath.Join(s.root, "mise.started")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho up > '"+started+"'\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	pctx, pcancel := context.WithCancel(context.Background())
	defer pcancel()
	go cancelOnMarker(started, pcancel)
	_, _, err = probe(pctx, s.root, 30*time.Second, script, "ls")
	if !errors.Is(err, context.Canceled) || errkind.Of(err) != errkind.Timeout {
		t.Fatalf("probe err = %v (kind %s), want Canceled of kind timeout", err, errkind.Of(err))
	}
}

// cancelOnMarker cancels once the file at marker has content (the fake child is running), polling
// for at most 5 s, then cancels anyway so the test cannot hang.
func cancelOnMarker(marker string, cancel context.CancelFunc) {
	for range 100 {
		if data, err := os.ReadFile(marker); err == nil && len(data) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
}
