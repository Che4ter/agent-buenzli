// Package errkind names what failed with a stable kind string, the one value a hook-log record's
// "error" key and the "(<kind>)" of an explain or setup line carry. A Go type name is not stable
// (a wrapped error says *fmt.wrapError) and means nothing to a reader of the log; a kind does.
//
// The kinds, chosen by the code and stable across releases:
//
//	panic        a recovered panic (the recover sites pass Panic directly)
//	timeout      a deadline passed or the call was cancelled
//	not_found    a file, folder or program that is not there
//	permission   the operating system denied access
//	not_regular  a folder, FIFO or device where a regular file was expected
//	too_large    input over its read cap
//	decode       bytes that are not UTF-8, JSON or TOML as expected, or that end too early
//	refused      input that was read and refused, with its own message (an invalid buenzli.toml)
//	io           any other operating-system call that failed
//	other        anything else
//
// Of maps an error to its kind; it is the one mapping. An error type that knows its kind better
// than its wrapped cause has a method Kind() Kind; New makes such an error from a message.
//
// It imports only the standard library and core/go/fileio.
package errkind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"syscall"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

// Kind is a stable name for what failed (see the package doc).
type Kind string

// The kinds; their strings are a log contract and never change.
const (
	Panic      Kind = "panic"
	Timeout    Kind = "timeout"
	NotFound   Kind = "not_found"
	Permission Kind = "permission"
	NotRegular Kind = "not_regular"
	TooLarge   Kind = "too_large"
	Decode     Kind = "decode"
	Refused    Kind = "refused"
	IO         Kind = "io"
	Other      Kind = "other"
)

// Of is the kind of err ("" for nil). The outermost error with a Kind method decides; then the
// standard library's errors, checked with errors.Is and errors.As; Other for the rest.
func Of(err error) Kind {
	if err == nil {
		return ""
	}
	var own interface{ Kind() Kind }
	if errors.As(err, &own) {
		return own.Kind()
	}
	var big *fileio.TooLargeError
	var syntax *json.SyntaxError
	var typ *json.UnmarshalTypeError
	var path *fs.PathError
	var link *os.LinkError
	var sys *os.SyscallError
	var errno syscall.Errno
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.Is(err, os.ErrDeadlineExceeded):
		return Timeout
	case errors.As(err, &big):
		return TooLarge
	case errors.Is(err, fileio.ErrNotRegular), isDirRead(err):
		return NotRegular
	case isNotExist(err), errors.Is(err, exec.ErrNotFound):
		return NotFound
	case errors.Is(err, fs.ErrPermission):
		return Permission
	case errors.As(err, &syntax), errors.As(err, &typ), errors.Is(err, io.ErrUnexpectedEOF):
		return Decode
	case errors.As(err, &path), errors.As(err, &link), errors.As(err, &sys), errors.As(err, &errno):
		return IO
	}
	return Other
}

// isDirRead is fileio.IsDirRead with the paths err names (Windows needs one to tell a folder).
func isDirRead(err error) bool {
	for _, p := range fileio.ErrPaths(err) {
		if fileio.IsDirRead(err, p) {
			return true
		}
	}
	return fileio.IsDirRead(err, "")
}

// isNotExist is fs.ErrNotExist the way Linux says it: not a file where a folder was expected at
// one of the paths err names (fileio.IsNotDir; Windows counts that as not-exist).
func isNotExist(err error) bool {
	if !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	for _, p := range fileio.ErrPaths(err) {
		if fileio.IsNotDir(err, p) {
			return false
		}
	}
	return true
}

// New returns an error with text msg and kind k (for a sentinel that errors.New would make).
func New(k Kind, msg string) error { return &kindError{k, msg} }

// NotUTF8 is the Decode error of data, the bytes of name, which are not UTF-8.
func NotUTF8(name string, data []byte) error {
	at := 0
	for at < len(data) {
		r, size := utf8.DecodeRune(data[at:])
		if r == utf8.RuneError && size == 1 {
			break
		}
		at += size
	}
	return New(Decode, fmt.Sprintf("%s is not UTF-8 text (byte %d)", name, at+1))
}

type kindError struct {
	kind Kind
	msg  string
}

func (e *kindError) Error() string { return e.msg }

// Kind is the kind New was given.
func (e *kindError) Kind() Kind { return e.kind }
