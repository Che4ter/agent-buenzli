//go:build !windows

package proctreetest

import (
	"os/exec"
	"syscall"
	"testing"
)

// TestInCallerGroup: a process of the test's group passes the check; one that starts in its own
// group fails it.
func TestInCallerGroup(t *testing.T) {
	for name, tc := range map[string]struct {
		ownGroup bool
		wantErr  bool
	}{
		"the caller's group": {false, false},
		"its own group":      {true, true},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("sleep", "5")
			if tc.ownGroup {
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			})
			if err := inCallerGroup(cmd.Process.Pid); (err != nil) != tc.wantErr {
				t.Errorf("inCallerGroup(%d) = %v, want an error: %v", cmd.Process.Pid, err, tc.wantErr)
			}
		})
	}
}
