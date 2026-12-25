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
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/golayout"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
)

// errGit is a git call that failed or timed out while listing the changed files.
var errGit = errors.New("git")

// goFiles is the pathspec of every .go file. The magic holds under GIT_GLOB_PATHSPECS, and
// gitOutput's --no-literal-pathspecs under GIT_LITERAL_PATHSPECS (git(1), gitglossary "pathspec");
// git then runs no filter on other files.
const goFiles = ":(glob)**/*.go"

// changedGoFiles is the Git root of dir and the .go files changed against HEAD below it as
// absolute paths, sorted: staged, unstaged and untracked-not-ignored, existing regular files only,
// none below a testdata or vendor folder. Without a HEAD commit every tracked file counts. top is
// "" when dir is in no Git worktree.
func changedGoFiles(ctx context.Context, dir string) (top string, files []string, err error) {
	top = project.GitRoot(ctx, dir, 0)
	if top == "" {
		return "", nil, nil
	}
	// --numstat, not --name-only: see gitrun.ReadOnly
	out, _, err := gitOutput(ctx, top, "diff", "--numstat", "-z", "--no-renames", "HEAD", "--", goFiles)
	diff := gitrun.NumstatPaths(out)
	if err != nil {
		// Only a repository without a commit yet makes every tracked file new. rev-parse says that
		// with exit 1 (https://git-scm.com/docs/git-rev-parse, --verify and -q).
		if _, code, _ := gitOutput(ctx, top, "rev-parse", "-q", "--verify", "HEAD"); code != 1 {
			return top, nil, err
		}
		if diff, err = gitLines(ctx, top, "ls-files", "-z", "--cached", "--", goFiles); err != nil {
			return top, nil, err
		}
	}
	untracked, err := gitLines(ctx, top, "ls-files", "-z", "--others", "--exclude-standard", "--", goFiles)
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

// gitLines is gitOutput split into its NUL-terminated names.
func gitLines(ctx context.Context, top string, args ...string) (lines []string, err error) {
	out, _, err := gitOutput(ctx, top, args...)
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) > 0 {
			lines = append(lines, string(p))
		}
	}
	return lines, err
}

// gitOutput runs one git call in top under ctx, its pathspecs not literal. A non-zero exit is an
// error that holds the first line of stderr; code is then the exit code.
func gitOutput(ctx context.Context, top string, args ...string) (out []byte, code int, err error) {
	out, errOut, code, err := gitrun.Run(ctx, top, append([]string{"--no-literal-pathspecs"}, args...), 0, false)
	if err != nil {
		return nil, code, fmt.Errorf("%w: %s: %w", errGit, args[0], err)
	}
	if code != 0 {
		return nil, code, fmt.Errorf("%w: %s exit %d: %s", errGit, args[0], code, gotool.FirstLine(string(errOut)))
	}
	return out, 0, nil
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
