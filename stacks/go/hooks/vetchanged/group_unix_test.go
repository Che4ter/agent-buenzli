//go:build unix

package vetchanged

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

// TestRunKillsGrandchildrenAtTheDeadline: a go command's own children end with it at the deadline.
func TestRunKillsGrandchildrenAtTheDeadline(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "child.pid")
	script := "#!/bin/sh\nsleep 60 &\necho $! > '" + marker + "'\nwait\n"
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/bin:/usr/bin")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, _, _, err := (goTools{}).run(ctx, dir, "go", "vet"); !errors.Is(err, errTimeout) {
		t.Fatalf("run(go vet) err = %v, want errTimeout", err)
	}
	pid := readPID(t, marker)
	for range 50 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatal("the grandchild of go survived the deadline")
}

// readPID is the process id the fake tool wrote to marker, polled for up to two seconds.
func readPID(t *testing.T, marker string) int {
	t.Helper()
	for range 20 {
		if raw, err := os.ReadFile(marker); err == nil && strings.HasSuffix(string(raw), "\n") {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				return pid
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no process id in %s: the fake tool never ran", marker)
	return 0
}
