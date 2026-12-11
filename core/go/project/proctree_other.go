//go:build !windows

package project

import (
	"context"
	"os/exec"
	"syscall"
)

// groupTree is the process tree of one started command: kill ends all of it, close frees what the OS
// holds for it. Each build has its own concrete type; project.go calls only these two methods.
type groupTree struct{ cmd *exec.Cmd }

// startTree starts cmd as the leader of its own process group and sets cmd.Cancel to kill that whole
// group, so a hook or alias child of git does not outlive the call. cmd.Cancel runs on the per-call
// timeout and on a cancel of the caller's ctx: the binary's signal context (Ctrl-C, SIGTERM) reaches
// it there. A SIGKILL to the binary itself runs no Go code: the group then keeps running until it
// ends by itself (a known limit; a harness that kills the hook's process group misses this group).
func startTree(_ context.Context, cmd *exec.Cmd) (*groupTree, error) {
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
	_ = syscall.Kill(-t.cmd.Process.Pid, syscall.SIGKILL) // the group may be gone already; Process.Kill below reports the lead process
	return t.cmd.Process.Kill()
}

func (t *groupTree) close() error { return nil }
