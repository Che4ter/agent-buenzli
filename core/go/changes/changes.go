// Package changes finds the changed lines of an edited file: the one diff-hunk intersection every
// stack hook uses (spec I14; Credo now, PHPCS and clippy JSON later).
//
// A result is a set of 1-based line numbers and a flag "all" for "every line" (the whole file).
// A new text that is no longer in the file, an untracked file, a repository without a HEAD commit and a
// folder in no repository give "all". A git call that runs past its timeout returns ErrTimeout and one
// that fails ErrGit, so the caller skips the file and says so (fail open) instead of reading "no
// changes" or "every line".
package changes

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// LookupError says the changed lines could not be looked up, or the file could not be read.
// Detail is the hook log's "detail" value: a git timeout, a failed git, or the kind of a read error.
type LookupError struct {
	Detail string
	kind   errkind.Kind // set with Detail where the error is built
}

func (e *LookupError) Error() string { return e.Detail }

// Kind is the error kind of the failure (errkind.IO when none was set).
func (e *LookupError) Kind() errkind.Kind {
	if e.kind == "" {
		return errkind.IO
	}
	return e.kind
}

// ErrTimeout is the lookup error of a git call that ran past the timeout (compare with errors.Is).
var ErrTimeout error = &LookupError{Detail: gitTimedOut, kind: errkind.Timeout}

const gitTimedOut = "git timed out"

// ErrGit is the lookup error of a git call that failed in a repository, or could not start there
// (compare with errors.Is); the text of an error that wraps it names git's own message.
var ErrGit error = &LookupError{Detail: "git failed", kind: errkind.Other}

// gitFailed is ErrGit with what git wrote to stderr, or with err when git did not run.
func gitFailed(stderr []byte, err error) error {
	why, _, _ := strings.Cut(strings.TrimSpace(string(stderr)), "\n")
	if err != nil {
		why = err.Error()
	}
	if why == "" {
		return ErrGit
	}
	return fmt.Errorf("%w: %s", ErrGit, why)
}

var hunk = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// LinesFromNewTexts returns the lines of text covered by every occurrence of each non-empty new text;
// all is true when one is missing (the file was reformatted after the edit: every line counts).
func LinesFromNewTexts(text string, newTexts []string) (lines map[int]bool, all bool) {
	lines = map[int]bool{}
	for _, nt := range newTexts {
		if nt == "" {
			continue
		}
		extra := strings.Count(nt, "\n")
		offset := 0
		found := false
		// linear in the file: the line number runs on from the previous occurrence, and a
		// line already marked for this text is not marked again (occurrences only move forward)
		counted, line, marked := 0, 1, 0
		for {
			i := strings.Index(text[offset:], nt)
			if i < 0 {
				break
			}
			found = true
			start := offset + i
			line += strings.Count(text[counted:start], "\n")
			counted = start
			for n := max(line, marked+1); n <= line+extra; n++ {
				lines[n] = true
			}
			marked = max(marked, line+extra)
			// the search resumes one character after the previous hit, not one byte
			_, width := utf8.DecodeRuneInString(text[start:])
			offset = start + width
		}
		if !found {
			return nil, true
		}
	}
	return lines, false
}

// relativeTo is path relative to root as written to git (a path outside root stays as given).
func relativeTo(root, path string) string {
	root = strings.TrimRight(filepath.Clean(root), string(filepath.Separator))
	cleaned := filepath.Clean(path)
	if cleaned == root {
		return "."
	}
	if root != "" && strings.HasPrefix(cleaned, root+string(filepath.Separator)) {
		return cleaned[len(root)+1:]
	}
	return path
}

// git runs one git call under ctx, which carries the shared deadline. A call that finds no time
// left (or ctx cancelled) is not started; a deadline or a cancellation during the call is ErrTimeout.
// A ctx without a deadline has no wall-clock pre-check and no bound but ctx (LinesSinceHead always
// sets one).
func git(ctx context.Context, root string, args []string) (out, stderr []byte, code int, err error) {
	if ctx.Err() != nil {
		return nil, nil, 0, ErrTimeout
	}
	var remaining time.Duration // 0: gitrun.Run adds no bound of its own
	if deadline, ok := ctx.Deadline(); ok {
		remaining = time.Until(deadline) // TIME-01: a git timeout is a wall-clock deadline, not session time
		if remaining <= 0 {
			return nil, nil, 0, ErrTimeout
		}
	}
	out, stderr, code, err = gitrun.Run(ctx, root, args, remaining, true)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return nil, nil, 0, ErrTimeout
	}
	return out, stderr, code, err
}

