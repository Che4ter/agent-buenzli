// Package changes finds the changed lines of an edited file: the one diff-hunk intersection every
// stack hook uses (spec I14; Credo now, PHPCS and clippy JSON later).
//
// A result is a set of 1-based line numbers and a flag "all" for "every line" (the whole file; 0.4.0
// returned None). The lookups keep `credo_changed.py changed_lines` behaviour: a new text that is no
// longer in the file, an untracked file, a repository without a HEAD commit, a git that fails or is
// missing all give "all". Only a git call that runs past its timeout returns ErrTimeout, so the caller
// skips the file and logs it (fail open) instead of reading "no changes" (OQ 45).
package changes

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// LookupError says the changed lines could not be looked up in time, or the file could not be read.
// Detail is what 0.4.0 logged (a git timeout, or the name of the Python exception of a read error).
type LookupError struct{ Detail string }

func (e *LookupError) Error() string { return e.Detail }

// ErrTimeout is the lookup error of a git call that ran past the timeout (compare with errors.Is).
var ErrTimeout error = &LookupError{Detail: "git timed out"}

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
		// linear in the file (GO-5): the line number runs on from the previous occurrence, and a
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
			// str.find(new, start+1) resumes one character on, not one byte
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

// git runs one git call under the shared deadline. A call that finds no time left is not started.
func git(root string, args []string, deadline time.Time) (out []byte, code int, err error) {
	remaining := time.Until(deadline) // TIME-01: a git timeout is a wall-clock deadline, not session time
	if remaining <= 0 {
		return nil, 0, ErrTimeout
	}
	out, _, code, err = project.RunGit(context.Background(), root, args, remaining, true)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, 0, ErrTimeout
	}
	return out, code, err
}

// LinesSinceHead returns the added lines of path in `git diff -U0 HEAD` (staged and unstaged edits), at
// most timeout for both git calls together. all (the whole file) for an untracked file, no HEAD commit,
// a non-zero git exit or a git that cannot run; ErrTimeout on a timeout.
func LinesSinceHead(root, path string, timeout time.Duration) (map[int]bool, bool, error) {
	deadline := time.Now().Add(timeout) // TIME-01: wall-clock deadline of two git calls
	rel := relativeTo(root, path)
	_, code, err := git(root, []string{"ls-files", "--error-unmatch", "--", rel}, deadline)
	if errors.Is(err, ErrTimeout) {
		return nil, false, ErrTimeout
	}
	if err != nil || code != 0 {
		return nil, true, nil
	}
	diff, code, err := git(root, []string{"diff", "--no-color", "--no-ext-diff", "-U0", "HEAD", "--", rel}, deadline)
	if errors.Is(err, ErrTimeout) {
		return nil, false, ErrTimeout
	}
	if err != nil || code != 0 { // e.g. no commit yet
		return nil, true, nil
	}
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
	return lines, false, nil
}

// MaxTextBytes caps the edited file readText reads (INPUT-03): a larger file is skipped like an
// unreadable one.
const MaxTextBytes = 16 * 1024 * 1024

// readText reads a file as Python's read_text(encoding="utf-8") does: strict UTF-8 and universal
// newlines ("\r\n" and "\r" become "\n").
func readText(path string) (string, error) {
	data, err := fileio.Read(path, MaxTextBytes)
	var big *fileio.TooLargeError
	switch {
	case errors.As(err, &big):
		return "", &LookupError{Detail: "FileTooLarge"}
	case errors.Is(err, fileio.ErrNotRegular):
		if st, serr := os.Stat(path); serr == nil && st.IsDir() {
			return "", &LookupError{Detail: "IsADirectoryError"}
		}
		return "", &LookupError{Detail: "NotARegularFile"}
	}
	if err != nil {
		name := pythonErrorName(err)
		if name == "OSError" {
			// Windows reports a folder as a generic error where POSIX says EISDIR
			if st, serr := os.Stat(path); serr == nil && st.IsDir() {
				name = "IsADirectoryError"
			}
		}
		return "", &LookupError{Detail: name}
	}
	if !utf8.Valid(data) {
		return "", &LookupError{Detail: "UnicodeDecodeError"}
	}
	return pycompat.UniversalNewlines(string(data)), nil
}

// pythonErrorName is the name of the Python exception 0.4.0 logged for a read error.
func pythonErrorName(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "FileNotFoundError"
	case errors.Is(err, fs.ErrPermission):
		return "PermissionError"
	}
	if errors.Is(err, syscall.EISDIR) {
		return "IsADirectoryError"
	}
	return "OSError"
}

// ChangedLines returns the changed lines of one edited file: from its new texts when the harness gave
// them (Claude Edit/MultiEdit), else from the diff against HEAD (at most timeout). A file that cannot be
// read as UTF-8 returns a *LookupError (the caller skips it, as credo_changed.py does).
func ChangedLines(root string, f model.EditedFile, timeout time.Duration) (map[int]bool, bool, error) {
	if f.ByDiff {
		return LinesSinceHead(root, f.Path, timeout)
	}
	text, err := readText(f.Path)
	if err != nil {
		return nil, false, err
	}
	lines, all := LinesFromNewTexts(text, f.NewTexts)
	return lines, all, nil
}

// Within returns the items on a changed line (all of them when all is true); an item without a line is
// kept only for the whole file.
func Within[T any](items []T, lines map[int]bool, all bool, lineOf func(T) (int, bool)) []T {
	if all {
		return append([]T(nil), items...)
	}
	var out []T
	for _, item := range items {
		if n, ok := lineOf(item); ok && lines[n] {
			out = append(out, item)
		}
	}
	return out
}
