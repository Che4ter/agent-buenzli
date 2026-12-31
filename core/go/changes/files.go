package changes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// Lines is the changed lines of a file, as LinesSinceHead and ChangedLines return them.
type Lines struct {
	Set map[int]bool // 1-based line numbers
	All bool         // every line counts
}

// Touches reports whether a line from first to last, both included, is changed.
func (l Lines) Touches(first, last int) bool {
	if l.All {
		return true
	}
	// Over the set, not the range: a range comes from a tool's output and has no bound.
	for n, changed := range l.Set {
		if changed && n >= first && n <= last {
			return true
		}
	}
	return false
}

// Files is the Git root of dir and the files below it that one of the pathspecs selects and that
// differ from HEAD, as absolute paths, sorted, each once: staged, unstaged and
// untracked-not-ignored, regular files and those that are gone (Gone). Without a HEAD commit every
// tracked file counts. Git runs no filter on a file that no pathspec selects. top is "" when dir is
// in no Git worktree. When ctx ends first, the error wraps ctx.Err().
func Files(ctx context.Context, dir string, specs ...string) (top string, files []string, err error) {
	if top, err = project.WorktreeRoot(ctx, dir); top == "" {
		return "", nil, err
	}
	diff, err := againstHead(ctx, top, specs)
	if err != nil {
		return top, nil, err
	}
	untracked, err := gitNames(ctx, top, slices.Concat([]string{"ls-files", "-z", "--others", "--exclude-standard", "--"}, specs)...)
	if err != nil {
		return top, nil, err
	}
	for _, rel := range slices.Concat(diff, untracked) {
		if abs := filepath.Join(top, filepath.FromSlash(rel)); fileio.IsFile(abs) || Gone(abs) {
			files = append(files, abs)
		}
	}
	slices.Sort(files)
	return top, slices.Compact(files), nil
}

// Tracked is the files of the worktree top that the pathspec selects and Git tracks, as absolute
// paths.
func Tracked(ctx context.Context, top, spec string) ([]string, error) {
	names, err := gitNames(ctx, top, "ls-files", "-z", "--cached", "--", spec)
	for i, rel := range names {
		names[i] = filepath.Join(top, filepath.FromSlash(rel))
	}
	return names, err
}

// TrackedNamed is the files called name that Git tracks in the worktree top and the working tree has,
// as absolute paths in Git's order; one below a folder called as one of without is left out.
func TrackedNamed(ctx context.Context, top, name string, without ...string) ([]string, error) {
	names, err := gitNames(ctx, top, "ls-files", "-z", "--cached", "--", "*"+name)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, rel := range names {
		dir, base := path.Split(rel)
		left := slices.ContainsFunc(strings.Split(dir, "/"), func(d string) bool { return slices.Contains(without, d) })
		if file := filepath.Join(top, filepath.FromSlash(rel)); base == name && !left && !Gone(file) {
			files = append(files, file)
		}
	}
	return files, nil
}

// Gone reports whether nothing is at path, not even a link.
func Gone(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// againstHead is the files of top that specs select and that differ from the HEAD commit; without
// one, every such file that is tracked.
func againstHead(ctx context.Context, top string, specs []string) ([]string, error) {
	// --numstat, not --name-only: see gitrun.ReadOnly
	out, errOut, code, err := filesOutput(ctx, top, slices.Concat([]string{"diff", "--numstat", "-z", "--no-renames", "HEAD", "--"}, specs)...)
	if err != nil {
		return nil, err
	}
	if code == 0 {
		return gitrun.NumstatPaths(out), nil
	}
	// A diff that failed is the normal answer only without a commit: rev-parse then exits with 1
	// (https://git-scm.com/docs/git-rev-parse, --verify and -q).
	_, _, head, err := filesOutput(ctx, top, "rev-parse", "-q", "--verify", "HEAD")
	if err != nil {
		return nil, err
	}
	if head != 1 {
		return nil, exitError("diff", code, errOut)
	}
	return gitNames(ctx, top, slices.Concat([]string{"ls-files", "-z", "--cached", "--"}, specs)...)
}

// gitNames is the NUL-terminated names that one git call in top prints.
func gitNames(ctx context.Context, top string, args ...string) ([]string, error) {
	out, errOut, code, err := filesOutput(ctx, top, args...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, exitError(args[0], code, errOut)
	}
	var names []string
	for _, name := range bytes.Split(out, []byte{0}) {
		if len(name) > 0 {
			names = append(names, string(name))
		}
	}
	return names, nil
}

// filesOutput runs one git call in top under ctx. A non-zero exit is no error.
func filesOutput(ctx context.Context, top string, args ...string) (out, errOut []byte, code int, err error) {
	out, errOut, code, err = gitrun.Run(ctx, top, args, 0, false)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, errOut, code, nil
}

// exitError is the error of a git call that exited with code, with the first line it printed.
func exitError(command string, code int, errOut []byte) error {
	line, _, _ := bytes.Cut(errOut, []byte{'\n'})
	return fmt.Errorf("git %s: exit %d: %s", command, code, line)
}