// A Lookup finds the changed lines of files. It asks once per repository which files moved, so one
// Lookup serves all files of a hook run, and no longer: it does not see a later move, unless Forget comes
// between. The zero value is ready to use; it is not safe for concurrent use.
type Lookup struct {
	moved map[since]map[string]string // the new path and the object of what it was
	other map[string][]string         // by repository: the commits whose lines come in (incoming)
	spent time.Duration               // the time that finding moved took
	limit time.Duration               // of spent; 0 = movedBudget
}

// since is a commit of a repository that its files are compared with.
type since struct{ top, commit string }

// Forget makes the next lookup ask again which files moved. The time for that question stays one limit for
// all the Lookup's questions together; once it is used up, a moved file counts as new.
func (l *Lookup) Forget() { l.moved, l.other = nil, nil }

// LinesSinceHead is Lookup.LinesSinceHead for one file.
func LinesSinceHead(ctx context.Context, root, path string, timeout time.Duration) (map[int]bool, bool, error) {
	return new(Lookup).LinesSinceHead(ctx, root, path, timeout)
}

// LinesSinceHead returns the added lines of path in `git diff -U0 HEAD` (staged and unstaged edits), at
// most timeout for all git calls together. A file that moved, as far as git's rename detection tells and
// also when git does not know it yet, is compared with what it was: only the lines that differ count;
// when git cannot tell in time what moved, the file counts as new. While a merge or a cherry-pick is not
// concluded, a line that the other commit has too is not an added one. all (the whole file) for an
// untracked file that did not move, no HEAD commit or a root in no repository; ErrTimeout on a timeout or
// when ctx is cancelled; ErrGit for a git that fails or cannot run.
func (l *Lookup) LinesSinceHead(ctx context.Context, root, path string, timeout time.Duration) (map[int]bool, bool, error) {
	ctx, cancel := context.WithDeadline(ctx, time.Now().Add(timeout)) // TIME-01: wall-clock deadline of the git calls
	defer cancel()
	f := file{root: root, rel: relativeTo(root, path)}
	tracked, stderr, code, err := git(ctx, root, []string{"ls-files", "--error-unmatch", "--full-name", "-z", "--", f.rel})
	if errors.Is(err, ErrTimeout) {
		return nil, false, ErrTimeout
	}
	switch {
	case (err != nil || code > 1) && project.RepositoryAbove(root) == "":
		return nil, true, nil
	case err != nil || code > 1:
		return nil, false, gitFailed(stderr, err)
	case code == 1:
		name, ok := project.Rel(project.RepositoryAbove(root), path)
		if !ok {
			return nil, true, nil
		}
		f.name = name
	default:
		f.tracked = true
		f.name, _, _ = strings.Cut(string(tracked), "\x00")
	}
	lines, all, err := l.linesSince(ctx, "HEAD", f)
	if err != nil || all || len(lines) == 0 {
		return lines, all, err
	}
	for _, commit := range l.incoming(ctx, root) {
		theirs, all, err := l.linesSince(ctx, commit, f)
		if errors.Is(err, ErrTimeout) {
			return nil, false, ErrTimeout
		}
		if err == nil && !all {
			maps.DeleteFunc(lines, func(n int, _ bool) bool { return !theirs[n] })
		}
	}
	return lines, false, nil
}

// file is a file of the working tree: its path as written to a git that runs in root, and its name from
// the top of the repository.
type file struct {
	root, rel, name string
	tracked         bool
}

// linesSince returns the lines of f that the file it was in commit does not have; all when it was none, or
// there is no such commit.
func (l *Lookup) linesSince(ctx context.Context, commit string, f file) (lines map[int]bool, all bool, err error) {
	var diff []byte
	if f.tracked {
		out, stderr, code, err := git(ctx, f.root, linesOf(commit, f.rel))
		switch {
		case errors.Is(err, ErrTimeout):
			return nil, false, ErrTimeout
		case err != nil:
			return nil, false, gitFailed(nil, err)
		case code != 0:
			// Only without a commit is that the normal answer: rev-parse then exits with 1.
			_, _, head, err := git(ctx, f.root, []string{"rev-parse", "-q", "--verify", commit})
			switch {
			case errors.Is(err, ErrTimeout):
				return nil, false, ErrTimeout
			case err != nil || head != 1:
				return nil, false, gitFailed(stderr, err)
			}
			return nil, true, nil
		case !isNew(out):
			return addedLines(out), false, nil
		}
		diff = out
	}
	if blob := l.movedFrom(ctx, f.root, commit, f.name); blob != "" {
		out, _, code, err := git(ctx, f.root, linesOf(blob, f.rel))
		if errors.Is(err, ErrTimeout) {
			return nil, false, ErrTimeout
		}
		if err == nil && code == 0 {
			return addedLines(out), false, nil
		}
	}
	return addedLines(diff), !f.tracked, nil
}

