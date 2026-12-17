//go:build !windows

package proctree

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// Confine starts cmd in its own process group and sets cmd.Cancel to kill that group, so a
// grandchild (the compiler a `go vet` started, the staticcheck a `go tool` started) ends with the
// child when the context is done. Call it before cmd.Start or Run; set cmd.WaitDelay yourself.
// A cancel after the group is gone returns os.ErrProcessDone, as exec.Cmd.Cancel expects.
func Confine(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		switch {
		case errors.Is(err, syscall.ESRCH):
			return os.ErrProcessDone
		case err != nil:
			return cmd.Process.Kill()
		}
		return nil
	}
}
