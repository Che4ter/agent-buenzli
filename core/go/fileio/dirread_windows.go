//go:build windows

package fileio

import (
	"errors"
	"os"
	"syscall"
)

// errorInvalidFunction is ERROR_INVALID_FUNCTION (winerror.h); package syscall does not name it.
// ReadFile on a folder handle fails with it, where POSIX read(2) says EISDIR.
const errorInvalidFunction syscall.Errno = 1

// IsDirRead reports whether err says a folder was read as a file: EISDIR on every OS, and on
// Windows also ERROR_INVALID_FUNCTION when path is a folder (os.Stat). path is the failed call's
// path (a *fs.PathError's Path; "" when unknown); it is read only on Windows.
func IsDirRead(err error, path string) bool {
	if errors.Is(err, syscall.EISDIR) {
		return true
	}
	if path == "" || !errors.Is(err, errorInvalidFunction) {
		return false
	}
	info, serr := os.Stat(path)
	return serr == nil && info.IsDir()
}

// IsNotDir reports whether err says a file stands where a folder was expected: a path below a
// file, or a file listed as a folder. Linux and macOS say ENOTDIR. Windows says
// ERROR_PATH_NOT_FOUND (or ERROR_FILE_NOT_FOUND), which Go counts as fs.ErrNotExist; there
// winNotDir decides by the folders of path (winnotdir.go). ERROR_DIRECTORY is ENOTDIR on Windows
// as CPython maps it. path is read only on Windows.
func IsNotDir(err error, path string) bool { return winNotDir(err, path) }
