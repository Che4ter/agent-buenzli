package vetchanged

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// reason is why an edited Go file, or one tool on it, is left out; "" = it is checked.
type reason string

// The skip reasons, as the log and explain name them.
const (
	reasonVendored     reason = "under testdata or vendor"
	reasonGenerated    reason = "generated code"
	reasonBuildIgnored reason = "not in this host's build"
	reasonUnreadable   reason = "unreadable"
	reasonOutside      reason = "outside the project root"
	reasonMissing      reason = "the file does not exist"
	reasonNoModule     reason = "no go.mod above it"
)

// headBytes bounds the read of a file's header (unit: bytes): the generated-code comment comes
// before the package clause.
const headBytes = 64 << 10

// below reports whether a folder called name lies between root and the file path.
func below(root, path, name string) bool {
	rel, ok := project.Rel(root, filepath.Dir(path))
	return ok && slices.Contains(strings.Split(rel, "/"), name)
}

// skipReason is why the Go file path of the module at mod is left alone: below a testdata folder of
// top or a vendor folder of the module, or a generated file (the `// Code generated ... DO NOT EDIT.`
// comment before the package clause).
func skipReason(top, mod, path string) reason {
	if below(top, path, "testdata") || below(mod, path, "vendor") {
		return reasonVendored
	}
	head, err := fileio.Head(path, headBytes)
	if err != nil {
		return reasonUnreadable
	}
	f, err := parser.ParseFile(token.NewFileSet(), path, head, parser.PackageClauseOnly|parser.ParseComments)
	if err == nil && ast.IsGenerated(f) {
		return reasonGenerated
	}
	return ""
}

// finding is one gofmt or vet finding: file (as vet printed it, later the absolute path), line
// (0 for "not gofmt-formatted": the whole file) and message.
type finding struct {
	file    string
	line    int
	message string
	check   string // the analyzer of go vet that found it, "" for another finding
	dir     string // the package folder that go vet was asked about, "" for a finding of gofmt
}

// vetRun is one run of `go vet -json`: its stdout, its stderr and its exit code.
type vetRun struct {
	stdout, stderr string
	code           int
}

// withoutJSON is the output text of a go vet -json run without the lines of its JSON: they hold the
// positions of findings, which are no compile errors.
func withoutJSON(text string) string {
	lines := slices.DeleteFunc(strings.Split(text, "\n"), func(line string) bool {
		line = strings.TrimSpace(line)
		return line != "" && strings.ContainsRune("{}[]\"", rune(line[0]))
	})
	return strings.Join(lines, "\n")
}

// posnLine is the position of a vet diagnostic: `<file>:<line>:<col>` (the column optional).
var posnLine = regexp.MustCompile(`^(.+?):(\d+)(?::\d+)?$`)

// vetDiagnostic is one finding of an analyzer in go vet's JSON output.
type vetDiagnostic struct {
	Posn    string `json:"posn"`
	Message string `json:"message"`
}

// parseVet reads a `go vet -json` run. notCompiling reports that vet did not analyse the package:
// go vet -json exits 0 whenever it did (its findings are the JSON) and non-zero only when the go
// command could not load or build it: a load error (a missing module, a package not in std, an
// import cycle), a dependency that does not build, or the package's own type error (`vet: ...`).
// Then there are no findings, so code that does not compile yet adds no noise. The JSON is read
// from stdout, or from stderr when stdout is empty (older toolchains), with the `# package`
// header lines skipped. Findings are sorted by file, line and message; paths are as vet printed
// them. failed is the analyzers that ended with an error, by name; go vet goes on without them. err is
// JSON that cannot be decoded.
func parseVet(r vetRun) (findings []finding, failed map[string]string, notCompiling bool, err error) {
	if r.code != 0 {
		return nil, nil, true, nil
	}
	text := r.stdout
	if strings.TrimSpace(text) == "" {
		text = r.stderr
	}
	var body strings.Builder
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "# ") {
			body.WriteString(line + "\n")
		}
	}
	dec := json.NewDecoder(strings.NewReader(body.String()))
	for {
		var tree map[string]map[string]json.RawMessage // package: analyzer: diagnostics
		if err := dec.Decode(&tree); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, nil, false, fmt.Errorf("decode go vet -json: %w", err)
		}
		for _, analyzers := range tree {
			for name, raw := range analyzers {
				var diags []vetDiagnostic
				if json.Unmarshal(raw, &diags) != nil {
					// JSONTree.Add of golang.org/x/tools (internal/analysis/driverutil) writes it.
					var own struct {
						Error string `json:"error"`
					}
					if json.Unmarshal(raw, &own) != nil || own.Error == "" {
						own.Error = "output of an unknown form"
					}
					if failed == nil {
						failed = map[string]string{}
					}
					failed[name] = own.Error
					continue
				}
				for _, d := range diags {
					m := posnLine.FindStringSubmatch(d.Posn)
					if m == nil {
						continue
					}
					n, err := strconv.Atoi(m[2])
					if err != nil {
						continue
					}
					findings = append(findings, finding{file: filepath.FromSlash(strings.TrimPrefix(m[1], "./")), line: n, message: d.Message, check: name})
				}
			}
		}
	}
	slices.SortFunc(findings, func(a, b finding) int {
		return cmp.Or(cmp.Compare(a.file, b.file), cmp.Compare(a.line, b.line), cmp.Compare(a.message, b.message))
	})
	return findings, failed, false, nil
}

// lineSet is the changed lines of one file: all = every line (an untracked file, no HEAD commit).
type lineSet struct {
	lines map[int]bool
	all   bool
	late  bool // the lookup ran out of time
	git   bool // git failed
}

// empty reports whether nothing of the file changed.
func (s lineSet) empty() bool { return !s.all && len(s.lines) == 0 }

func (s lineSet) has(line int) bool { return s.all || (line == 0 && len(s.lines) > 0) || s.lines[line] }

// onChangedLines is the findings on changed lines (a whole-file finding, line 0, on a file with any
// changed line), in their order; changed gives the lines of a file.
func onChangedLines(fs []finding, changed func(file string) lineSet) []finding {
	return slices.DeleteFunc(slices.Clone(fs), func(f finding) bool { return !changed(f.file).has(f.line) })
}
