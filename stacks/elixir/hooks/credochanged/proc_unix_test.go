//go:build !windows

package credochanged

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

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
)

// assertInCallerGroup reads the pid in marker, kills that process when the test ends, and fails
// unless it is alive in the test's own process group (a harness's group kill reaches it).
func assertInCallerGroup(t *testing.T, marker string) {
	t.Helper()
	raw, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	got, err := syscall.Getpgid(pid)
	if err != nil {
		t.Fatalf("Getpgid(%d) of the grandchild: %v", pid, err)
	}
	if want := syscall.Getpgrp(); got != want {
		t.Fatalf("Getpgid(%d) = %d, want the caller's group %d", pid, got, want)
	}
}

// TestTimeoutLeavesChildInCallerGroup: the Credo run stays in the caller's process group; a
// grandchild that holds stdout cannot hold the hook past killWait after the budget.
func TestTimeoutLeavesChildInCallerGroup(t *testing.T) {
	s := newSandbox(t)
	marker := filepath.Join(s.root, "child.pid")
	s.mix("sleep 60 &\necho $! > '" + marker + "'\nwait")
	t0 := time.Now()
	_, _, err := runCredo(t.Context(), s.root, "lib/a.ex", time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}})
	elapsed := time.Since(t0)
	if !errors.Is(err, errTimeout) {
		t.Fatalf("runCredo(lib/a.ex) err = %v, want errTimeout", err)
	}
	assertInCallerGroup(t, marker)
	if limit := time.Second + killWait + 2*time.Second; elapsed > limit {
		t.Errorf("runCredo(lib/a.ex) took %v after a 1 s budget, want at most %v", elapsed, limit)
	}
}

// TestTimeoutKillsExecedWorker: Mise and the Elixir launcher exec into the BEAM, so the process the
// hook started is the worker; the timeout ends it.
func TestTimeoutKillsExecedWorker(t *testing.T) {
	s := newSandbox(t)
	marker := filepath.Join(s.root, "mix.pid")
	s.mix("echo $$ > '" + marker + "'\nexec sleep 60") // read only after the run ended
	_, _, err := runCredo(t.Context(), s.root, "lib/a.ex", time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}})
	if !errors.Is(err, errTimeout) {
		t.Fatalf("runCredo(lib/a.ex) err = %v, want errTimeout", err)
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("the exec'd worker (pid %d) still exists 2 s after the timeout", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestProbeTimeoutLeavesChildInCallerGroup: a Mise probe that times out returns within
// probeWaitDelay although its child holds stdout; the child is in the caller's group.
func TestProbeTimeoutLeavesChildInCallerGroup(t *testing.T) {
	s := newSandbox(t)
	marker := filepath.Join(s.root, "child.pid")
	script := filepath.Join(s.bin, "fake-mise")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 60 &\necho $! > '"+marker+"'\nwait\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	_, _, err := probe(t.Context(), s.root, time.Second, script, "ls")
	elapsed := time.Since(t0)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("probe(ls) err = %v, want DeadlineExceeded", err)
	}
	assertInCallerGroup(t, marker)
	if limit := time.Second + probeWaitDelay + 2*time.Second; elapsed > limit {
		t.Errorf("probe(ls) took %v after a 1 s budget, want at most %v", elapsed, limit)
	}
}

// TestCallerCancelLeavesChildInCallerGroup: a caller that cancels its context mid-run ends the Credo
// run, which takes the timeout branch (errTimeout); its grandchild stays in the caller's group. A
// probe cancelled so is named as a timeout in the log.
func TestCallerCancelLeavesChildInCallerGroup(t *testing.T) {
	s := newSandbox(t)
	marker := filepath.Join(s.root, "child.pid")
	s.mix("sleep 60 &\necho $! > '" + marker + "'\nwait")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go cancelOnMarker(marker, cancel) // cancel once the fake mix runs, never after a fixed sleep
	t0 := time.Now()
	_, _, err := runCredo(ctx, s.root, "lib/a.ex", 30*time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}})
	if !errors.Is(err, errTimeout) {
		t.Fatalf("runCredo(lib/a.ex) err = %v, want errTimeout", err)
	}
	if elapsed, limit := time.Since(t0), 5*time.Second+killWait+2*time.Second; elapsed > limit {
		t.Errorf("runCredo(lib/a.ex) took %v with the cancel, want at most %v", elapsed, limit)
	}
	assertInCallerGroup(t, marker)

	script := filepath.Join(s.bin, "fake-mise")
	started := filepath.Join(s.root, "mise.started")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho up > '"+started+"'\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	pctx, pcancel := context.WithCancel(t.Context())
	defer pcancel()
	go cancelOnMarker(started, pcancel)
	_, _, err = probe(pctx, s.root, 30*time.Second, script, "ls")
	if !errors.Is(err, context.Canceled) || errkind.Of(err) != errkind.Timeout {
		t.Fatalf("probe(ls) err = %v (kind %s), want Canceled of kind timeout", err, errkind.Of(err))
	}
}

