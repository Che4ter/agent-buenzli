package pycompat

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
)

func TestRepr(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{"plain", "'plain'"}, {"it's", `"it's"`}, {`a"b'c`, `'a"b\'c'`}, {"tab\t", `'tab\t'`}, {"\x01", `'\x01'`},
		{"é", "'é'"}, {"\u00a0", `'\xa0'`}, {"\u2028", `'\u2028'`}, {"\U0001F600", "'\U0001F600'"},
		{nil, "None"}, {true, "True"}, {false, "False"}, {int64(-3), "-3"},
		{1.5e20, "1.5e+20"}, {0.5, "0.5"}, {100.0, "100.0"}, {1e16, "1e+16"}, {1e-5, "1e-05"}, {123456789012345.0, "123456789012345.0"},
		{[]any{"a", int64(1)}, "['a', 1]"},
	} {
		t.Run(fmt.Sprintf("%#v", c.in), func(t *testing.T) {
			if got := Repr(c.in); got != c.want {
				t.Errorf("Repr(%#v) = %s, want %s", c.in, got, c.want)
			}
		})
	}
}

func TestFolderAnswerIsErrnoTwentyOneOnEveryOS(t *testing.T) {
	name, text := (&OSError{Path: "x", Err: syscall.EISDIR}).Exception()
	if name != "IsADirectoryError" || text != "[Errno 21] Is a directory: 'x'" {
		t.Fatalf("%q %q", name, text)
	}
}

func TestFolderReadAnswerOnEveryOS(t *testing.T) {
	dir := t.TempDir()
	_, readErr := os.ReadFile(dir)
	if readErr == nil {
		t.Fatalf("os.ReadFile(%q) = nil error, want one", dir)
	}
	call := &OSError{Path: dir, Err: readErr}
	name, text := call.Exception()
	want := "[Errno 21] Is a directory: " + ReprString(dir)
	if name != "IsADirectoryError" || text != want {
		t.Errorf("Exception of (%v) = %q %q, want IsADirectoryError %q", readErr, name, text, want)
	}
	if got := errkind.Of(call); got != errkind.NotRegular {
		t.Errorf("errkind.Of(OSError{%q, %v}) = %q, want %q", dir, readErr, got, errkind.NotRegular)
	}
}

func TestOSCallAnswerIsLinuxOnEveryOS(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	writeFileT(t, file, "x")
	full := filepath.Join(dir, "full")
	writeFileT(t, filepath.Join(full, "f"), "x")
	enotempty := 39 // Linux's number, which Windows answers too
	if runtime.GOOS != "windows" {
		enotempty = int(syscall.ENOTEMPTY) // macOS: 66, as CPython there says
	}
	below := filepath.Join(file, "x")
	missingBelow := filepath.Join(dir, "absent", "x")
	_, belowErr := os.OpenFile(below, os.O_CREATE|os.O_WRONLY, 0o600)
	_, missingErr := os.OpenFile(missingBelow, os.O_CREATE|os.O_WRONLY, 0o600)
	missingSrc := filepath.Join(dir, "absent-src")
	renameErr := os.Rename(missingSrc, file)
	for _, c := range []struct {
		name, path, path2 string
		err               error
		wantName          string
		wantText          string
		wantKind          errkind.Kind
	}{
		{"rename a missing source over a file", missingSrc, file, renameErr, "FileNotFoundError", "[Errno 2] No such file or directory: " + ReprString(missingSrc) + " -> " + ReprString(file), errkind.NotFound},
		{"mkdir over a file", file, "", os.Mkdir(file, 0o755), "FileExistsError", "[Errno 17] File exists: " + ReprString(file), errkind.IO},
		{"create below a file", below, "", belowErr, "NotADirectoryError", "[Errno 20] Not a directory: " + ReprString(below), errkind.IO},
		{"create below a missing folder", missingBelow, "", missingErr, "FileNotFoundError", "[Errno 2] No such file or directory: " + ReprString(missingBelow), errkind.NotFound},
		{"remove a folder that is not empty", full, "", os.Remove(full), "OSError", fmt.Sprintf("[Errno %d] Directory not empty: %s", enotempty, ReprString(full)), errkind.IO},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.err == nil {
				t.Fatalf("%s: the call did not fail", c.name)
			}
			call := &OSError{Path: c.path, Path2: c.path2, Err: c.err}
			name, text := call.Exception()
			if name != c.wantName || text != c.wantText {
				t.Errorf("Exception of (%v) = %q %q, want %q %q", c.err, name, text, c.wantName, c.wantText)
			}
			if got := errkind.Of(call); got != c.wantKind {
				t.Errorf("errkind.Of(OSError{%q, %v}) = %q, want %q", c.path, c.err, got, c.wantKind)
			}
		})
	}
}

func TestWindowsCodesMapAsCPython(t *testing.T) {
	for _, c := range []struct {
		code      syscall.Errno
		underFile bool
		want      posixError
		ok        bool
	}{
		{2, false, posixENOENT, true}, {3, false, posixENOENT, true}, {15, false, posixENOENT, true},
		{53, false, posixENOENT, true}, {67, false, posixENOENT, true}, {161, false, posixENOENT, true},
		{206, false, posixENOENT, true},
		{2, true, posixENOTDIR, true}, {3, true, posixENOTDIR, true}, {267, false, posixENOTDIR, true},
		{5, false, posixEACCES, true}, {32, false, posixEACCES, true}, {33, false, posixEACCES, true},
		{65, false, posixEACCES, true}, {167, false, posixEACCES, true},
		{80, false, posixEEXIST, true}, {183, false, posixEEXIST, true},
		{145, false, posixENOTEMPTY, true},
		{1, false, posixError{}, false}, {112, false, posixError{}, false}, {87, false, posixError{}, false},
	} {
		got, ok := winPosix(c.code, c.underFile)
		if got != c.want || ok != c.ok {
			t.Errorf("winPosix(%d, %v) = %v %v, want %v %v", c.code, c.underFile, got, ok, c.want, c.ok)
		}
	}
}

func writeFileT(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}
