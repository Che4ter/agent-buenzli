package fetchrules

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// tomlDetail is the parser's text. Only the prefix "buenzli.toml: " is kept byte-identical with
// 0.4.0 output; the parser words the rest.
func tomlDetail(err error) string {
	return strings.TrimSpace(err.Error())
}

// The failures that are not refusals: an operating-system call on a path that failed
// (osCallError), bytes that are not UTF-8 (notUTF8Error) and any other step that failed
// (uncaughtError). fetch-rules prints each as "unexpected <Name>: <text>". Compatibility contract:
// <Name> is a Python exception name (IsADirectoryError, UnicodeDecodeError,
// FileNotFoundError, ...) and <text> is its message; kept byte-identical with 0.4.0 output, tests
// and consumers' scripts pin these bytes, so they never take Go names.

// osCallError is an operating-system call on path (and path2, the second path of a rename or link)
// that failed with err. Error is "<Name>: <text>".
type osCallError struct {
	path, path2 string
	err         error
}

func (e *osCallError) Error() string {
	name, text, _ := pyExceptionText(e)
	return name + ": " + text
}

// Kind is the kind of the call's error (a folder is errkind.NotRegular).
func (e *osCallError) Kind() errkind.Kind { return errkind.Of(e.err) }

// notUTF8Error is a text whose bytes are not UTF-8. Error is "<Name>: <text>".
type notUTF8Error struct{ data []byte }

func (e *notUTF8Error) Error() string {
	name, text, _ := pyExceptionText(e)
	return name + ": " + text
}

// Kind is errkind.Decode.
func (e *notUTF8Error) Kind() errkind.Kind { return errkind.Decode }

// IsReadFailure reports whether err says a file could not be read or its bytes could not be
// decoded (a config file that is a folder or unreadable, a text that is not UTF-8: an
// *osCallError or a *notUTF8Error), as opposed to a refusal of its content (an *Error) or another
// failed step: fetch-rules prints it as "unexpected <Name>: <text>".
func IsReadFailure(err error) bool {
	var osErr *osCallError
	var decErr *notUTF8Error
	return errors.As(err, &osErr) || errors.As(err, &decErr)
}

// unexpectedText is "unexpected <Name>: <text>" for a failure that is not a refusal: a read
// failure (IsReadFailure) or an *uncaughtError.
func unexpectedText(err error) (string, bool) {
	var py *uncaughtError
	var osErr *osCallError
	var decErr *notUTF8Error
	switch {
	case errors.As(err, &py):
		return "unexpected " + py.Name + ": " + py.Text, true
	case errors.As(err, &osErr):
		return "unexpected " + osErr.Error(), true
	case errors.As(err, &decErr):
		return "unexpected " + decErr.Error(), true
	}
	return "", false
}

// pyExceptionText gives the exception name and text of a failure in the Python form (kept
// byte-identical with 0.4.0 output; tests pin it), for the
// "unexpected <Name>: <text>" answer.
func pyExceptionText(v any) (name, text string, ok bool) {
	switch t := v.(type) {
	case *osCallError:
		var errno syscall.Errno
		if !errors.As(t.err, &errno) {
			return "OSError", t.err.Error(), true
		}
		if fileio.IsDirRead(t.err, t.path) { // a folder read as a file (Windows: ERROR_INVALID_FUNCTION); answer as on POSIX
			errno = syscall.EISDIR
		}
		kind, msg, num := posixAnswer(errno)
		if runtime.GOOS == "windows" {
			// a Windows code answers as Linux names the errno CPython maps it to
			if p, ok := winPyPosix(errno, callNotDir(t.err)); ok {
				kind, msg, num = p.name, p.msg, p.num
			}
		}
		text := fmt.Sprintf("[Errno %d] %s: %s", num, msg, pyReprStr(t.path))
		if t.path2 != "" {
			text += " -> " + pyReprStr(t.path2)
		}
		return kind, text, true
	case *notUTF8Error:
		return "UnicodeDecodeError", "'utf-8' codec can't decode " + t.detail(), true
	}
	return "", "", false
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

// pyPosix is an errno as CPython on Linux answers it: the number, the exception name
// (Objects/exceptions.c, ADD_ERRNO) and the message (strerror).
type pyPosix struct {
	num       int
	name, msg string
}

// The errnos pyExceptionText names, with Linux's numbers.
var (
	pyENOENT    = pyPosix{2, "FileNotFoundError", "No such file or directory"}
	pyEACCES    = pyPosix{13, "PermissionError", "Permission denied"}
	pyEEXIST    = pyPosix{17, "FileExistsError", "File exists"}
	pyENOTDIR   = pyPosix{20, "NotADirectoryError", "Not a directory"}
	pyENOTEMPTY = pyPosix{39, "OSError", "Directory not empty"}
)

// winPyPosix is the errno CPython's winerror_to_errno (PC/errmap.h) gives the Windows error code,
// for the errnos above; ok is false for any other code. underFile (a file where a folder was
// expected) makes a not-found code ENOTDIR, as Linux answers that failure. A pure table, so a
// test runs it on every OS.
func winPyPosix(code syscall.Errno, underFile bool) (pyPosix, bool) {
	switch code {
	case 2, 3: // ERROR_FILE_NOT_FOUND, ERROR_PATH_NOT_FOUND
		if underFile {
			return pyENOTDIR, true
		}
		return pyENOENT, true
	case 15, 18, 53, 67, 161, 206: // INVALID_DRIVE, NO_MORE_FILES, BAD_NETPATH, BAD_NET_NAME, BAD_PATHNAME, FILENAME_EXCED_RANGE
		return pyENOENT, true
	case 5, 16, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 65, 82, 83, 108, 132, 158, 167:
		// ACCESS_DENIED, CURRENT_DIRECTORY, WRITE_PROTECT ... SHARING_VIOLATION, LOCK_VIOLATION ... LOCK_FAILED
		return pyEACCES, true
	case 80, 183: // ERROR_FILE_EXISTS, ERROR_ALREADY_EXISTS
		return pyEEXIST, true
	case 267: // ERROR_DIRECTORY
		return pyENOTDIR, true
	case 145: // ERROR_DIR_NOT_EMPTY
		return pyENOTEMPTY, true
	}
	return pyPosix{}, false
}

// callNotDir reports whether a failed call met a file where a folder was expected, at one of the
// paths its error names (fileio.IsNotDir); a bare errno that fetch-rules made names none.
func callNotDir(err error) bool {
	for _, p := range fileio.ErrPaths(err) {
		if fileio.IsNotDir(err, p) {
			return true
		}
	}
	return false
}

// detail is the tail of the UnicodeDecodeError text for the first invalid sequence (kept
// byte-identical with 0.4.0 output; tests pin it; read by
// pycompat.BadSequence, the one table of UTF-8 sequence rules).
func (e *notUTF8Error) detail() string {
	b := e.data
	i := 0
	for i < len(b) {
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size == 1 {
			break
		}
		i += size
	}
	n, reason := pycompat.BadSequence(b[i:])
	if n == 1 {
		return fmt.Sprintf("byte 0x%02x in position %d: %s", b[i], i, reason)
	}
	return fmt.Sprintf("bytes in position %d-%d: %s", i, i+n-1, reason)
}
