package cargoproj

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// rustFiles is the pathspec of the .rs files at any depth.
const rustFiles = ":(glob)**/*.rs"

// Lines is the changed lines of a file: what changes.LinesSinceHead and changes.ChangedLines
// return.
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

// ChangedFiles is the Git root of dir and the .rs files changed against HEAD below it as absolute
// paths, sorted: staged, unstaged and untracked-not-ignored, regular files and those that are gone
// (Gone), none in a build folder (InBuildFolder). Without a HEAD commit every tracked file counts. top is "" when dir
// is in no Git worktree. When ctx ends first, the error wraps ctx.Err().
func ChangedFiles(ctx context.Context, dir string) (top string, files []string, err error) {
	return changedFiles(ctx, dir, rustFiles)
}

// ChangedNamed is ChangedFiles for the files with one of the names in any folder.
func ChangedNamed(ctx context.Context, dir string, names ...string) (top string, files []string, err error) {
	specs := make([]string, len(names))
	for i, name := range names {
		specs[i] = ":(glob)**/" + name
	}
	return changedFiles(ctx, dir, specs...)
}

func changedFiles(ctx context.Context, dir string, specs ...string) (top string, files []string, err error) {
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
		if abs := filepath.Join(top, filepath.FromSlash(rel)); (fileio.IsFile(abs) || Gone(abs)) && !InBuildFolder(abs, top) {
			files = append(files, abs)
		}
	}
	slices.Sort(files)
	return top, slices.Compact(files), nil
}

// TrackedNamed is the files with the name in any folder of top that Git tracks, as absolute paths.
func TrackedNamed(ctx context.Context, top, name string) ([]string, error) {
	names, err := gitNames(ctx, top, "ls-files", "-z", "--cached", "--", ":(glob)**/"+name)
	for i, rel := range names {
		names[i] = filepath.Join(top, filepath.FromSlash(rel))
	}
	return names, err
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
	out, errOut, code, err := gitOutput(ctx, top, slices.Concat([]string{"diff", "--numstat", "-z", "--no-renames", "HEAD", "--"}, specs)...)
	if err != nil {
		return nil, err
	}
	if code == 0 {
		return gitrun.NumstatPaths(out), nil
	}
	// A diff that failed is the normal answer only without a commit: rev-parse then exits with 1.
	_, _, head, err := gitOutput(ctx, top, "rev-parse", "-q", "--verify", "HEAD")
	if err != nil {
		return nil, err
	}
	if head != 1 {
		return nil, gitFailed("diff", code, errOut)
	}
	return gitNames(ctx, top, slices.Concat([]string{"ls-files", "-z", "--cached", "--"}, specs)...)
}

// gitNames is the NUL-terminated names that one git call in top prints.
func gitNames(ctx context.Context, top string, args ...string) ([]string, error) {
	out, errOut, code, err := gitOutput(ctx, top, args...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, gitFailed(args[0], code, errOut)
	}
	var names []string
	for _, name := range bytes.Split(out, []byte{0}) {
		if len(name) > 0 {
			names = append(names, string(name))
		}
	}
	return names, nil
}

// gitOutput runs one git call in top under ctx. A non-zero exit is no error.
func gitOutput(ctx context.Context, top string, args ...string) (out, errOut []byte, code int, err error) {
	out, errOut, code, err = gitrun.Run(ctx, top, args, 0, false)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, errOut, code, nil
}

// gitFailed is the error of a git call that exited with code, with the first line it printed.
func gitFailed(command string, code int, errOut []byte) error {
	line, _, _ := bytes.Cut(errOut, []byte{'\n'})
	return fmt.Errorf("git %s: exit %d: %s", command, code, line)
}
