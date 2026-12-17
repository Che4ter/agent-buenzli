//go:build windows

package projlock

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

// tryLock takes the lock once by creating the lock file exclusively; the file is removed on
// release. The standard library has no LockFileEx and no module outside it is allowed, so a lock
// file older than StaleAfter (a hook killed while holding it) is taken over; the decision,
// including a lost takeover race, is takeLock (decide.go, tested on every OS).
func tryLock(path string) (release func(), got bool, err error) {
	return takeLock(lockOps{
		create: func() (func(), error) {
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
			if errors.Is(err, fs.ErrExist) && fileio.IsDir(path) {
				// a folder at the lock path: the error Linux's open gives, never a held (or stale) lock
				return nil, &fs.PathError{Op: "open", Path: path, Err: syscall.EISDIR}
			}
			if errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
				// The holder's release removed the lock file while another hook's Stat still had it open:
				// Windows keeps it delete-pending and refuses a new create with access denied until that
				// handle closes. That is busy, as if the file still existed (a lock folder without write
				// permission is busy too, until the caller's wait ends).
				return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrExist}
			}
			if err != nil {
				return nil, err
			}
			return func() { _ = f.Close(); _ = os.Remove(path) }, nil // release of the lock file; nothing waits on it
		},
		age: func() (time.Duration, error) {
			st, err := os.Stat(path)
			if err != nil {
				return 0, err
			}
			// TIME-01: a lock file's age is real-world time (file mtime), not session time
			return time.Since(st.ModTime()), nil
		},
		remove: func() error {
			if fileio.IsDir(path) { // a folder is never a stale lock file (os.Remove would delete an empty one)
				return &fs.PathError{Op: "remove", Path: path, Err: syscall.EISDIR}
			}
			return os.Remove(path)
		},
	}, StaleAfter)
}
