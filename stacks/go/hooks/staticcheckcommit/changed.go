package staticcheckcommit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/golayout"
)

// errGit is a git call that failed or timed out while listing the changed files.
var errGit = errors.New("git")

// changedGoFiles is the Git root of dir and the .go files changed against HEAD below it as
// absolute paths, sorted: staged, unstaged and untracked-not-ignored, existing regular files only,
// none below a testdata or vendor folder. Without a HEAD commit every tracked file counts. top is
// "" when dir is in no Git worktree.
func changedGoFiles(ctx context.Context, dir string) (top string, files []string, err error) {
	top = project.GitRoot(ctx, dir, 0)
	if top == "" {
		return "", nil, nil
	}
	diff, code, err := gitLines(ctx, top, "diff", "--name-only", "-z", "--no-renames", "HEAD", "--")
	if err != nil {
		return top, nil, err
	}
	if code != 0 { // no HEAD commit yet: everything tracked is new
		if diff, _, err = gitLines(ctx, top, "ls-files", "-z", "--cached"); err != nil {
			return top, nil, err
		}
	}
	untracked, _, err := gitLines(ctx, top, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return top, nil, err
	}
	for _, rel := range append(diff, untracked...) {
		abs := filepath.Join(top, filepath.FromSlash(rel))
		if filepath.Ext(rel) != ".go" || vendored(rel) || slices.Contains(files, abs) || !fileio.IsFile(abs) {
			continue
		}
		files = append(files, abs)
	}
	slices.Sort(files)
	return top, files, nil
}

// gitLines runs one git call in top under ctx and splits its NUL-separated output.
func gitLines(ctx context.Context, top string, args ...string) (lines []string, code int, err error) {
	out, errOut, code, err := project.RunGit(ctx, top, args, 0, false)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %s: %w", errGit, args[0], err)
	}
	if code != 0 && args[0] != "diff" {
		return nil, code, fmt.Errorf("%w: %s exit %d: %s", errGit, args[0], code, firstLine(string(errOut)))
	}
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) > 0 {
			lines = append(lines, string(p))
		}
	}
	return lines, code, nil
}

// vendored reports whether the slash path rel lies below a testdata or vendor folder (the go
// command leaves both out of ./... patterns).
func vendored(rel string) bool {
	parts := strings.Split(rel, "/")
	return slices.ContainsFunc(parts[:len(parts)-1], func(p string) bool { return p == "testdata" || p == "vendor" })
}

// module is the changed Go files of one module and the package folders that hold them.
type module struct {
	root  string   // the module root (the folder of go.mod)
	files []string // absolute paths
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

// byModule groups files by the nearest go.mod at or above each file's folder, up to top, in the
// order of the files; orphans are the files with no module.
func byModule(files []string, top string) (mods []module, orphans []string) {
	for _, f := range files {
		root, err := golayout.NearestModule(filepath.Dir(f), top)
		if err != nil || root == "" {
			orphans = append(orphans, f)
			continue
		}
		i := slices.IndexFunc(mods, func(m module) bool { return m.root == root })
		if i < 0 {
			mods = append(mods, module{root: root})
			i = len(mods) - 1
		}
		mods[i].files = append(mods[i].files, f)
		if d := filepath.Dir(f); !slices.Contains(mods[i].dirs, d) {
			mods[i].dirs = append(mods[i].dirs, d)
		}
	}
	return mods, orphans
}
