package fetchrules

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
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
		kind, msg, num := "OSError", errno.Error(), int(errno)
		if runtime.GOOS == "windows" && errno == 1 { // ERROR_INCORRECT_FUNCTION
			// reading a folder as a file fails so on Windows; answer as on POSIX
			if info, err := os.Stat(t.path); err == nil && info.IsDir() {
				errno = syscall.EISDIR
			}
		}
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
