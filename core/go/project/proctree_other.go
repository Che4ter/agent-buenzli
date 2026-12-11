//go:build !windows

package project

import (
	"context"
	"os/exec"
	"syscall"
)

// tree is the process tree of one started command: kill ends all of it, close frees what the OS holds for it.
type tree interface {
	kill() error
	close() error
}

type groupTree struct{ cmd *exec.Cmd }

// startTree starts cmd as the leader of its own process group and sets cmd.Cancel (the timeout) to kill
// that whole group, so a hook or alias child of git does not outlive the call.
func startTree(_ context.Context, cmd *exec.Cmd) (tree, error) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	t := &groupTree{cmd: cmd}
	cmd.Cancel = t.kill
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return t, nil
}

func (t *groupTree) kill() error {
	_ = syscall.Kill(-t.cmd.Process.Pid, syscall.SIGKILL)
	return t.cmd.Process.Kill()
}

func (t *groupTree) close() error { return nil }
