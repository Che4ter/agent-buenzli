package pycompat

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

// An OSError is an operating-system call on Path (and Path2, the second path of a rename or link)
// that failed with Err. Its text is that of the Python exception: "<Name>: <text>".
type OSError struct {
	Path, Path2 string
	Err         error
}

func (e *OSError) Error() string {
	name, text := e.Exception()
	return name + ": " + text
}

// Kind is the kind of the call's error (a folder is errkind.NotRegular).
func (e *OSError) Kind() errkind.Kind { return errkind.Of(e.Err) }

// Exception is the exception's name and text as Python gives them; a Windows code answers as Linux
// names the errno CPython maps it to.
func (e *OSError) Exception() (name, text string) {
	var errno syscall.Errno
	if !errors.As(e.Err, &errno) {
		return "OSError", e.Err.Error()
	}
	if fileio.IsDirRead(e.Err, e.Path) { // a folder read as a file (Windows: ERROR_INVALID_FUNCTION); answer as on POSIX
		errno = syscall.EISDIR
	}
	kind, msg, num := posixAnswer(errno)
	if runtime.GOOS == "windows" {
		if p, ok := winPosix(errno, callNotDir(e.Err)); ok {
			kind, msg, num = p.name, p.msg, p.num
		}
	}
	text = fmt.Sprintf("[Errno %d] %s: %s", num, msg, ReprString(e.Path))
	if e.Path2 != "" {
		text += " -> " + ReprString(e.Path2)
	}
	return kind, text
}

// A DecodeError is a text, Data, whose bytes are not UTF-8. Its text is that of the Python
// exception: "UnicodeDecodeError: <text>".
type DecodeError struct{ Data []byte }

func (e *DecodeError) Error() string {
	name, text := e.Exception()
	return name + ": " + text
}

// Kind is errkind.Decode.
func (e *DecodeError) Kind() errkind.Kind { return errkind.Decode }

// Exception is the exception's name and text as Python gives them, for the first invalid sequence.
func (e *DecodeError) Exception() (name, text string) {
	return "UnicodeDecodeError", "'utf-8' codec can't decode " + e.detail()
}

// posixAnswer is the exception name, message and number Python gives errno on Linux and macOS
// (the number is the OS's own; EISDIR is 21 on every OS).
func posixAnswer(errno syscall.Errno) (kind, msg string, num int) {
	kind, msg, num = "OSError", errno.Error(), int(errno)
	switch errno {
	case syscall.EISDIR:
		// EISDIR is 21 in the text; Go's syscall.EISDIR is an invented number on Windows
		kind, msg, num = "IsADirectoryError", "Is a directory", 21
	case syscall.ENOTDIR:
		kind, msg = "NotADirectoryError", "Not a directory"
	case syscall.EACCES:
		kind, msg = "PermissionError", "Permission denied"
	case syscall.ENOENT:
		kind, msg = "FileNotFoundError", "No such file or directory"
	case syscall.EEXIST:
		kind, msg = "FileExistsError", "File exists"
	case syscall.ENOTEMPTY:
		msg = "Directory not empty"
	}
	return kind, msg, num
}

// posixError is an errno as CPython on Linux answers it: the number, the exception name
// (Objects/exceptions.c, ADD_ERRNO) and the message (strerror).
type posixError struct {
	num       int
	name, msg string
}

// The errnos OSError names, with Linux's numbers.
var (
	posixENOENT    = posixError{2, "FileNotFoundError", "No such file or directory"}
	posixEACCES    = posixError{13, "PermissionError", "Permission denied"}
	posixEEXIST    = posixError{17, "FileExistsError", "File exists"}
	posixENOTDIR   = posixError{20, "NotADirectoryError", "Not a directory"}
	posixENOTEMPTY = posixError{39, "OSError", "Directory not empty"}
)

// winPosix is the errno CPython's winerror_to_errno (PC/errmap.h) gives the Windows error code,
// for the errnos above; ok is false for any other code. underFile (a file where a folder was
// expected) makes a not-found code ENOTDIR, as Linux answers that failure. A pure table, so a
// test runs it on every OS.
func winPosix(code syscall.Errno, underFile bool) (posixError, bool) {
	switch code {
	case 2, 3: // ERROR_FILE_NOT_FOUND, ERROR_PATH_NOT_FOUND
		if underFile {
			return posixENOTDIR, true
		}
		return posixENOENT, true
	case 15, 18, 53, 67, 161, 206: // INVALID_DRIVE, NO_MORE_FILES, BAD_NETPATH, BAD_NET_NAME, BAD_PATHNAME, FILENAME_EXCED_RANGE
		return posixENOENT, true
	case 5, 16, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 65, 82, 83, 108, 132, 158, 167:
		// ACCESS_DENIED, CURRENT_DIRECTORY, WRITE_PROTECT ... SHARING_VIOLATION, LOCK_VIOLATION ... LOCK_FAILED
		return posixEACCES, true
	case 80, 183: // ERROR_FILE_EXISTS, ERROR_ALREADY_EXISTS
		return posixEEXIST, true
	case 267: // ERROR_DIRECTORY
		return posixENOTDIR, true
	case 145: // ERROR_DIR_NOT_EMPTY
		return posixENOTEMPTY, true
	}
	return posixError{}, false
}

// callNotDir reports whether a failed call met a file where a folder was expected, at one of the
// paths its error names (fileio.IsNotDir); a bare errno names none.
func callNotDir(err error) bool {
	for _, p := range fileio.ErrPaths(err) {
		if fileio.IsNotDir(err, p) {
			return true
		}
	}
	return false
}

// detail is the tail of the exception's text.
func (e *DecodeError) detail() string {
	b := e.Data
	i := 0
	for i < len(b) {
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size == 1 {
			break
		}
		i += size
	}
	n, reason := BadSequence(b[i:])
	if n == 1 {
		return fmt.Sprintf("byte 0x%02x in position %d: %s", b[i], i, reason)
	}
	return fmt.Sprintf("bytes in position %d-%d: %s", i, i+n-1, reason)
}
