//go:build windows

package replace

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// attempts and pause bound the wait: 100 tries, 10 ms apart, so a rename that never succeeds
// gives up after about one second (no clock read: the bound is a count).
const (
	attempts = 100
	pause    = 10 * time.Millisecond
)

// onRetry is called with the number of the attempt that just failed transiently; nil outside tests.
var onRetry func(attempt int)

func rename(from, to string) error {
	var err error
	for i := 0; i < attempts; i++ {
		if err = os.Rename(from, to); err == nil || !transient(err) {
			return err
		}
		if onRetry != nil {
			onRetry(i + 1)
		}
		time.Sleep(pause)
	}
	return err
}

// transient is the set of errors a competing writer causes and a retry resolves.
func transient(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case 5, 32, 33: // ERROR_ACCESS_DENIED, ERROR_SHARING_VIOLATION, ERROR_LOCK_VIOLATION
		return true
	}
	return false
}
