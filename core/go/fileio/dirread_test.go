package fileio

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

// TestIsDirRead runs on every OS: reading a real folder as a file is a folder read (EISDIR on
// POSIX, ERROR_INVALID_FUNCTION on Windows); a missing file and a permission error are not.
func TestIsDirRead(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	write(t, file, "x")
	_, folderErr := os.ReadFile(dir)
	missing := filepath.Join(dir, "absent")
	_, missingErr := os.ReadFile(missing)
	for _, c := range []struct {
		name string
		err  error
		path string
		want bool
	}{
		{"a folder read with os.ReadFile", folderErr, dir, true},
		{"a missing file", missingErr, missing, false},
		{"a permission error on a folder path", &fs.PathError{Op: "open", Path: dir, Err: syscall.EACCES}, dir, false},
		{"nil", nil, dir, false},
		{"a bare EISDIR without a path", syscall.EISDIR, "", true},
		// errno 1 is ERROR_INVALID_FUNCTION on Windows (a folder only when the path is one) and
		// EPERM elsewhere (never a folder read)
		{"errno 1 on a folder path", &fs.PathError{Op: "read", Path: dir, Err: syscall.Errno(1)}, dir, runtime.GOOS == "windows"},
		{"errno 1 on a file path", &fs.PathError{Op: "read", Path: file, Err: syscall.Errno(1)}, file, false},
		{"errno 1 without a path", syscall.Errno(1), "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := IsDirRead(c.err, c.path); got != c.want {
				t.Errorf("IsDirRead(%v, %q) = %v, want %v", c.err, c.path, got, c.want)
			}
		})
	}
}

// TestIsNotDirAndIsNotExist runs on every OS: a file where a folder is expected (a path below a
// file, a file listed as a folder) is "not a folder" and never "not there", as Linux answers with
// ENOTDIR (Windows says ERROR_PATH_NOT_FOUND, which Go counts as fs.ErrNotExist); a path whose
// folder is missing is "not there" on every OS.
func TestIsNotDirAndIsNotExist(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	write(t, file, "x")
	below := filepath.Join(file, "x")
	deeper := filepath.Join(file, "x", "y")
	missing := filepath.Join(dir, "absent")
	missingBelow := filepath.Join(dir, "absent", "x")
	errOf := func(_ any, err error) error { return err }
	renameErr := os.Rename(missing, file) // a *os.LinkError whose New is an existing file
	for _, c := range []struct {
		name         string
		err          error
		path         string
		notDir, gone bool
	}{
		{"os.Stat below a file", errOf(os.Stat(below)), below, true, false},
		{"os.Lstat two levels below a file", errOf(os.Lstat(deeper)), deeper, true, false},
		{"os.ReadFile below a file", errOf(os.ReadFile(below)), below, true, false},
		{"Read below a file", errOf(Read(below, 10)), below, true, false},
		{"os.ReadDir of a file", errOf(os.ReadDir(file)), file, true, false},
		{"List of a file", errOf(List(file, ".md")), file, true, false},
		{"os.OpenFile create below a file", errOf(os.OpenFile(below, os.O_CREATE|os.O_WRONLY, 0o600)), below, true, false},
		{"os.Stat of a missing file", errOf(os.Stat(missing)), missing, false, true},
		{"os.Stat below a missing folder", errOf(os.Stat(missingBelow)), missingBelow, false, true},
		{"os.ReadDir of a missing folder", errOf(os.ReadDir(missing)), missing, false, true},
		{"Read of a missing file", errOf(Read(missing, 10)), missing, false, true},
		{"nil", nil, file, false, false},
		{"a permission error", &fs.PathError{Op: "open", Path: below, Err: syscall.EACCES}, below, false, false},
		// a not-found code on a path that is a file now (created after the failure): its folders
		// decide, never the path itself (errno 2 is ENOENT on every OS, ERROR_FILE_NOT_FOUND on Windows)
		{"errno 2 on a path that is a file now", &fs.PathError{Op: "open", Path: file, Err: syscall.Errno(2)}, file, false, true},
		{"os.Rename of a missing source over a file, at the source", renameErr, missing, false, true},
		{"os.Rename of a missing source over a file, at the target", renameErr, file, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.err == nil && c.name != "nil" {
				t.Fatalf("%s: no error", c.name)
			}
			if got := IsNotDir(c.err, c.path); got != c.notDir {
				t.Errorf("IsNotDir(%v, %q) = %v, want %v", c.err, c.path, got, c.notDir)
			}
			if got := IsNotExist(c.err, c.path); got != c.gone {
				t.Errorf("IsNotExist(%v, %q) = %v, want %v", c.err, c.path, got, c.gone)
			}
		})
	}
}

// TestWinNotDir drives the Windows rule of IsNotDir on every OS with errors carrying Windows codes
// (2 ERROR_FILE_NOT_FOUND, 3 ERROR_PATH_NOT_FOUND, 267 ERROR_DIRECTORY): a not-found code is a
// file where a folder goes only when a folder level of the path is a file, or when Windows
// reached the path itself as a file (a readdir of it, or a folder open of it); a path that is a
// file now (a rename's existing target, a file made after the failure) is not.
func TestWinNotDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	write(t, file, "x")
	below := filepath.Join(file, "x")
	missing := filepath.Join(dir, "absent")
	rename := &os.LinkError{Op: "rename", Old: missing, New: file, Err: syscall.Errno(2)}
	for _, c := range []struct {
		name string
		err  error
		path string
		want bool
	}{
		{"path not found below a file", &fs.PathError{Op: "open", Path: below, Err: syscall.Errno(3)}, below, true},
		{"file not found below a file", &fs.PathError{Op: "CreateFile", Path: below, Err: syscall.Errno(2)}, below, true},
		{"readdir of a file", &fs.PathError{Op: "readdir", Path: file, Err: syscall.Errno(3)}, file, true},
		{"folder open of a file", &fs.PathError{Op: "open", Path: file, Err: syscall.Errno(3)}, file, true},
		{"ERROR_DIRECTORY", &fs.PathError{Op: "open", Path: missing, Err: syscall.Errno(267)}, missing, true},
		{"a missing file", &fs.PathError{Op: "open", Path: missing, Err: syscall.Errno(2)}, missing, false},
		{"file not found on a path that is a file now", &fs.PathError{Op: "open", Path: file, Err: syscall.Errno(2)}, file, false},
		{"rename of a missing source, at the source", rename, missing, false},
		{"rename of a missing source, at the existing target", rename, file, false},
		{"a bare code without a path", syscall.Errno(3), "", false},
		{"another code", &fs.PathError{Op: "open", Path: below, Err: syscall.Errno(5)}, below, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := winNotDir(c.err, c.path); got != c.want {
				t.Errorf("winNotDir(%v, %q) = %v, want %v", c.err, c.path, got, c.want)
			}
		})
	}
}
