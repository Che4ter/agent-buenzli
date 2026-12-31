// Package gotool runs a Go tool as a child of a hook and reads the paths and lines it prints.
package gotool

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/capbuf"
	"github.com/Che4ter/agent-buenzli/core/go/childenv"
	"github.com/Che4ter/agent-buenzli/core/go/proctree"
)

// waitDelay is how long a killed child is waited for before its pipes are closed (unit: time.Duration).
const waitDelay = 2 * time.Second

// leftOutCap bounds the output that LeftOut reads (unit: bytes; unmeasured).
const leftOutCap = 1 << 20

// ErrToolchain is the go command refusing for want of the module's toolchain.
var ErrToolchain = errors.New("the module's Go toolchain is not available")

// Env is the process environment with GOPROXY=off, so that a tool downloads nothing, no Go toolchain
// either: the go command takes the one a module asks for from PATH or the module cache and refuses
// when it is in neither (https://go.dev/doc/toolchain). The user's GOTOOLCHAIN stays, so the hooks run
// the Go that the project's own commands run.
func Env() []string { return append(os.Environ(), "GOPROXY=off") }

// A Child is one run of a tool.
type Child struct {
	Dir  string
	Env  []string // the whole environment; PWD becomes Dir (not for an empty Dir, not on Windows)
	Argv []string // the program and its arguments; not empty
	// Stdin is what the child reads; nil = nothing.
	Stdin []byte
	// OutputCap bounds what is kept of stdout and of stderr each (unit: bytes).
	OutputCap int
}

// Output is what a Child printed.
type Output struct {
	Stdout, Stderr string
	// Cut reports that one of the streams went over the cap.
	Cut bool
	// Toolchain wraps ErrToolchain and names the line of stderr with which the go command refused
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
	if c.Stdin != nil {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	cmd.WaitDelay = waitDelay
	err := proctree.Run(ctx, cmd, proctree.Group)
	res := Output{Stdout: out.String(), Stderr: errOut.String(), Cut: out.Cut() || errOut.Cut()}
	for line := range strings.Lines(res.Stderr) {
		// "go.mod requires go >= 1.99 (running go 1.27; GOTOOLCHAIN=local)", or after a line "downloading"
		// "download go1.99 for linux/amd64: toolchain not available"
		if strings.Contains(line, "requires go >=") || strings.Contains(line, "toolchain not available") {
			res.Toolchain = fmt.Errorf("%w: %s", ErrToolchain, FirstLine(line))
			break
		}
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

// leftOutFormat prints a package folder and, an indented line each, its files that the build leaves
// out.
const leftOutFormat = `{{.Dir}}{{range .IgnoredGoFiles}}{{"\n\t"}}{{.}}{{end}}`

// LeftOut is those of files (Go files, absolute paths below the module root mod) that a build of the
// module on this host leaves out, so that go vet and staticcheck do not see them: for a build
// constraint, for an import of "C" while cgo is off, or for a name that starts with "_" or ".". It
// asks `go list` with the environment env, since only the go command knows the tags, cgo and
// release that count there; with an error, which says that this is not known, it is nil.
func LeftOut(ctx context.Context, mod string, env, files []string) ([]string, error) {
	argv := []string{"go", "list", "-e", "-find", "-f", leftOutFormat}
	for _, f := range files {
		if arg := "./" + filepath.ToSlash(RelTo(mod, filepath.Dir(f))); !slices.Contains(argv, arg) {
			argv = append(argv, arg)
		}
	}
	res, err := Run(ctx, Child{Dir: mod, Env: env, Argv: argv, OutputCap: leftOutCap})
	switch {
	case res.Toolchain != nil:
		return nil, res.Toolchain
	case err != nil:
		return nil, fmt.Errorf("go list: %w: %s", err, FirstLine(res.Stderr))
	case res.Cut:
		return nil, errors.New("go list: output over the cap")
	}
	ignored, dir := map[string]bool{}, ""
	for line := range strings.Lines(res.Stdout) {
		line = strings.TrimRight(line, "\r\n")
		if name, ok := strings.CutPrefix(line, "\t"); ok {
			ignored[filepath.Join(dir, name)] = true
		} else {
			dir = InModule(mod, line)
		}
	}
	var out []string
	for _, f := range files {
		if name := filepath.Base(f); ignored[f] || name[0] == '_' || name[0] == '.' {
			out = append(out, f)
		}
	}
	return out, nil
}
