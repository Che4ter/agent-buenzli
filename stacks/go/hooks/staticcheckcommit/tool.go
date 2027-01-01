package staticcheckcommit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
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
	// cannot read the export data of the standard library ("export data", "unsupported version"), or
	// reads its source and does not know what is new there.
	ErrToolTooOld = errors.New("staticcheck is built with an older Go than the toolchain")

	errNoGo    = errors.New("no go binary on PATH")
	errTimeout = errors.New("timed out")
	errFailed  = errors.New("failed")
	errCut     = errors.New("output over the cap")
)

const (
	// goModCap bounds the read of go.mod (unit: bytes).
	goModCap = 1 << 20
	// outputCap bounds what one run keeps of stdout and of stderr each (unit: bytes). Output over it
	// is not read at all: part of it does not tell which packages were checked.
	outputCap = 4 << 20
)

// noGoText is what staticcheck prints when it finds no go command to load packages with
// (staticcheck 0.8.2, run without go on PATH).
const noGoText = "go command required, not found"

// tooOld matches what a staticcheck built with an older Go prints when it reads newer export data.
var tooOld = regexp.MustCompile(`export data|unsupported version`)

// placed is a message that starts with its place: staticcheck gives the entry of a package that does not
// type-check no location when the error is in a dependency (0.8.2).
var placed = regexp.MustCompile(`^(.+\.go):\d+(:\d+)?: `)

// inGoroot reports whether the message of a compile entry starts with a place in the source of the
// standard library: below the folder src of a Go installation, which has the file VERSION and the
// package runtime.
func inGoroot(message string) bool {
	at := placed.FindStringSubmatch(gotool.FirstLine(message))
	if at == nil || !filepath.IsAbs(at[1]) {
		return false
	}
	for dir := filepath.Dir(at[1]); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if filepath.Base(dir) == "src" && fileio.IsFile(filepath.Join(dir, "runtime", "proc.go")) &&
			fileio.IsFile(filepath.Join(filepath.Dir(dir), "VERSION")) {
			return true
		}
	}
	return false
}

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

// configFile is the name of the configuration file of staticcheck.
const configFile = "staticcheck.conf"

// configErrorText starts the message of staticcheck's "compile" entry for a staticcheck.conf that
// does not decode (a value of the wrong type; the TOML decoder's errors). The entry has no
// position, unlike the "config" entry of a file that does not parse.
const configErrorText = "toml: "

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
// (packages that do not load or type-check, which the hook never reports), the entries for a
// staticcheck.conf that cannot be read (never findings; see parsed), and, when every entry
// is a compile entry and one names dependencies that cannot be loaded, the cause and its line.
// notLoaded is the log reason when the compile entries leave no package known to be checked.
// failed is what the entries say about the packages that did not load.
type result struct {
	findings           []diagnostic
	compile            int
	notLoaded          string // "", reasonNoneLoaded or reasonMaybeNoneLoaded
	config             []diagnostic
	failed             failures
	importersUnchecked bool           // some of the packages asked for failed, not all
	cause              gonotice.Cause // "" when no dependency problem was found
	detail             string         // the line that names cause, or the first compile message with notLoaded
}

// runStaticcheck runs argv with `-f json` and the package patterns in the module root under ctx,
// with the environment env (gotool.Env, and gowork.Off where it applies). err is ErrNoTool (the program is
// not found), errTimeout (ctx ended), gotool.ErrToolchain (the module asks for a Go that is not
// installed), errNoGo (staticcheck finds no go command), ErrToolTooOld, errCut (an output over outputCap), or errFailed (it could not start, or failed without JSON output).
func runStaticcheck(ctx context.Context, module string, env, argv, patterns []string) (result, error) {
	args := append(append(append([]string{}, argv[1:]...), "-f", "json"), patterns...)
	run, runErr := gotool.Run(ctx, toolrun.Call{Dir: module, Env: env, Name: argv[0], Args: args, MaxOut: outputCap})
	stderr := run.Stderr
	switch {
	case errors.Is(runErr, exec.ErrNotFound):
		return result{}, ErrNoTool
	case ctx.Err() != nil:
		return result{}, errTimeout
	case run.Toolchain != nil:
		return result{}, run.Toolchain
	case strings.Contains(stderr, noGoText):
		return result{}, errNoGo
	case tooOld.MatchString(stderr):
		return result{}, fmt.Errorf("%w: %s", ErrToolTooOld, gotool.FirstLine(stderr))
	case run.Cut:
		return result{}, errCut
	case runErr != nil:
		return result{}, fmt.Errorf("%w: %v", errFailed, runErr)
	}
	got, n := parse(run.Stdout)
	for _, d := range got.compile {
		if tooOld.MatchString(d.Message) || inGoroot(d.Message) {
			return result{}, fmt.Errorf("%w: %s", ErrToolTooOld, gotool.FirstLine(d.Message))
		}
	}
	if run.Code != 0 && n == 0 {
		if cause, line, ok := gonotice.ClassifyIn(module, stderr); ok { // e.g. `go tool staticcheck` whose tool module is not cached
			return result{cause: cause, detail: line}, nil
		}
		return result{}, fmt.Errorf("%w: %s: %s", errFailed, run.Status, gotool.FirstLine(stderr))
	}
	res := result{findings: got.findings, compile: len(got.compile), config: got.config}
	if n > 0 && n == res.compile {
		for _, d := range got.compile {
			if cause, line, ok := gonotice.ClassifyIn(module, d.Message); ok {
				res.cause, res.detail = cause, line
				return res, nil
			}
		}
	}
	res.failed = failedPatterns(module, patterns, got.compile)
	failed := len(res.failed.broken) + len(res.failed.excluded)
	if n == res.compile {
		if res.notLoaded = notLoaded(len(patterns), failed, res.failed.unclear); res.notLoaded != "" {
			res.detail = gotool.FirstLine(got.compile[0].Message)
		}
	}
	res.importersUnchecked = res.notLoaded == "" && failed > 0 && failed < len(patterns)
	return res, nil
}

