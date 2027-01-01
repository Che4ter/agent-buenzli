// Package golayout walks a Go project and suggests the [code] globs for the folders the default
// Code globs do not reach. It only reads: no prompt, no `go list`, no network.
package golayout

import (
	"bytes"
	"context"
	"go/build/constraint"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/globs"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
)

// Code is the default code-layer row; stacks/go/rules/errors.md carries the same paths.
var Code = []string{"/*.go", "**/internal/**/*.go", "**/cmd/**/*.go", "**/pkg/**/*.go"}

// MaxEntries bounds the directory entries (files and folders) one walk visits.
const MaxEntries = 20000

const headBytes = 4096

// Layout is what Walk found. Folders are slash paths relative to the root ("." is the root).
type Layout struct {
	Folders   []string // package folders, sorted
	MainOnly  []string // package folders whose non-test files all declare package main and include main.go
	Truncated bool     // the walk stopped at the entry bound
	HasModule bool     // a go.mod file was visited (the root's counts even past the bound)
	files     map[string][]string
	modules   map[string]bool // folders holding a regular go.mod file (module roots)
}

// Suggestion is the globs to add and the folders left for the user to decide (trailing "/").
type Suggestion struct {
	Globs   []string
	Unclear []string
}

var skipped = map[string]bool{"testdata": true, "vendor": true, "node_modules": true}

var generated = regexp.MustCompile(`^// Code generated .* DO NOT EDIT\.$`)

type fileInfo struct {
	pkg  string
	skip bool // generated or build-ignored
}

func inspect(p string) fileInfo {
	buf, err := fileio.Head(p, headBytes)
	if err != nil {
		return fileInfo{skip: true}
	}
	var fi fileInfo
	inBlock := false
	for _, line := range bytes.Split(buf, []byte("\n")) {
		s := strings.TrimSpace(string(line))
		for s != "" {
			if inBlock {
				i := strings.Index(s, "*/")
				if i < 0 {
					break
				}
				inBlock = false
				s = strings.TrimSpace(s[i+2:])
				continue
			}
			if strings.HasPrefix(s, "/*") {
				inBlock = true
				s = s[2:]
				continue
			}
			switch {
			case s == "// +build ignore", buildIgnored(s), generated.MatchString(s):
				fi.skip = true
			case strings.HasPrefix(s, "package "):
				fields := strings.Fields(strings.TrimPrefix(s, "package "))
				if len(fields) > 0 {
					fi.pkg = fields[0]
				}
				return fi
			}
			break
		}
	}
	return fi
}

// maxBuildTags bounds the brute force of buildIgnored (2^8 assignments).
const maxBuildTags = 8

// buildIgnored reports whether a //go:build line is false for every assignment of its tags with
// "ignore" false. Anything it cannot judge (a parse error, too many tags) is not ignored: the
// file counts.
func buildIgnored(line string) bool {
	if !constraint.IsGoBuild(line) {
		return false
	}
	expr, err := constraint.Parse(line)
	if err != nil {
		return false
	}
	seen := map[string]bool{}
	var tags []string
	var collect func(constraint.Expr)
	collect = func(e constraint.Expr) {
		switch x := e.(type) {
		case *constraint.TagExpr:
			if x.Tag != "ignore" && !seen[x.Tag] {
				seen[x.Tag] = true
				tags = append(tags, x.Tag)
			}
		case *constraint.NotExpr:
			collect(x.X)
		case *constraint.AndExpr:
			collect(x.X)
			collect(x.Y)
		case *constraint.OrExpr:
			collect(x.X)
			collect(x.Y)
		}
	}
	collect(expr)
	if len(tags) > maxBuildTags {
		return false
	}
	for mask := 0; mask < 1<<len(tags); mask++ {
		on := map[string]bool{}
		for i, t := range tags {
			on[t] = mask&(1<<i) != 0
		}
		if expr.Eval(func(tag string) bool { return on[tag] }) {
			return false
		}
	}
	return true
}

