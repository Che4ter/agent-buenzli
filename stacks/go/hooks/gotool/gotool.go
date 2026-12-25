// Package gotool runs a Go tool as a child of a hook and reads the paths and lines it prints.
package gotool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/capbuf"
	"github.com/Che4ter/agent-buenzli/core/go/childenv"
	"github.com/Che4ter/agent-buenzli/core/go/proctree"
)

// waitDelay is how long a killed child is waited for before its pipes are closed (unit: time.Duration).
const waitDelay = 2 * time.Second

// ErrToolchain is the go command refusing for want of the module's toolchain.
var ErrToolchain = errors.New("the module's Go toolchain is not available")

// Env is the process environment with GOPROXY=off and GOTOOLCHAIN=local, so that a tool downloads
// nothing.
func Env() []string { return append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local") }

// A Child is one run of a tool.
type Child struct {
	Dir  string
	Env  []string // the whole environment; PWD becomes Dir (not for an empty Dir, not on Windows)
	Argv []string // the program and its arguments; not empty
	// OutputCap bounds what is kept of stdout and of stderr each (unit: bytes).
	OutputCap int
}

// Output is what a Child printed.
type Output struct {
	Stdout, Stderr string
	// Cut reports that one of the streams went over the cap.
	Cut bool
	// Toolchain wraps ErrToolchain and names the first line of stderr when the go command refused
	// for want of the module's toolchain, else it is nil.
	Toolchain error
}

// Run runs c until it ends or ctx does; the child ends with everything it started. The error is
// that of the run: an *exec.ExitError for a non-zero exit, one wrapping exec.ErrNotFound when the
// program is not there. The output is returned with an error too.
func Run(ctx context.Context, c Child) (Output, error) {
	cmd := exec.CommandContext(ctx, c.Argv[0], c.Argv[1:]...)
	cmd.Dir, cmd.Env = c.Dir, childenv.WithPWD(c.Env, c.Dir)
	out, errOut := capbuf.New(c.OutputCap), capbuf.New(c.OutputCap)
	cmd.Stdout, cmd.Stderr = out, errOut
	cmd.WaitDelay = waitDelay
	err := proctree.Run(ctx, cmd, proctree.Group)
	res := Output{Stdout: out.String(), Stderr: errOut.String(), Cut: out.Cut() || errOut.Cut()}
	// e.g. "go.mod requires go >= 1.99 (running go 1.27; GOTOOLCHAIN=local)"
	if strings.Contains(res.Stderr, "requires go >=") || strings.Contains(res.Stderr, "toolchain not available") {
		res.Toolchain = fmt.Errorf("%w: %s", ErrToolchain, FirstLine(res.Stderr))
	}
	return res, err
}

// FirstLine is the first line of s without the blank space around s.
func FirstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// InModule is a path a tool printed (absolute, or relative to the module root mod) as a path below
// mod, also when the tool names mod with its symbolic links resolved; another absolute path is
// returned unchanged.
func InModule(mod, file string) string {
	if !filepath.IsAbs(file) {
		return filepath.Join(mod, file)
	}
	if real, err := filepath.EvalSymlinks(mod); err == nil && real != mod {
		if rel := RelTo(real, file); rel != file {
			return filepath.Join(mod, rel)
		}
	}
	return file
}

// RelTo is path relative to base when it is inside it, else path.
func RelTo(base, path string) string {
	if base == "" {
		return path
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	return rel
}
