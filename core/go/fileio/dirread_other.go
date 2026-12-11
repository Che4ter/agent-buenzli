//go:build !windows

package fileio

import (
	"errors"
	"syscall"
)

// IsDirRead reports whether err says a folder was read as a file: EISDIR on every OS, and on
// Windows also ERROR_INVALID_FUNCTION when path is a folder (os.Stat). path is the failed call's
// path (a *fs.PathError's Path; "" when unknown); it is read only on Windows.
func IsDirRead(err error, _ string) bool {
	return errors.Is(err, syscall.EISDIR)
}

// IsNotDir reports whether err says a file stands where a folder was expected: a path below a
// file, or a file listed as a folder. Linux and macOS say ENOTDIR. Windows says
// ERROR_PATH_NOT_FOUND (or ERROR_FILE_NOT_FOUND), which Go counts as fs.ErrNotExist; there
// winNotDir decides by the folders of path (winnotdir.go). ERROR_DIRECTORY is ENOTDIR on Windows
// as CPython maps it. path is read only on Windows.
func IsNotDir(err error, _ string) bool {
	return errors.Is(err, syscall.ENOTDIR)
}
