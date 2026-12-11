//go:build !windows

package credochanged

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// confine puts the Credo run in its own session and makes the timeout kill
// the whole process group with SIGKILL, so mise, the BEAM and anything they started die with it. A
// grandchild that still holds a pipe cannot hang the hook: WaitDelay closes the pipes after killWait.
func confine(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err != nil && !errors.Is(err, syscall.ESRCH) {
			return cmd.Process.Kill()
		}
		return err
	}
	cmd.WaitDelay = killWait
}

// tryLock takes the per-project lock once: flock(LOCK_EX|LOCK_NB) on the lock file, held until the
// returned release runs. got false means another hook holds it.
func tryLock(path string) (release func(), got bool, err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o666)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close() // the lock was not taken; the error returned is the one that counts
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, true, nil // release; closing the file drops the lock anyway
}
