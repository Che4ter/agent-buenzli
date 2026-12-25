//go:build !windows

package proctree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// start starts cmd with the kill of scope as its cmd.Cancel; there is nothing to release on Unix.
func start(_ context.Context, cmd *exec.Cmd, scope Scope) (release func(), err error) {
	cmd.Cancel = func() error { return cmd.Process.Kill() }
	if scope == Group || scope == Session {
		// the first process of a session leads its group, too (man 2 setsid)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: scope == Group, Setsid: scope == Session}
		cmd.Cancel = func() error { return killGroup(cmd.Process) }
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() {}, nil
}

// killGroup kills the process group p leads. A group that is gone is os.ErrProcessDone, as
// exec.Cmd.Cancel expects.
func killGroup(p *os.Process) error {
	err := syscall.Kill(-p.Pid, syscall.SIGKILL)
	switch {
	case errors.Is(err, syscall.ESRCH):
		return os.ErrProcessDone
	case err != nil:
		return p.Kill()
	}
	return nil
}
