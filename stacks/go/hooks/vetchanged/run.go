package vetchanged

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/proctree"
)

// tools runs the Go toolchain for the hook; the unit tests stub it.
type tools interface {
	// goroot is `go env GOROOT` in the module root: the toolchain the module resolves.
	goroot(ctx context.Context, modRoot string) (string, error)
	// gofmt reports whether `gofmt -l file` lists file (not gofmt-formatted).
	gofmt(ctx context.Context, goroot, file string) (bool, error)
	// importPath is `go list -f {{.ImportPath}} dir` in the module root.
	importPath(ctx context.Context, modRoot, dir string) (string, error)
	// vet is the run of `go vet -json` on the package.
	vet(ctx context.Context, modRoot, importPath string) (vetRun, error)
}

// The failures of a tool run.
var (
	errNoGo      = errors.New("no go binary on PATH")
	errToolchain = errors.New("the module's Go toolchain is not available")
	errTimeout   = errors.New("timed out")
	errFailed    = errors.New("failed")
)

const (
	// outputCap bounds what one child's stdout and stderr keep each (unit: bytes).
	outputCap = 1 << 20
	// waitDelay is how long a killed child is waited for before its pipes are closed (unit: time.Duration).
	waitDelay = 2 * time.Second
)

// goTools is the real toolchain: `go` from PATH, never downloading (GOPROXY=off, GOTOOLCHAIN=local).
type goTools struct{}

// capped keeps the first outputCap bytes written to it and drops the rest.
type capped struct{ bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := outputCap - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// run runs name with args in dir under ctx. err is errNoGo (name not found), errTimeout (ctx
// ended), errToolchain (the module asks for a toolchain that is not installed) or errFailed (it
// could not start); a non-zero exit is no error, its code is returned.
func run(ctx context.Context, dir, name string, args ...string) (stdout, stderr string, code int, err error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local")
	var out, errOut capped
	cmd.Stdout, cmd.Stderr = &out, &errOut
	proctree.Confine(cmd)
	cmd.WaitDelay = waitDelay
	runErr := cmd.Run()
	stdout, stderr = out.String(), errOut.String()
	var exit *exec.ExitError
	switch {
	case errors.Is(runErr, exec.ErrNotFound):
		return "", "", 0, errNoGo
	case ctx.Err() != nil:
		return "", "", 0, errTimeout
	case isToolchainError(stderr):
		return "", "", 0, fmt.Errorf("%w: %s", errToolchain, firstLine(stderr))
	case errors.As(runErr, &exit):
		return stdout, stderr, exit.ExitCode(), nil
	case runErr != nil:
		return "", "", 0, fmt.Errorf("%w: %v", errFailed, runErr)
	}
	return stdout, stderr, 0, nil
}

// isToolchainError reports whether stderr is the go command refusing for want of the module's
// toolchain ("go.mod requires go >= 1.99 (running go 1.27; GOTOOLCHAIN=local)").
func isToolchainError(stderr string) bool {
	return strings.Contains(stderr, "requires go >=") || strings.Contains(stderr, "toolchain not available")
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func (goTools) goroot(ctx context.Context, modRoot string) (string, error) {
	out, stderr, code, err := run(ctx, modRoot, "go", "env", "GOROOT")
	if err != nil {
		return "", err
	}
	root := strings.TrimSpace(out)
	if code != 0 || root == "" {
		return "", fmt.Errorf("%w: go env GOROOT: %s", errFailed, firstLine(stderr))
	}
	return root, nil
}

func (goTools) gofmt(ctx context.Context, goroot, file string) (bool, error) {
	out, stderr, code, err := run(ctx, filepath.Dir(file), filepath.Join(goroot, "bin", "gofmt"), "-l", file)
	if errors.Is(err, errNoGo) {
		return false, fmt.Errorf("%w: no gofmt in %s", errFailed, goroot)
	}
	if err != nil {
		return false, err
	}
	if code != 0 { // a file that does not parse: vet says so, or the agent is mid-edit
		return false, fmt.Errorf("%w: gofmt: %s", errFailed, firstLine(stderr))
	}
	return strings.TrimSpace(out) != "", nil
}

func (goTools) importPath(ctx context.Context, modRoot, dir string) (string, error) {
	out, stderr, code, err := run(ctx, modRoot, "go", "list", "-f", "{{.ImportPath}}", dir)
	if err != nil {
		return "", err
	}
	path := strings.TrimSpace(out)
	if code != 0 || path == "" || strings.Contains(path, "\n") {
		return "", fmt.Errorf("%w: go list: %s", errFailed, firstLine(stderr))
	}
	return path, nil
}

func (goTools) vet(ctx context.Context, modRoot, importPath string) (vetRun, error) {
	out, stderr, code, err := run(ctx, modRoot, "go", "vet", "-json", importPath)
	if err != nil {
		return vetRun{}, err
	}
	if code != 0 && strings.TrimSpace(stderr) == "" {
		return vetRun{}, fmt.Errorf("%w: go vet exit %d", errFailed, code)
	}
	return vetRun{stdout: out, stderr: stderr, code: code}, nil
}
