//go:build !windows

package mixrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"

	"github.com/Che4ter/agent-buenzli/core/go/proctree/proctreetest"
)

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
	_, _, err := probe(t.Context(), s.root, nil, time.Second, script, "ls")
	elapsed := time.Since(t0)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("probe(ls) err = %v, want DeadlineExceeded", err)
	}
	proctreetest.AssertInCallerGroup(t, marker)
	if limit := time.Second + probeWaitDelay + 2*time.Second; elapsed > limit {
		t.Errorf("probe(ls) took %v after a 1 s budget, want at most %v", elapsed, limit)
	}
}

// TestProbeCallerCancelIsATimeout: a probe that its caller cancels mid-run is context.Canceled, of
// the kind timeout that the log names.
func TestProbeCallerCancelIsATimeout(t *testing.T) {
	s := newSandbox(t)
	script := filepath.Join(s.bin, "fake-mise")
	started := filepath.Join(s.root, "mise.started")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho up > '"+started+"'\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	pctx, pcancel := context.WithCancel(t.Context())
	defer pcancel()
	go proctreetest.CancelOnMarker(started, pcancel)
	_, _, err := probe(pctx, s.root, nil, 30*time.Second, script, "ls")
	if !errors.Is(err, context.Canceled) || errkind.Of(err) != errkind.Timeout {
		t.Fatalf("probe(ls) err = %v (kind %s), want Canceled of kind timeout", err, errkind.Of(err))
	}
	if _, statErr := os.Stat(started); statErr != nil {
		t.Errorf("the fake mise had not started when the cancel came: %v", statErr)
	}
}

// TestProbeSignalledWaitsForCancel: a Mise probe that a terminal Ctrl-C ended before the binary's
// cancel arrives is the cancel: context.Canceled, of kind timeout.
func TestProbeSignalledWaitsForCancel(t *testing.T) {
	proctreetest.SkipWhenSIGINTIgnored(t)
	s := newSandbox(t)
	mise := filepath.Join(s.bin, "fake-mise")
	if err := os.WriteFile(mise, []byte("#!/bin/sh\nkill -INT $$\nexec sleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, err := probe(proctreetest.CancelAfter(t), s.root, nil, 20*time.Second, mise, "ls")
	if !errors.Is(err, context.Canceled) || errkind.Of(err) != errkind.Timeout {
		t.Fatalf("probe(ls) err = %v (kind %s), want Canceled of kind timeout", err, errkind.Of(err))
	}
}
