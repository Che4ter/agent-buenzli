//go:build !windows

package proctree

import (
	"errors"
	"os/exec"
	"syscall"
)

// exitedBySignal reports whether err is the exit of a process ended by SIGINT or SIGTERM.
func exitedBySignal(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false
	}
	ws, ok := exit.Sys().(syscall.WaitStatus)
	return ok && ws.Signaled() && (ws.Signal() == syscall.SIGINT || ws.Signal() == syscall.SIGTERM)
}