// ownProject reports whether dir, a folder below the root of a walk, is a project of its own: a
// repository or worktree, or a folder with its own buenzli.toml, whose globs are its own.
func ownProject(dir string) bool {
	for _, name := range []string{".git", projconfig.Name} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

// ignoredTimeout bounds the Git call of withoutIgnored.
const ignoredTimeout = 2 * time.Second

// withoutIgnored drops the files that Git ignores and returns what is left. Without an answer, as
// outside a repository, nothing is dropped.
func (l *Layout) withoutIgnored(ctx context.Context, root string) map[string][]string {
	out, _, code, err := gitrun.Run(ctx, root, []string{"ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory"}, ignoredTimeout, true)
	if err != nil || code != 0 {
		return l.files
	}
	ignored := map[string]bool{} // files, and folders with a "/" at the end
	for name := range strings.SplitSeq(string(out), "\x00") {
		ignored[name] = true
	}
	for dir, files := range l.files {
		files = slices.DeleteFunc(files, func(file string) bool {
			for i, r := range file {
				if r == '/' && ignored[file[:i+1]] {
					return true
				}
			}
			return ignored[file]
		})
		if l.files[dir] = files; len(files) == 0 {
			delete(l.files, dir)
		}
	}
	return l.files
}

// Walk lists the package folders under root. A folder is a package folder when one of its .go
// files is not a test, not generated and not build-ignored. It never enters hidden or "_" folders,
// testdata, vendor or node_modules, nor a project of its own (ownProject), and it leaves out the files
// Git ignores. After maxEntries entries it stops with Truncated set.
func Walk(ctx context.Context, root string, maxEntries int) (Layout, error) {
	l := Layout{files: map[string][]string{}, modules: map[string]bool{}}
	// WalkDir does not enter a root that is itself a symlink, while Lstat(root/go.mod) resolves it.
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	if fi, err := os.Lstat(filepath.Join(root, "go.mod")); err == nil && fi.Mode().IsRegular() {
		l.HasModule = true
		l.modules["."] = true
	}
	count := 0
	hasMain := map[string]bool{}
	notMain := map[string]bool{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if p == root {
			return nil
		}
		count++
		if count > maxEntries {
			l.Truncated = true
			return fs.SkipAll
		}
		name := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || skipped[name] || ownProject(p) {
				return fs.SkipDir
			}
			return nil
		}
		if name == "go.mod" && d.Type().IsRegular() {
			l.HasModule = true
			if rel, err := filepath.Rel(root, filepath.Dir(p)); err == nil {
				l.modules[filepath.ToSlash(rel)] = true
			}
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		fi := inspect(p)
		if fi.skip {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		dir := path.Dir(rel)
		l.files[dir] = append(l.files[dir], rel)
		if fi.pkg == "main" {
			if name == "main.go" {
				hasMain[dir] = true
			}
		} else {
			notMain[dir] = true
		}
		return nil
	})
	if err != nil {
		return Layout{}, err
	}
	for dir := range l.withoutIgnored(ctx, root) {
		l.Folders = append(l.Folders, dir)
		if hasMain[dir] && !notMain[dir] {
			l.MainOnly = append(l.MainOnly, dir)
		}
	}
	sort.Strings(l.Folders)
	sort.Strings(l.MainOnly)
	return l, nil
}

var unclearNames = map[string]bool{"example": true, "examples": true, "tools": true, "hack": true, "scripts": true}

func isCovered(dir string, files []string, covered []string) bool {
	if len(files) == 0 {
		files = []string{path.Join(dir, "x.go")}
	}
	for _, f := range files {
		for _, g := range covered {
			if globs.Matches(g, f) {
				return true
			}
		}
	}
	return false
}

// isUnclear reports whether dir is left for the user to decide: a main-only folder or one with an
// unclear name segment. A module root (a folder holding go.mod) is never unclear.
func isUnclear(dir string, mainOnly, modules map[string]bool) bool {
	if modules[dir] {
		return false
	}
	if mainOnly[dir] {
		return true
	}
	for _, seg := range strings.Split(dir, "/") {
		if unclearNames[seg] || strings.HasPrefix(seg, "bench") {
			return true
		}
	}
	return false
}

// Suggest returns the globs that cover the package folders the covered globs miss. A top-level
// folder with an uncovered package folder collapses to <top>/**/*.go unless an uncovered folder
// under it is unclear; then each clear one gets <dir>/*.go. Unclear folders (unclear names,
// main-only folders) are only listed; a module root is never unclear. It never emits **/*.go.
func Suggest(l Layout, covered []string) Suggestion {
	mainOnly := map[string]bool{}
	for _, d := range l.MainOnly {
		mainOnly[d] = true
	}
	type item struct {
		dir     string
		unclear bool
	}
	byTop := map[string][]item{}
	for _, dir := range l.Folders {
		if isCovered(dir, l.files[dir], covered) {
			continue
		}
		top := dir
		if i := strings.IndexByte(dir, '/'); i >= 0 {
			top = dir[:i]
		}
		byTop[top] = append(byTop[top], item{dir, isUnclear(dir, mainOnly, l.modules)})
	}
	var s Suggestion
	for top, items := range byTop {
		anyUnclear := false
		for _, it := range items {
			anyUnclear = anyUnclear || it.unclear
		}
		for _, it := range items {
			switch {
			case it.unclear:
				s.Unclear = append(s.Unclear, it.dir+"/")
			case !anyUnclear && top != ".":
				// collapsed below
			case it.dir == ".":
				s.Globs = append(s.Globs, "/*.go")
			default:
				s.Globs = append(s.Globs, it.dir+"/*.go")
			}
		}
		if !anyUnclear && top != "." {
			s.Globs = append(s.Globs, top+"/**/*.go")
		}
	}
	sort.Strings(s.Globs)
	sort.Strings(s.Unclear)
	return s
}
