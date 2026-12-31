package gotool

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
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

// TestEnvToolchain: a module that asks for a newer Go gets one that is installed, here on PATH, and is
// refused without a download when none is.
func TestEnvToolchain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the toolchain is a POSIX shell script")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go on PATH")
	}
	mod, bin := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(mod, "go.mod"), []byte("module m\n\ngo 1.999.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOTOOLCHAIN", "auto")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
	list := func() Output {
		// The error is the exit code; the cases look at what was printed.
		res, _ := Run(t.Context(), Child{Dir: mod, Env: Env(), Argv: []string{"go", "list"}, OutputCap: 1 << 10})
		return res
	}
	if res := list(); !errors.Is(res.Toolchain, ErrToolchain) || !strings.Contains(res.Toolchain.Error(), "go1.999.1") {
		t.Errorf("Run(go list, not installed).Toolchain = %v, want ErrToolchain with the version; stderr %q", res.Toolchain, res.Stderr)
	}
	if err := os.WriteFile(filepath.Join(bin, "go1.999.1"), []byte("#!/bin/sh\necho newer \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if res := list(); res.Stdout != "newer list\n" || res.Toolchain != nil {
		t.Errorf("Run(go list, installed) = %+v, want the newer Go", res)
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

// TestLeftOut asks the installed go.
func TestLeftOut(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go on PATH")
	}
	other := "windows"
	if runtime.GOOS == "windows" {
		other = "linux"
	}
	root := t.TempDir()
	texts := map[string]string{
		"go.mod":                 "module example.com/m\n\ngo 1.22\n",
		"a.go":                   "package m\n",
		"ignored.go":             "//go:build ignore\n\npackage main\n",
		"sub/x_" + other + ".go": "package sub\n",
		"sub/here.go":            "//go:build " + runtime.GOOS + "\n\npackage sub\n",
		"sub/tag_test.go":        "//go:build e2e\n\npackage sub\n",
		"sub/_x.go":              "package sub\n",
		"cgo/c.go":               "package cgo\n\nimport \"C\"\n",
		"broken/s.go":            "package broken\n\nfunc {\n",
	}
	var files []string
	for name, text := range texts {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if filepath.Ext(name) == ".go" {
			files = append(files, path)
		}
	}
	for name, tc := range map[string]struct {
		env  []string
		want []string
	}{
		"no tag, no cgo":   {[]string{"GOFLAGS=", "CGO_ENABLED=0"}, []string{"cgo/c.go", "ignored.go", "sub/_x.go", "sub/tag_test.go", "sub/x_" + other + ".go"}},
		"a tag in GOFLAGS": {[]string{"GOFLAGS='-tags=x,e2e'", "CGO_ENABLED=0"}, []string{"cgo/c.go", "ignored.go", "sub/_x.go", "sub/x_" + other + ".go"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := LeftOut(t.Context(), root, append(Env(), tc.env...), files)
			if err != nil {
				t.Fatal(err)
			}
			for i := range got {
				got[i] = filepath.ToSlash(RelTo(root, got[i]))
			}
			slices.Sort(got)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("LeftOut (-want +got):\n%s", diff)
			}
		})
	}
	t.Run("a go that fails", func(t *testing.T) {
		if got, err := LeftOut(t.Context(), root, append(Env(), "GOFLAGS=-nonsense"), files); err == nil || got != nil {
			t.Errorf("LeftOut = %v, %v, want an error alone", got, err)
		}
	})
}