// incoming is the commits that a merge or a cherry-pick in the repository of root brings, until it is
// concluded; nil when git does not say.
func (l *Lookup) incoming(ctx context.Context, root string) []string {
	top := project.RepositoryAbove(root)
	if commits, asked := l.other[top]; asked {
		return commits
	}
	var commits []string
	for _, ref := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD"} {
		// One commit, or for a merge of several the first; the file of the others is not read.
		if out, _, code, err := git(ctx, root, []string{"rev-parse", "-q", "--verify", ref}); err == nil && code == 0 {
			commits = append(commits, strings.TrimSpace(string(out)))
		}
	}
	if l.other == nil {
		l.other = map[string][]string{}
	}
	l.other[top] = commits
	return commits
}

// linesOf is the git call for the hunks of rel since old. --text: an attribute that keeps the diff of
// a file from people (-diff) does not keep its lines from the hooks.
func linesOf(old, rel string) []string {
	return []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--text", "-U0", "--inter-hunk-context=0", old, "--", rel}
}

// isNew reports whether the diff of one file says that the commit does not have it.
func isNew(diff []byte) bool {
	header, _, _ := bytes.Cut(diff, []byte("\n@@ "))
	return bytes.Contains(header, []byte("\nnew file mode "))
}

// movedBudget is the time that a Lookup has to find out what moved, over all repositories (unit:
// time.Duration; policy). Git answered in 0.02 s for 300 moved files, and in 4.5 s for 900
// files of 30 KB that replaced 900 others (measured 2026-12-27).
const movedBudget = 2 * time.Second

// movedFrom is the object name of the file of commit that became the file name (a path from the top of
// the repository of root), "" when git finds none, fails or has no time left.
func (l *Lookup) movedFrom(ctx context.Context, root, commit, name string) string {
	key := since{project.RepositoryAbove(root), commit}
	moved, asked := l.moved[key]
	if !asked {
		start := time.Now() // TIME-01: wall-clock time of the git calls
		moved = renames(ctx, key, cmp.Or(l.limit, movedBudget)-l.spent)
		l.spent += time.Since(start) // TIME-01: same
		if l.moved == nil {
			l.moved = map[since]map[string]string{}
		}
		l.moved[key] = moved
	}
	return moved[name]
}

// renames is the object names of the files that moved since the commit, by their new path from the top of
// the repository; empty when git fails or takes longer than timeout. Git compares only files it knows, so
// where some are gone, the untracked ones are made known to a copy of the index.
func renames(ctx context.Context, from since, timeout time.Duration) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := []string{"diff", "--raw", "-z", "--no-abbrev", "--no-relative", "-M", "--diff-filter=RD", from.commit}
	out, _, code, err := git(ctx, from.top, args)
	if err != nil || code != 0 {
		return nil
	}
	moved, gone := movedAndGone(out)
	if len(gone) == 0 {
		return moved
	}
	untracked, err := gitNames(ctx, from.top, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return moved
	}
	untracked = slices.DeleteFunc(untracked, func(name string) bool { // a name with a slash at its end is a repository
		return strings.HasSuffix(name, "/") || !slices.ContainsFunc(gone, func(g string) bool { return path.Ext(g) == path.Ext(name) })
	})
	if len(untracked) == 0 {
		return moved
	}
	if out, err = withUntracked(ctx, from.top, untracked, args); err != nil {
		return moved
	}
	moved, _ = movedAndGone(out)
	return moved
}

// maxIndexBytes caps the index that withUntracked copies (rule INPUT-03; at about 100 bytes a file room
// for 600,000 files).
const maxIndexBytes = 64 * 1024 * 1024

