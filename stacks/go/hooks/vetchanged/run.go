package vetchanged

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gowork"
)

// tools runs the Go toolchain for the hook; the unit tests stub it.
type tools interface {
	// goroot is `go env GOROOT` in the module root: the toolchain the module resolves.
	goroot(ctx context.Context, modRoot string) (string, error)
	// forModule is the tools for the module: outside every workspace when the go.work in effect
	// does not list it. With an error, which says that this is not known, they are unchanged.
	forModule(ctx context.Context, modRoot string) (tools, error)
	// gofmt is what gofmt would change in the file, whose content is source.
	gofmt(ctx context.Context, goroot, file string, source []byte) ([]checkrun.Hunk, error)
	// importPath is `go list -f {{.ImportPath}}` of the folder dir, run in the module root.
	importPath(ctx context.Context, modRoot, dir string) (string, error)
	// leftOut is gotool.LeftOut of files, run in the module root.
	leftOut(ctx context.Context, modRoot string, files []string) ([]string, error)
	// vet is the run of `go vet -json` on the package.
	vet(ctx context.Context, modRoot, importPath string) (vetRun, error)
}

// The failures of a tool run.
var (
	errNoGo    = errors.New("no go binary on PATH")
	errTimeout = errors.New("timed out")
	errFailed  = errors.New("failed")
	errCut     = errors.New("output over the cap")
	errNoGofmt = errors.New("no gofmt")
	errSyntax  = errors.New("does not parse")
)

const (
	// outputCap bounds what one child's stdout and stderr keep each (unit: bytes). Output over it is
	// not read at all: cut JSON does not decode, and part of it does not tell what was checked.
	outputCap = 1 << 20
	// formatCap is outputCap for gofmt, whose diff holds the file twice at most (unit: bytes).
	formatCap = 3 * maxSource
)

// diffHeader starts a part of gofmt's diff, syntaxAt a line of its stderr that places an error in the
// code; a `//line` gives it any file name, and perhaps no column.
var (
	diffHeader = regexp.MustCompile(`^@@ -([0-9]+)(?:,[0-9]+)? \+[0-9]+(?:,[0-9]+)? @@`)
	syntaxAt   = regexp.MustCompile(`(?m)^\S.*?:[0-9]+(?::[0-9]+)?: `)
)

// goTools is the real toolchain: `go` from PATH, never downloading (GOPROXY=off),
// and with GOWORK=off when noWork is set.
type goTools struct{ noWork bool }

// env is the environment of the tools.
func (t goTools) env() []string {
	env := gotool.Env()
	if t.noWork {
		env = append(env, gowork.Off)
	}
	return env
}

// loadError is a go list that failed; stderr is its whole output, which names the cause.
type loadError struct{ stderr string }

func (e *loadError) Error() string {
	return fmt.Sprintf("%v: go list: %s", errFailed, gotool.FirstLine(e.stderr))
}

func (e *loadError) Unwrap() error { return errFailed }

// run runs name with args in dir under ctx. err is errNoGo (name not found), errTimeout (ctx
// ended), gotool.ErrToolchain (the module asks for a toolchain that is not installed), errCut (an
// output over outputCap) or errFailed (it could not start, or a signal ended it); a non-zero exit is no error, its code is returned.
func (t goTools) run(ctx context.Context, dir, name string, args ...string) (stdout, stderr string, code int, err error) {
	return t.child(ctx, toolrun.Call{Dir: dir, Name: name, Args: args, MaxOut: outputCap})
}

// child is run for c, whose environment it sets.
func (t goTools) child(ctx context.Context, c toolrun.Call) (stdout, stderr string, code int, err error) {
	c.Env = t.env()
	res, runErr := gotool.Run(ctx, c)
	switch {
	case errors.Is(runErr, exec.ErrNotFound):
		return "", "", 0, errNoGo
	case ctx.Err() != nil:
		return "", "", 0, errTimeout
	case res.Toolchain != nil:
		return "", "", 0, res.Toolchain
	case res.Cut:
		return "", "", 0, errCut
	case runErr != nil:
		return "", "", 0, fmt.Errorf("%w: %v", errFailed, runErr)
	case res.Code < 0: // a signal ended it
		return "", "", 0, fmt.Errorf("%w: %s", errFailed, res.Status)
	}
	return res.Stdout, res.Stderr, res.Code, nil
}

