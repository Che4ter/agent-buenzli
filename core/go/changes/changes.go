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
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// LookupError says the changed lines could not be looked up, or the file could not be read.
// Detail is the hook log's "detail" value: a git timeout, a failed git, or the name of a read error. The names
// (IsADirectoryError, UnicodeDecodeError, FileNotFoundError, ...) are kept byte-identical with
// 0.4.0 output; tests pin them, so they never take Go names. Kind is the Go side of the same failure.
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
	moved map[string]map[string]string // by repository: the new path and the object of what it was
	spent time.Duration                // the time that finding it took
	limit time.Duration                // of spent; 0 = movedBudget
}

// Forget makes the next lookup ask again which files moved. The time for that question stays one limit for
// all the Lookup's questions together; once it is used up, a moved file counts as new.
func (l *Lookup) Forget() { l.moved = nil }

// LinesSinceHead is Lookup.LinesSinceHead for one file.
func LinesSinceHead(ctx context.Context, root, path string, timeout time.Duration) (map[int]bool, bool, error) {
	return new(Lookup).LinesSinceHead(ctx, root, path, timeout)
}

// LinesSinceHead returns the added lines of path in `git diff -U0 HEAD` (staged and unstaged edits), at
// most timeout for all git calls together. A file that moved, as far as git's rename detection tells, is
// compared with what it was: only the lines that differ count; when git cannot tell in time what moved,
// each of its lines is an added one. all (the whole file) for an untracked file, no HEAD commit or a root in no
// repository; ErrTimeout on a timeout or when ctx is cancelled; ErrGit for a git that fails or cannot run.
func (l *Lookup) LinesSinceHead(ctx context.Context, root, path string, timeout time.Duration) (map[int]bool, bool, error) {
	ctx, cancel := context.WithDeadline(ctx, time.Now().Add(timeout)) // TIME-01: wall-clock deadline of the git calls
	defer cancel()
	rel := relativeTo(root, path)
	tracked, stderr, code, err := git(ctx, root, []string{"ls-files", "--error-unmatch", "--full-name", "-z", "--", rel})
	if errors.Is(err, ErrTimeout) {
		return nil, false, ErrTimeout
	}
	switch {
	case (err != nil || code > 1) && project.RepositoryAbove(root) == "":
		return nil, true, nil
	case err != nil || code > 1:
		return nil, false, gitFailed(stderr, err)
	case code == 1: // git does not know the file
		return nil, true, nil
	}
	diff, stderr, code, err := git(ctx, root, linesOf("HEAD", rel))
	if errors.Is(err, ErrTimeout) {
		return nil, false, ErrTimeout
	}
	if err != nil {
		return nil, false, gitFailed(nil, err)
	}
	if code != 0 {
		// Only without a commit is that the normal answer: rev-parse then exits with 1.
		_, _, head, err := git(ctx, root, []string{"rev-parse", "-q", "--verify", "HEAD"})
		switch {
		case errors.Is(err, ErrTimeout):
			return nil, false, ErrTimeout
		case err != nil || head != 1:
			return nil, false, gitFailed(stderr, err)
		}
		return nil, true, nil
	}
	if isNew(diff) {
		name, _, _ := strings.Cut(string(tracked), "\x00")
		if blob := l.movedFrom(ctx, root, name); blob != "" {
			since, _, code, err := git(ctx, root, linesOf(blob, rel))
			if errors.Is(err, ErrTimeout) {
				return nil, false, ErrTimeout
			}
			if err == nil && code == 0 {
				diff = since
			}
		}
	}
	return addedLines(diff), false, nil
}

// linesOf is the git call for the hunks of rel since old. --text: an attribute that keeps the diff of
// a file from people (-diff) does not keep its lines from the hooks.
func linesOf(old, rel string) []string {
	return []string{"diff", "--no-color", "--no-ext-diff", "--text", "-U0", old, "--", rel}
}