// withUntracked is the output of a git that only reads, in the repository top, as if `git add -N` had made
// the files known to it. The repository stays as it is.
func withUntracked(ctx context.Context, top string, files, args []string) (out []byte, err error) {
	dir, err := os.MkdirTemp("", "buenzli-index-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	index, objects, list := filepath.Join(dir, "index"), filepath.Join(dir, "objects"), filepath.Join(dir, "files")
	where, stderr, code, err := git(ctx, top, []string{"rev-parse", "--git-path", "index"})
	if err != nil || code != 0 {
		return nil, gitFailed(stderr, err)
	}
	own := strings.TrimRight(string(where), "\r\n")
	if !filepath.IsAbs(own) {
		own = filepath.Join(top, own)
	}
	data, err := fileio.Read(own, maxIndexBytes)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(os.WriteFile(index, data, 0o600), os.Mkdir(objects, 0o700), os.WriteFile(list, []byte(strings.Join(files, "\x00")), 0o600)); err != nil {
		return nil, err
	}
	add := []string{"add", "-N", "--pathspec-from-file=" + list, "--pathspec-file-nul"}
	if _, stderr, code, err = gitrun.RunIndex(ctx, top, index, objects, add); err != nil || code != 0 {
		return nil, gitFailed(stderr, err)
	}
	if out, stderr, code, err = gitrun.RunIndex(ctx, top, index, "", args); err != nil || code != 0 {
		return nil, gitFailed(stderr, err)
	}
	return out, nil
}

// movedAndGone reads the output of `git diff --raw -z -M --diff-filter=RD`: the object of each file that
// moved, by its new path, and the paths of those that are gone.
func movedAndGone(raw []byte) (moved map[string]string, gone []string) {
	moved = map[string]string{}
	// a file is ":<mode> <mode> <old object> <new object> R<score>", the old and the new path, or the same
	// with D and one path
	fields := strings.Split(string(raw), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		info := strings.Fields(fields[i])
		switch {
		case len(info) != 5:
			return moved, gone
		case info[4] == "D":
			gone = append(gone, fields[i+1])
		case i+2 < len(fields):
			moved[fields[i+2]] = info[2]
			i++
		}
	}
	return moved, gone
}

// addedLines is the lines of the new file that the hunks of diff cover.
func addedLines(diff []byte) map[int]bool {
	lines := map[int]bool{}
	for line := range bytes.Lines(diff) {
		m := hunk.FindSubmatch(line)
		if m == nil {
			continue
		}
		start, err := strconv.Atoi(string(m[1]))
		if err != nil {
			continue
		}
		count := 1
		if len(m[2]) > 0 {
			if count, err = strconv.Atoi(string(m[2])); err != nil {
				continue
			}
		}
		for n := start; n < start+count; n++ {
			lines[n] = true
		}
	}
	return lines
}

// MaxTextBytes caps the edited file readText reads (rule INPUT-03): a larger file is skipped like an
// unreadable one.
const MaxTextBytes = 16 * 1024 * 1024

// readText reads a file as strict UTF-8, every line end as "\n".
func readText(path string) (string, error) {
	data, err := fileio.Read(path, MaxTextBytes)
	if err == nil && !utf8.Valid(data) {
		err = errkind.NotUTF8(path, data)
	}
	if err != nil {
		kind := errkind.Of(err)
		return "", &LookupError{Detail: string(kind), kind: kind}
	}
	return fileio.Newlines(string(data)), nil
}

// ChangedLines returns the changed lines of one edited file: the added ones of the diff against HEAD (at
// most timeout), and of them only those of its new texts when the harness gave them (Claude
// Edit/MultiEdit): a new text repeats lines around the edit, and may stand elsewhere in the file too. The
// new texts alone count when git cannot tell. A file with new texts that cannot be read as UTF-8 returns a
// *LookupError.
func (l *Lookup) ChangedLines(ctx context.Context, root string, f model.EditedFile, timeout time.Duration) (map[int]bool, bool, error) {
	if f.ByDiff {
		return l.LinesSinceHead(ctx, root, f.Path, timeout)
	}
	text, err := readText(f.Path)
	if err != nil {
		return nil, false, err
	}
	lines, all := LinesFromNewTexts(text, f.NewTexts)
	if !all && len(lines) == 0 {
		return lines, false, nil
	}
	since, every, err := l.LinesSinceHead(ctx, root, f.Path, timeout)
	switch {
	case err != nil || every:
		return lines, all, nil
	case all:
		return since, false, nil
	}
	maps.DeleteFunc(lines, func(n int, _ bool) bool { return !since[n] })
	return lines, false, nil
}
