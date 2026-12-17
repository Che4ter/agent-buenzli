//go:build !windows

package projlock

import (
	"errors"
	"os"
	"syscall"
)

// tryLock takes the lock once: flock(LOCK_EX|LOCK_NB) on the lock file, held until the returned
// release runs. got false means another process holds it.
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