// isNew reports whether the diff of one file says that HEAD does not have it.
func isNew(diff []byte) bool {
	header, _, _ := bytes.Cut(diff, []byte("\n@@ "))
	return bytes.Contains(header, []byte("\nnew file mode "))
}

// movedBudget is the time that a Lookup has to find out what moved, over all repositories (unit:
// time.Duration; policy). Git answered in 0.02 s for 300 moved files, and in 4.5 s for 900
// files of 30 KB that replaced 900 others (measured 2026-12-27).
const movedBudget = 2 * time.Second

// movedFrom is the object name of the HEAD file that became the file name (a path from the top of the
// repository of root), "" when git finds none, fails or has no time left.
func (l *Lookup) movedFrom(ctx context.Context, root, name string) string {
	top := project.RepositoryAbove(root)
	moved, asked := l.moved[top]
	if !asked {
		start := time.Now() // TIME-01: wall-clock time of a git call
		moved = renames(ctx, root, cmp.Or(l.limit, movedBudget)-l.spent)
		l.spent += time.Since(start) // TIME-01: same
		if l.moved == nil {
			l.moved = map[string]map[string]string{}
		}
		l.moved[top] = moved
	}
	return moved[name]
}

// renames is the object names of the HEAD files that moved, by their new path from the top of the
// repository of root; empty when git fails or takes longer than timeout.
func renames(ctx context.Context, root string, timeout time.Duration) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, _, code, err := git(ctx, root, []string{"diff", "--raw", "-z", "--no-abbrev", "--no-relative", "-M", "--diff-filter=R", "HEAD"})
	if err != nil || code != 0 {
		return nil
	}
	moved := map[string]string{}
	// each file is ":<mode> <mode> <old object> <new object> R<score>", the old and the new path
	fields := strings.Split(string(out), "\x00")
	for i := 0; i+2 < len(fields); i += 3 {
		if info := strings.Fields(fields[i]); len(info) == 5 {
			moved[fields[i+2]] = info[2]
		}
	}
	return moved
}

// addedLines is the lines of the new file that the hunks of diff cover.
func addedLines(diff []byte) map[int]bool {
	lines := map[int]bool{}
	for _, line := range pycompat.SplitLinesBytes(diff) {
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

// readText reads a file as strict UTF-8 with universal newlines ("\r\n" and "\r" become "\n";
// kept byte-identical with 0.4.0 output, tests pin it).
func readText(path string) (string, error) {
	data, err := fileio.Read(path, MaxTextBytes)
	var big *fileio.TooLargeError
	switch {
	case errors.As(err, &big):
		return "", &LookupError{Detail: "FileTooLarge", kind: errkind.TooLarge}
	case errors.Is(err, fileio.ErrNotRegular):
		if st, serr := os.Stat(path); serr == nil && st.IsDir() {
			return "", &LookupError{Detail: "IsADirectoryError", kind: errkind.NotRegular}
		}
		return "", &LookupError{Detail: "NotARegularFile", kind: errkind.NotRegular}
	}
	if err != nil {
		// a folder never gets here: fileio.Read reports it as ErrNotRegular on every OS (above)
		name, kind := pythonErrorName(err, path)
		return "", &LookupError{Detail: name, kind: kind}
	}
	if !utf8.Valid(data) {
		return "", &LookupError{Detail: "UnicodeDecodeError", kind: errkind.Decode}
	}
	return pycompat.UniversalNewlines(string(data)), nil
}

// pythonErrorName is the Python exception name the hook log carries for a read error (kept
// byte-identical with 0.4.0 output; tests pin it), and its kind.
func pythonErrorName(err error, path string) (string, errkind.Kind) {
	switch {
	case fileio.IsNotExist(err, path): // a path below a file is OSError, as on Linux (ENOTDIR)
		return "FileNotFoundError", errkind.NotFound
	case errors.Is(err, fs.ErrPermission):
		return "PermissionError", errkind.Permission
	}
	return "OSError", errkind.IO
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
