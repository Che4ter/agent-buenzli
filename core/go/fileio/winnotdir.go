package fileio

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// Windows codes of a path that is not there, or whose folder is not one (winerror.h).
const (
	errorFileNotFound syscall.Errno = 2
	errorPathNotFound syscall.Errno = 3
	errorDirectory    syscall.Errno = 267 // ERROR_DIRECTORY, "the directory name is invalid"
)

// winNotDir is IsNotDir's rule for Windows error codes. It is in a file of every OS, so a test
// drives it on Linux too with errors that carry Windows codes.
//
// A not-found code is a file where a folder goes when a folder level of path (its parent, or the
// nearest one that exists) is a file. path itself counts only where Windows reached it as a file:
// a readdir of it, or a folder open of it (Go answers both with ENOTDIR, which is
// ERROR_PATH_NOT_FOUND there). Any other path that is a file now (the existing target of a rename
// whose source is missing, a file made after the failure) is never the cause.
func winNotDir(err error, path string) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case errorDirectory:
		return true
	case errorFileNotFound, errorPathNotFound:
		if path == "" {
			return false
		}
		if errno == errorPathNotFound && reachedAsFile(err, path) {
			return true
		}
		return underFile(filepath.Dir(path))
	}
	return false
}

// reachedAsFile reports whether err is a readdir or open of path itself and path is a file: the
// errors Go makes for a folder call on a file (os/dir_windows.go readdir, syscall.Open with
// O_DIRECTORY).
func reachedAsFile(err error, path string) bool {
	var pe *os.PathError
	if !errors.As(err, &pe) || pe.Path != path || (pe.Op != "readdir" && pe.Op != "open") {
		return false
	}
	info, serr := os.Stat(path)
	return serr == nil && !info.IsDir()
}

// underFile reports whether folder, or its nearest existing parent, is not a folder.
func underFile(folder string) bool {
	for p := folder; ; {
		if info, err := os.Stat(p); err == nil {
			return !info.IsDir()
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
}
