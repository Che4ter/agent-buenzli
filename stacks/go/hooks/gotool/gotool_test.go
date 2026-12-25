package gotool

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the child is a POSIX shell")
	}
	tests := []struct {
		name, script  string
		wantOut       string
		wantCut       bool
		wantToolchain bool
		wantExit      int
	}{
		{name: "output", script: "echo abc", wantOut: "abc\n"},
		{name: "over the cap", script: "echo abcdefghij", wantOut: "abcdefgh", wantCut: true},
		{name: "go line too new", script: "echo 'go.mod requires go >= 1.99' >&2; exit 1", wantToolchain: true, wantExit: 1},
		{name: "no such toolchain", script: "echo 'go: toolchain not available' >&2; exit 1", wantToolchain: true, wantExit: 1},
		{name: "another failure", script: "echo boom >&2; exit 3", wantExit: 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			capBytes := 1 << 10
			if tc.wantCut {
				capBytes = 8
			}
			res, err := Run(t.Context(), Child{Dir: t.TempDir(), Env: os.Environ(), Argv: []string{"/bin/sh", "-c", tc.script}, OutputCap: capBytes})
			code := 0
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			} else if err != nil {
				t.Fatalf("Run(%q) = %v, want an exit or no error", tc.script, err)
			}
			if code != tc.wantExit || res.Stdout != tc.wantOut || res.Cut != tc.wantCut || errors.Is(res.Toolchain, ErrToolchain) != tc.wantToolchain {
				t.Errorf("Run(%q) = %+v, exit %d, want stdout %q, cut %v, toolchain %v, exit %d",
					tc.script, res, code, tc.wantOut, tc.wantCut, tc.wantToolchain, tc.wantExit)
			}
		})
	}
}

func TestInModule(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "x.go")
	tests := []struct{ name, file, want string }{
		{"relative", "a.go", filepath.Join(link, "a.go")},
		{"absolute under the module", filepath.Join(link, "a.go"), filepath.Join(link, "a.go")},
		{"absolute under the resolved folder", filepath.Join(resolved, "b", "a.go"), filepath.Join(link, "b", "a.go")},
		{"outside", other, other},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := InModule(link, tc.file); got != tc.want {
				t.Errorf("InModule(%q, %q) = %q, want %q", link, tc.file, got, tc.want)
			}
		})
	}
}