func (t goTools) forModule(ctx context.Context, modRoot string) (tools, error) {
	excluded, err := gowork.Excludes(ctx, modRoot, t.env())
	if err != nil {
		return t, err
	}
	return goTools{noWork: t.noWork || excluded}, nil
}

func (t goTools) goroot(ctx context.Context, modRoot string) (string, error) {
	out, stderr, code, err := t.run(ctx, modRoot, "go", "env", "GOROOT")
	if err != nil {
		return "", err
	}
	root := strings.TrimSpace(out)
	if code != 0 || root == "" {
		return "", fmt.Errorf("%w: go env GOROOT: %s", errFailed, gotool.FirstLine(stderr))
	}
	return root, nil
}

// gofmt compares the file as it would be with line breaks of "\n" only, the form that Git stores and
// gofmt writes: a checkout with "\r\n" is not unformatted for that.
func (t goTools) gofmt(ctx context.Context, goroot, file string, source []byte) ([]checkrun.Hunk, error) {
	tool := filepath.Join(goroot, "bin", "gofmt")
	if _, err := exec.LookPath(tool); errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w in %s", errNoGofmt, filepath.Dir(tool))
	}
	source = bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n"))
	out, stderr, code, err := t.child(ctx, toolrun.Call{Dir: filepath.Dir(file), Name: tool, Args: []string{"-d"}, Stdin: source, MaxOut: formatCap})
	switch {
	case err != nil:
		return nil, err
	case code != 0 && syntaxAt.MatchString(stderr): // the agent is mid-edit
		return nil, fmt.Errorf("%w: gofmt: %s", errSyntax, gotool.FirstLine(stderr))
	case code != 0 && out == "": // a difference is exit 1 too
		return nil, fmt.Errorf("%w: gofmt exit %d: %s", errFailed, code, gotool.FirstLine(stderr))
	case out == "":
		return nil, nil
	}
	hunks := checkrun.Hunks([]byte(out), diffHeader, bytes.Count(source, []byte("\n"))+1)
	if len(hunks) == 0 {
		return nil, fmt.Errorf("%w: gofmt: output of an unknown form", errFailed)
	}
	return hunks, nil
}

// importPath names dir to go list relative to the module root: below a linked module folder an
// absolute path is outside the module for a go that does not have that link in $PWD.
func (t goTools) importPath(ctx context.Context, modRoot, dir string) (string, error) {
	rel, ok := project.Rel(modRoot, dir)
	if !ok {
		return "", fmt.Errorf("%w: package folder outside the module", errFailed)
	}
	arg := "."
	if rel != "." {
		arg = "./" + rel
	}
	out, stderr, code, err := t.run(ctx, modRoot, "go", "list", "-f", "{{.ImportPath}}", arg)
	if err != nil {
		return "", err
	}
	path := strings.TrimSpace(out)
	if code != 0 || path == "" || strings.Contains(path, "\n") {
		return "", &loadError{stderr: stderr}
	}
	return path, nil
}

func (t goTools) leftOut(ctx context.Context, modRoot string, files []string) ([]string, error) {
	out, err := gotool.LeftOut(ctx, modRoot, t.env(), files)
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, errTimeout
	case errors.Is(err, exec.ErrNotFound):
		return nil, errNoGo
	}
	return out, err
}

func (t goTools) vet(ctx context.Context, modRoot, importPath string) (vetRun, error) {
	out, stderr, code, err := t.run(ctx, modRoot, "go", "vet", "-json", importPath)
	if err != nil {
		return vetRun{}, err
	}
	if code != 0 && strings.TrimSpace(stderr) == "" {
		return vetRun{}, fmt.Errorf("%w: go vet exit %d", errFailed, code)
	}
	return vetRun{stdout: out, stderr: stderr, code: code}, nil
}
