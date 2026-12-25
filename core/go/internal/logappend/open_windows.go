//go:build windows

package logappend

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// attempts and pause bound the wait: 20 tries, 10 ms apart (policy, unmeasured), so a hook loses
// at most about 200 ms on a line that nobody may be reading.
const (
	attempts = 20
	pause    = 10 * time.Millisecond
)

// open is openOnce, tried again while another process does not share the file.
func open(path string, onRetry func(attempt int)) (*os.File, error) {
	var (
		f   *os.File
		err error
	)
	for i := range attempts {
		if f, err = openOnce(path); err == nil || !unshared(err) {
			return f, err
		}
		if onRetry != nil {
			onRetry(i + 1)
		}
		time.Sleep(pause)
	}
	return nil, err
}

// unshared reports whether err says that another process holds the file. Access denied is not
// among them: it is also the answer for a file that may never be written.
func unshared(err error) bool {
	const sharingViolation, lockViolation = syscall.Errno(32), syscall.Errno(33)
	return errors.Is(err, sharingViolation) || errors.Is(err, lockViolation)
}
