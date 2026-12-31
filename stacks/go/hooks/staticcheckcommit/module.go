package staticcheckcommit

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/golayout"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
)

// moduleOf is the module root of the Go file, looking no higher than top, or why the file is not
// checked.
func moduleOf(top, file string) (root, skip string) {
	dir := filepath.Dir(file)
	// The go command leaves both folders out of ./... patterns.
	below := strings.Split(filepath.ToSlash(gotool.RelTo(top, dir)), "/")
	if slices.Contains(below, "testdata") || slices.Contains(below, "vendor") {
		return "", "below a testdata or vendor folder"
	}
	if changes.Gone(file) {
		if left, err := fileio.List(dir, ".go"); err != nil || len(left) == 0 {
			return "", "its package is gone"
		}
	}
	root, err := golayout.NearestModule(dir, top)
	if err != nil || root == "" {
		return "", "no go.mod above"
	}
	return root, ""
}

// module is the changed Go files of one module and the package folders that hold them.
type module struct {
	root  string   // the module root (the folder of go.mod)
	files []string // absolute paths, without those that are gone
	dirs  []string // the package folders, absolute, in order
}

// patterns is the package patterns of m for the go command, relative to the module root ("." or
// "./sub/pkg").
func (m module) patterns() []string {
	out := make([]string, 0, len(m.dirs))
	for _, d := range m.dirs {
		rel, err := filepath.Rel(m.root, d)
		if err != nil || rel == "." {
			out = append(out, ".")
			continue
		}
		out = append(out, "./"+filepath.ToSlash(rel))
	}
	return out
}

// split is the folders of m whose pattern is in patterns, and the others, each in their order.
func (m module) split(patterns []string) (in, rest []string) {
	for i, p := range m.patterns() {
		if slices.Contains(patterns, p) {
			in = append(in, m.dirs[i])
		} else {
			rest = append(rest, m.dirs[i])
		}
	}
	return in, rest
}

// belowConfig is the folders of m at or below the folder of a file that a config entry names, and
// the others, each in their order.
func (m module) belowConfig(config []diagnostic) (below, rest []string) {
	for _, dir := range m.dirs {
		if slices.ContainsFunc(config, func(d diagnostic) bool {
			if d.Location.File == "" {
				return false
			}
			top := gonotice.Resolve(filepath.Dir(gotool.InModule(m.root, filepath.FromSlash(d.Location.File))))
			resolved := gonotice.Resolve(dir)
			return resolved == top || gotool.RelTo(top, resolved) != resolved
		}) {
			below = append(below, dir)
		} else {
			rest = append(rest, dir)
		}
	}
	return below, rest
}

// newModule is the module of u.
func newModule(u checkrun.Unit) module {
	m := module{root: u.Root}
	for _, f := range u.Files {
		if !changes.Gone(f) {
			m.files = append(m.files, f)
		}
		if dir := filepath.Dir(f); !slices.Contains(m.dirs, dir) {
			m.dirs = append(m.dirs, dir)
		}
	}
	return m
}