// skipWhenSIGINTIgnored skips a test whose fake child must end by SIGINT.
func skipWhenSIGINTIgnored(t *testing.T) {
	t.Helper()
	if signal.Ignored(syscall.SIGINT) {
		t.Skip("SIGINT is ignored in this process (a background job of a shell without job control): the fake child inherits that and cannot end by SIGINT")
	}
}

// TestCredoSignalledWaitsForCancel: a terminal Ctrl-C reaches the Credo run and the binary at once;
// a run that the signal ended before the binary's cancel arrives is the cancel: errTimeout.
func TestCredoSignalledWaitsForCancel(t *testing.T) {
	skipWhenSIGINTIgnored(t)
	s := newSandbox(t)
	s.mix("kill -INT $$\nexec sleep 5")
	_, _, err := runCredo(cancelAfter(t), s.root, "lib/a.ex", 20*time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}})
	if !errors.Is(err, errTimeout) {
		t.Fatalf("runCredo(lib/a.ex) err = %v, want errTimeout", err)
	}
}

// TestProbeSignalledWaitsForCancel: a Mise probe that a terminal Ctrl-C ended before the binary's
// cancel arrives is the cancel: context.Canceled, of kind timeout.
func TestProbeSignalledWaitsForCancel(t *testing.T) {
	skipWhenSIGINTIgnored(t)
	s := newSandbox(t)
	mise := filepath.Join(s.bin, "fake-mise")
	if err := os.WriteFile(mise, []byte("#!/bin/sh\nkill -INT $$\nexec sleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, err := probe(cancelAfter(t), s.root, 20*time.Second, mise, "ls")
	if !errors.Is(err, context.Canceled) || errkind.Of(err) != errkind.Timeout {
		t.Fatalf("probe(ls) err = %v (kind %s), want Canceled of kind timeout", err, errkind.Of(err))
	}
}

// TestCredoSignalledWithoutCancelIsAFailure: with no cancel coming, a run ended by SIGINT is a
// failed run, at most the grace (0.5 s) later.
func TestCredoSignalledWithoutCancelIsAFailure(t *testing.T) {
	skipWhenSIGINTIgnored(t)
	s := newSandbox(t)
	s.mix("kill -INT $$")
	t0 := time.Now()
	_, ok, err := runCredo(t.Context(), s.root, "lib/a.ex", 20*time.Second, mixCommand{runner: "mix", prefix: []string{"mix"}})
	if elapsed := time.Since(t0); elapsed > 1500*time.Millisecond {
		t.Errorf("runCredo(lib/a.ex) took %v, want at most 1.5 s", elapsed)
	}
	if ok || err != nil {
		t.Fatalf("runCredo(lib/a.ex) = ok %v, err %v; want false, nil", ok, err)
	}
	entries := s.logEntries(t)
	if len(entries) != 1 || entries[0]["outcome"] != "error" || entries[0]["error"] != "no credo json" {
		t.Fatalf("log = %v, want one error record with error \"no credo json\"", entries)
	}
}