// notLoaded is the log reason of a run that printed only the compile entries, for the number of
// packages asked for and what failedPatterns read from the entries: reasonNoneLoaded when they name
// every package, reasonMaybeNoneLoaded when one names another package or none, else "". A package
// that does not load stops each package that imports it, and staticcheck prints no entry for those,
// so an entry for a dependency leaves open which patterns it stopped. So does the entry of one
// pattern that another imports; that run still counts as checked (see result.importersUnchecked).
func notLoaded(asked, failed int, unclear bool) string {
	switch {
	case asked > 0 && failed == asked:
		return reasonNoneLoaded
	case unclear:
		return reasonMaybeNoneLoaded
	}
	return ""
}

// failures is what the compile entries of a run say: the patterns asked for whose package an entry
// names, broken when it does not load and excluded when build constraints leave it no Go file
// (each once, in the order of the entries), and unclear when an entry names another package or
// none. Which packages such a one stopped the output does not say.
type failures struct {
	broken, excluded []string
	unclear          bool
}

// excludedText starts the message of the entry for a folder whose Go files build constraints all
// exclude (go/build's NoGoError); the folder follows. The entry has no position.
const excludedText = "build constraints exclude all Go files in "

// failedPatterns reads the compile entries of a run for patterns. Entries of test files do not
// count.
func failedPatterns(module string, patterns []string, compile []diagnostic) failures {
	own := gonotice.ModulePath(module)
	var f failures
	add := func(list []string, pattern string) []string {
		if slices.Contains(list, pattern) {
			return list
		}
		return append(list, pattern)
	}
	for _, d := range compile {
		if dir, ok := strings.CutPrefix(gotool.FirstLine(d.Message), excludedText); ok {
			if p := patternOf(module, gotool.InModule(module, dir)); slices.Contains(patterns, p) {
				f.excluded = add(f.excluded, p)
			} else {
				f.unclear = true
			}
			continue
		}
		pattern, testOnly := failedPattern(module, own, d)
		switch {
		case testOnly:
		case slices.Contains(patterns, pattern):
			f.broken = add(f.broken, pattern)
		default:
			f.unclear = true
		}
	}
	return f
}

// patternOf is the package pattern of the folder dir in the module at root.
func patternOf(root, dir string) string {
	return module{root: root, dirs: []string{dir}}.patterns()[0]
}

// packageHeader is the first line of a compile entry without a position: "# <import path>", and
// for the variant that is built with the test files of a package " [<import path>.test]".
var packageHeader = regexp.MustCompile(`^# (\S+)( \[\S+\])?$`)

// failedPattern is the pattern (as module.patterns writes it) of the package that the compile entry
// d names, in the module at root with the path own; "" when d names no package of it. testOnly
// reports an entry for a test file or a test variant: the package itself is checked without them.
func failedPattern(root, own string, d diagnostic) (pattern string, testOnly bool) {
	if d.Location.File != "" {
		file := gotool.InModule(root, filepath.FromSlash(d.Location.File))
		if strings.HasSuffix(file, "_test.go") {
			return "", true
		}
		return patternOf(root, filepath.Dir(file)), false
	}
	header := packageHeader.FindStringSubmatch(gotool.FirstLine(d.Message))
	switch {
	case header == nil:
		return "", false
	case header[2] != "":
		return "", true
	case header[1] == own:
		return ".", false
	}
	if rel, ok := strings.CutPrefix(header[1], own+"/"); ok {
		return "./" + rel, false
	}
	return "", false
}

// parsed is the JSON lines of one run, the compile entries and those for a staticcheck.conf that
// cannot be read apart. A config entry names the file it could not parse, and staticcheck checks
// nothing below that file's folder, nor the packages that import a package there; the entry for a
// file that does not decode names no file.
type parsed struct {
	findings, compile, config []diagnostic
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
		case d.Code == "config" && filepath.Base(d.Location.File) == configFile,
			d.Code == "compile" && strings.HasPrefix(d.Message, configErrorText):
			p.config = append(p.config, d)
		case d.Code == "compile", d.Code == "config": // staticcheck says "config" for every parse error
			p.compile = append(p.compile, d)
		case d.Location.File != "" && d.Location.Line > 0:
			p.findings = append(p.findings, d)
		}
	}
	return p, n
}
