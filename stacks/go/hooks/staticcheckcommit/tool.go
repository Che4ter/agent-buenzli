package staticcheckcommit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/proctree"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/modcache"
)

// toolPath is the import path of the staticcheck command, as a go.mod tool directive names it.
const toolPath = "honnef.co/go/tools/cmd/staticcheck"

// A Source is where ResolveTool found staticcheck.
type Source string

// The sources ResolveTool reports.
const (
	SourceGoTool Source = "go tool" // the module's tool directive, run as `go tool staticcheck`
	SourcePath   Source = "PATH"    // a staticcheck binary on PATH
)

// The failures of a staticcheck lookup or run.
var (
	// ErrNoTool is returned by ResolveTool when neither the module's tool directive (with a go
	// binary on PATH) nor a staticcheck on PATH is there.
	ErrNoTool = errors.New("no staticcheck: no tool directive in go.mod and none on PATH")
	// ErrToolTooOld is a run of a staticcheck built with an older Go than the one installed: it
	// cannot read the export data of the standard library ("export data", "unsupported version").
	ErrToolTooOld = errors.New("staticcheck is built with an older Go than the toolchain")

	errToolchain = errors.New("the module's Go toolchain is not available")
	errTimeout   = errors.New("timed out")
	errFailed    = errors.New("failed")
)

const (
	// goModCap bounds the read of go.mod (unit: bytes).
	goModCap = 1 << 20
	// outputCap bounds what one run keeps of stdout and of stderr each (unit: bytes).
	outputCap = 4 << 20
	// waitDelay is how long a killed child is waited for before its pipes are closed (unit: time.Duration).
	waitDelay = 2 * time.Second
)

// tooOld matches what a staticcheck built with an older Go prints when it reads newer export data.
var tooOld = regexp.MustCompile(`export data|unsupported version`)

// ResolveTool is the command that runs staticcheck for the module at module, in order: `go tool
// staticcheck` (source SourceGoTool) when go.mod has a `tool honnef.co/go/tools/cmd/staticcheck`
// line and a go binary is on PATH; else the staticcheck on PATH (SourcePath); else ErrNoTool. It
// reads go.mod and PATH only, and never downloads or runs anything.
func ResolveTool(ctx context.Context, module string) (argv []string, source Source, err error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if hasToolDirective(filepath.Join(module, "go.mod")) {
		if _, err := exec.LookPath("go"); err == nil {
			return []string{"go", "tool", "staticcheck"}, SourceGoTool, nil
		}
	}
	if p, err := exec.LookPath("staticcheck"); err == nil {
		return []string{p}, SourcePath, nil
	}
	return nil, "", ErrNoTool
}

// hasToolDirective reports whether the go.mod at path declares the staticcheck tool, in a `tool`
// line or a `tool ( … )` block; an unreadable file has none.
func hasToolDirective(path string) bool {
	data, err := fileio.Read(path, goModCap)
	if err != nil {
		return false
	}
	inBlock := false
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), goModCap)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "//")
		fields := strings.Fields(line)
		switch {
		case len(fields) == 0:
		case inBlock && fields[0] == ")":
			inBlock = false
		case inBlock:
			if strings.Trim(fields[0], `"`) == toolPath {
				return true
			}
		case fields[0] == "tool" && len(fields) >= 2 && fields[1] == "(":
			inBlock = true
		case fields[0] == "tool" && len(fields) >= 2 && strings.Trim(fields[1], `"`) == toolPath:
			return true
		}
	}
	return false
}

// diagnostic is one line of `staticcheck -f json`.
type diagnostic struct {
	Code     string `json:"code"`
	Location struct {
		File string `json:"file"`
		Line int    `json:"line"`
	} `json:"location"`
	Message string `json:"message"`
}

// result is one staticcheck run: the findings with a position, the count of "compile" entries
// (packages that do not load or type-check, which the hook never reports), and, when every entry
// is a compile entry and one names dependencies missing from the module cache, its line.
type result struct {
	findings []diagnostic
	compile  int
	missing  string
}

// capped keeps the first outputCap bytes written to it and drops the rest.
type capped struct{ bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := outputCap - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// runStaticcheck runs argv with `-f json` and the package patterns in the module root under ctx,
// with GOPROXY=off and GOTOOLCHAIN=local (nothing is downloaded). err is ErrNoTool (the program is
// not found), errTimeout (ctx ended), errToolchain (the module asks for a Go that is not
// installed), ErrToolTooOld, or errFailed (it could not start, or failed without JSON output).
func runStaticcheck(ctx context.Context, module string, argv, patterns []string) (result, error) {
	args := append(append(append([]string{}, argv[1:]...), "-f", "json"), patterns...)
	cmd := exec.CommandContext(ctx, argv[0], args...)
	cmd.Dir = module
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local")
	var out, errOut capped
	cmd.Stdout, cmd.Stderr = &out, &errOut
	proctree.Confine(cmd)
	cmd.WaitDelay = waitDelay
	runErr := cmd.Run()
	stderr := errOut.String()
	var exit *exec.ExitError
	switch {
	case errors.Is(runErr, exec.ErrNotFound):
		return result{}, ErrNoTool
	case ctx.Err() != nil:
		return result{}, errTimeout
	case strings.Contains(stderr, "requires go >=") || strings.Contains(stderr, "toolchain not available"):
		return result{}, fmt.Errorf("%w: %s", errToolchain, firstLine(stderr))
	case tooOld.MatchString(stderr):
		return result{}, fmt.Errorf("%w: %s", ErrToolTooOld, firstLine(stderr))
	case runErr != nil && !errors.As(runErr, &exit):
		return result{}, fmt.Errorf("%w: %v", errFailed, runErr)
	}
	got, n := parse(out.String())
	for _, d := range got.compileMessages {
		if tooOld.MatchString(d) {
			return result{}, fmt.Errorf("%w: %s", ErrToolTooOld, firstLine(d))
		}
	}
	if exit != nil && n == 0 {
		if line, ok := modcache.Missing(stderr); ok { // `go tool staticcheck` whose tool module is not cached
			return result{missing: line}, nil
		}
		return result{}, fmt.Errorf("%w: exit %d: %s", errFailed, exit.ExitCode(), firstLine(stderr))
	}
	res := result{findings: got.findings, compile: len(got.compileMessages)}
	if n > 0 && n == res.compile {
		for _, msg := range got.compileMessages {
			if line, ok := modcache.Missing(msg); ok {
				res.missing = line
				break
			}
		}
	}
	return res, nil
}

// parsed is the JSON lines of one run, the compile entries apart.
type parsed struct {
	findings        []diagnostic
	compileMessages []string
}

// parse reads the JSON lines of stdout; a line that is no diagnostic is skipped. n is the count
// of lines read as diagnostics.
func parse(stdout string) (p parsed, n int) {
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var d diagnostic
		if json.Unmarshal([]byte(line), &d) != nil || d.Code == "" {
			continue
		}
		n++
		switch {
		case d.Code == "compile":
			p.compileMessages = append(p.compileMessages, d.Message)
		case d.Location.File != "" && d.Location.Line > 0:
			p.findings = append(p.findings, d)
		}
	}
	return p, n
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}
