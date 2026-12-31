package vetchanged

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
)

// This file reads what the go command says about a package that it cannot load or vet.

// sourcePosition is a position in a file of the code, anywhere in the output of the go command or vet:
// `file:line:` or `file:line:column:` (diagnosticFile knows files of other names). The frames of a crashed tool's trace have no colon after
// the line.
var sourcePosition = regexp.MustCompile(`(\.go|go\.mod|go\.work):\d+:`)

// loadMessages are the go command's messages about code that does not load or parse and name no
// position (GOROOT/src/go/build/build.go and src/cmd/go/internal/load/pkg.go of Go 1.27.5).
var loadMessages = []string{
	"errors parsing go.",
	"found packages ",
	"no Go files in ",
	"no non-test Go files in ",
	"build constraints exclude all Go files in ",
	" is not in std",
	"import cycle not allowed",
	"case-insensitive import collision",
}

// codeProblem reports whether output of the go command says that the code does not load or parse.
func codeProblem(output string) bool {
	return sourcePosition.MatchString(output) || diagnosticFile.MatchString(output) ||
		slices.ContainsFunc(loadMessages, func(m string) bool { return strings.Contains(output, m) })
}

// diagnosticFile is the file of a diagnostic of the go command or vet, at the start of its line. Vet
// puts the name of its program before it (the first group), which is vet.exe on Windows. The file is
// one of any name, as a `//line gen.y:12` gives it. One that is no .go file counts without a blank or
// a colon in its name only, so that "go: dial tcp 127.0.0.1:8080: ..." is no diagnostic.
var diagnosticFile = regexp.MustCompile(`(?m)^[ \t]*(vet(?:\.exe)?: )?(.+?\.go|(?:[A-Za-z]:)?[^\s:]+):\d+:`)

// buildHeader is the line the go command prints above what the build or the vet of a package said:
// `# example.com/m/a`, for its external tests `# example.com/m/a_test`, for a package compiled for
// the tests of another `# example.com/m/a [example.com/m/b.test]`. Vet adds one in brackets.
var buildHeader = regexp.MustCompile(`^# \[?([^\s\]]+)`)

// folderOfError is the folder of a load message that names one.
var folderOfError = regexp.MustCompile(`(?m)(?:found packages .+?\) and .+?\)|build constraints exclude all Go files|no non-test Go files) in (.+?)\r?$`)

// importCycle is the two ends of an import cycle in a load message: the package asked for and the one
// that closes the cycle. They are the same when the package asked for is part of it.
var importCycle = regexp.MustCompile(`(?ms)^package (\S+).*^\s+imports (\S+?)(?: from [^\n]*)?: import cycle not allowed`)

// stoppedByAnother reports whether output, what the go command printed for the package importPath in
// dir of the module at mod, puts the error into other packages only: one that it imports, directly
// or not. The header above a diagnostic says whose it is; the file does not, since a `//line` names
// any. Only a load message without a header goes by its file.
func stoppedByAnother(output, mod, dir, importPath string) bool {
	if m := folderOfError.FindStringSubmatch(output); m != nil {
		return gonotice.Resolve(m[1]) != gonotice.Resolve(dir)
	}
	if m := importCycle.FindStringSubmatch(output); m != nil {
		return m[1] != m[2]
	}
	header, another := "", false
	for line := range strings.Lines(output) {
		if m := buildHeader.FindStringSubmatch(line); m != nil {
			header = m[1]
			continue
		}
		m := diagnosticFile.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		// External tests are vetted, never compiled; without vet's name it is a package of that path.
		own := header == importPath || header == importPath+"_test" && m[1] != ""
		if header == "" {
			own = filepath.Dir(gotool.InModule(mod, filepath.FromSlash(m[2]))) == dir
		}
		if own {
			return false
		}
		another = true
	}
	return another
}
