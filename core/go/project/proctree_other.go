//go:build !windows

package project

import (
	"context"
	"os/exec"
)

// groupTree is the process of one started command: kill ends it, close frees what the OS holds for
// it. Each build has its own concrete type; project.go calls only these two methods.
type groupTree struct{ cmd *exec.Cmd }

// startTree starts cmd in the caller's process group and sets cmd.Cancel to kill the git process.
// A harness that kills the hook's process group therefore reaches git and every process git
// started. cmd.Cancel runs on the per-call timeout and on a cancel of the caller's ctx (the binary's
// signal context, Ctrl-C or SIGTERM, reaches it there). A process git started in the background (a
// git hook's job) is not killed with git and ends by itself; cmd.WaitDelay closes the pipes it still
// holds, so the call returns.
func startTree(_ context.Context, cmd *exec.Cmd) (*groupTree, error) {
	t := &groupTree{cmd: cmd}
	cmd.Cancel = t.kill
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return t, nil
}

// kill ends the git process; cmd.Process is read at call time, after Start.
func (t *groupTree) kill() error { return t.cmd.Process.Kill() }

func (t *groupTree) close() error { return nil }
