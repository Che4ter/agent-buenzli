//go:build !windows

package credochanged

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// confine leaves the Credo run in the caller's process group, so a harness that kills the hook's
// group ends Mise, the BEAM and anything they started. The timeout keeps exec.CommandContext's
// default Cancel, which kills the started process: Mise and the Elixir launcher exec into the BEAM,
// so that process is the BEAM. A process the BEAM started is not killed with it and ends by itself;
// WaitDelay closes the pipes it still holds after killWait, so it cannot hang the hook.
func confine(cmd *exec.Cmd) {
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
