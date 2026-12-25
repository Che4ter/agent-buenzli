//go:build !windows

package proctreetest

import (
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

// AssertInCallerGroup reads the pid in marker, kills that process when the test ends, and fails
// unless it is alive in the test's own process group (a harness's group kill reaches it).
func AssertInCallerGroup(t *testing.T, marker string) {
	t.Helper()
	raw, err := fileio.Read(marker, maxMarker)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if err := inCallerGroup(pid); err != nil {
		t.Fatal(err)
	}
}

// inCallerGroup is nil when pid is in the test's own process group.
func inCallerGroup(pid int) error {
	got, err := syscall.Getpgid(pid)
	if err != nil {
		return fmt.Errorf("Getpgid(%d) of the grandchild: %v", pid, err)
	}
	if want := syscall.Getpgrp(); got != want {
		return fmt.Errorf("Getpgid(%d) = %d, want the caller's group %d", pid, got, want)
	}
	return nil
}
