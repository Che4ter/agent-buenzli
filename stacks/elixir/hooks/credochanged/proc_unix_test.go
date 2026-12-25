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

	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrun"

	"github.com/Che4ter/agent-buenzli/core/go/proctree/proctreetest"
)

// TestTimeoutLeavesChildInCallerGroup: the Credo run stays in the caller's process group; a
// grandchild that holds stdout cannot hold the hook past killWait after the budget.
func TestTimeoutLeavesChildInCallerGroup(t *testing.T) {
	s := newSandbox(t)
	marker := filepath.Join(s.root, "child.pid")
	s.mix("sleep 60 &\necho $! > '" + marker + "'\nwait")
	t0 := time.Now()
	_, err := runCredo(t.Context(), s.root, "lib/a.ex", time.Second, mixrun.Command{Runner: "mix", Args: []string{"mix"}})
	elapsed := time.Since(t0)
	if !errors.Is(err, errTimeout) {
		t.Fatalf("runCredo(lib/a.ex) err = %v, want errTimeout", err)
	}
	proctreetest.AssertInCallerGroup(t, marker)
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
	_, err := runCredo(t.Context(), s.root, "lib/a.ex", time.Second, mixrun.Command{Runner: "mix", Args: []string{"mix"}})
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

// TestCallerCancelLeavesChildInCallerGroup: a caller that cancels its context mid-run ends the Credo
// run, which takes the timeout branch (errTimeout); its grandchild stays in the caller's group.
func TestCallerCancelLeavesChildInCallerGroup(t *testing.T) {
	s := newSandbox(t)
	marker := filepath.Join(s.root, "child.pid")
	s.mix("sleep 60 &\necho $! > '" + marker + "'\nwait")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go proctreetest.CancelOnMarker(marker, cancel) // cancel once the fake mix runs, never after a fixed sleep
	t0 := time.Now()
	_, err := runCredo(ctx, s.root, "lib/a.ex", 30*time.Second, mixrun.Command{Runner: "mix", Args: []string{"mix"}})
	if !errors.Is(err, errTimeout) {
		t.Fatalf("runCredo(lib/a.ex) err = %v, want errTimeout", err)
	}
	if elapsed, limit := time.Since(t0), 5*time.Second+killWait+2*time.Second; elapsed > limit {
		t.Errorf("runCredo(lib/a.ex) took %v with the cancel, want at most %v", elapsed, limit)
	}
	proctreetest.AssertInCallerGroup(t, marker)
}

// TestCredoSignalledWaitsForCancel: a terminal Ctrl-C reaches the Credo run and the binary at once;
// a run that the signal ended before the binary's cancel arrives is the cancel: errTimeout.
func TestCredoSignalledWaitsForCancel(t *testing.T) {
	proctreetest.SkipWhenSIGINTIgnored(t)
	s := newSandbox(t)
	s.mix("kill -INT $$\nexec sleep 5")
	_, err := runCredo(proctreetest.CancelAfter(t), s.root, "lib/a.ex", 20*time.Second, mixrun.Command{Runner: "mix", Args: []string{"mix"}})
	if !errors.Is(err, errTimeout) {
		t.Fatalf("runCredo(lib/a.ex) err = %v, want errTimeout", err)
	}
}

// TestCredoSignalledWithoutCancelIsAFailure: with no cancel coming, a run ended by SIGINT is a
// failed run, at most the grace (0.5 s) later.
func TestCredoSignalledWithoutCancelIsAFailure(t *testing.T) {
	proctreetest.SkipWhenSIGINTIgnored(t)
	s := newSandbox(t)
	s.mix("kill -INT $$")
	t0 := time.Now()
	_, err := runCredo(t.Context(), s.root, "lib/a.ex", 20*time.Second, mixrun.Command{Runner: "mix", Args: []string{"mix"}})
	if elapsed := time.Since(t0); elapsed > 1500*time.Millisecond {
		t.Errorf("runCredo(lib/a.ex) took %v, want at most 1.5 s", elapsed)
	}
	if !errors.Is(err, errFailed) {
		t.Fatalf("runCredo(lib/a.ex) err = %v, want errFailed", err)
	}
	entries := s.logEntries(t)
	if len(entries) != 1 || entries[0]["outcome"] != "error" || entries[0]["error"] != "no credo json" {
		t.Fatalf("log = %v, want one error record with error \"no credo json\"", entries)
	}
}
