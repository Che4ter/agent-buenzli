//go:build windows

package gitrun

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A timed-out git must not leave the processes its alias started behind (the Windows launcher orphan).
func TestRunTimeoutKillsTree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	args := []string{"-c", "alias.p6probe=!sleep 47.123", "p6probe"}
	_, _, _, err := Run(context.Background(), t.TempDir(), args, 2*time.Second, false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	const script = `Get-CimInstance Win32_Process -Filter "Name='sleep.exe'" | Where-Object CommandLine -match ' 47\.123$' | Measure-Object | % Count`
	deadline := time.Now().Add(3 * time.Second)
	got := ""
	for {
		out, perr := exec.CommandContext(t.Context(), "powershell", "-NoProfile", "-Command", script).Output()
		if perr != nil {
			t.Fatalf("powershell: %v", perr)
		}
		got = strings.TrimSpace(string(out))
		if got == "0" || time.Now().After(deadline) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if got != "0" {
		t.Fatalf("%s sleep 47.123 process(es) left after the timeout", got)
	}
}
