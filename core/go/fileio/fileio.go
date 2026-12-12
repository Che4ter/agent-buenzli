// Package fileio holds the project-file primitives every reader shares, so a bug class is fixed
// once:
//
//   - List names a folder's entries by suffix with os.ReadDir, never filepath.Glob over a path: a
//     project root may hold `[`, `*`, `?` or `\`, which a glob reads as syntax (and then matches
//     nothing, silently).
//   - Read and Head open a file without blocking (O_NONBLOCK), check on the open descriptor that it
//     is a regular file, and read at most a stated number of bytes (rule INPUT-03): a FIFO, a device or a
//     folder named like a project file is an error, never a hang.
//   - ReadDirN lists at most a stated number of a folder's entries (rule INPUT-03), opened as Open
//     opens a file: a FIFO named like the folder is an error, never a hang.
//   - IsFile and IsDir answer a yes or no about a path (links followed, any error is no), and Within
//     is the one lexical containment test of a path below a root (Windows: case folded, "/" and
//     "\" alike).
//
// Core and stack packages import it; it imports only the standard library.
package fileio

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// ErrNotRegular is the error of Read and Head for a path that is not a regular file (a folder, a
// FIFO, a device, a socket).
var ErrNotRegular = errors.New("not a regular file")

// TooLargeError is the error of Read for a file over its limit; only limit+1 bytes were read.
type TooLargeError struct {
	Path  string
	Limit int64
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("%s is larger than %d bytes", filepath.Base(e.Path), e.Limit)
}

// Open opens path for reading without blocking and returns it only when it is a regular file (else
// an error wrapping ErrNotRegular); the caller closes it.
func Open(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, &os.PathError{Op: "open", Path: path, Err: ErrNotRegular}
	}
	return f, nil
}

// Read is the whole regular file at path, at most limit bytes; a larger file is a *TooLargeError,
// a file that is not regular wraps ErrNotRegular, and an open error is returned as os gives it.
func Read(path string, limit int64) ([]byte, error) {
	f, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, &TooLargeError{Path: path, Limit: limit}
	}
	return data, nil
}

// Head is the first limit bytes of the regular file at path (the rest is not read and not an
// error); errors as for Read.
func Head(path string, limit int64) ([]byte, error) {
	f, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

// List is the paths (dir joined with the name) of the entries of dir whose name ends with one of
// suffixes, sorted; any entry type, as a glob `dir/*<suffix>` would match. The error is
// os.ReadDir's (a missing folder is fs.ErrNotExist).
func List(dir string, suffixes ...string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		for _, s := range suffixes {
			if strings.HasSuffix(name, s) {
				out = append(out, filepath.Join(dir, name))
				break
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

// ReadDirN is at most n entries of the folder dir, sorted by name, and whether it holds more than
// n. It opens dir without blocking and checks on the descriptor that it is a folder (else an error
// wrapping syscall.ENOTDIR); an open error is returned as os gives it. At most n+1 entries are
// read, in directory order: with more true the entries are not the folder's alphabetically first
// n, so a caller that stops on more does not use them. n <= 0 lists none and says more when
// the folder is not empty.
func ReadDirN(dir string, n int) (entries []os.DirEntry, more bool, err error) {
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	if !info.IsDir() {
		return nil, false, &os.PathError{Op: "readdir", Path: dir, Err: syscall.ENOTDIR}
	}
	n = max(n, 0)
	entries, err = f.ReadDir(n + 1)
	if errors.Is(err, io.EOF) && len(entries) == 0 {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	if len(entries) > n {
		return entries[:n], true, nil
	}
	return entries, false, nil
}

// IsNotExist reports whether err says path is not there the way Linux says it: fs.ErrNotExist,
// except a file where a folder was expected (IsNotDir), which Windows also counts as not-exist.
func IsNotExist(err error, path string) bool {
	return errors.Is(err, fs.ErrNotExist) && !IsNotDir(err, path)
}

// ErrPaths are the paths a failed call names in err's chain: a *fs.PathError's Path, an
// *os.LinkError's Old and New; none for a bare errno. IsDirRead and IsNotDir take one of them.
func ErrPaths(err error) []string {
	var pe *fs.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		return []string{pe.Path}
	case errors.As(err, &le):
		return []string{le.Old, le.New}
	}
	return nil
}
