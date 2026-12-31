// Package mixscan is the one scanner of a mix.exs: the setup check (stacks/elixir/hooks/setupcheck),
// the pin edit of `buenzli refresh` (stacks/elixir/hooks/mixrefresh) and the umbrella warning of
// `buenzli fetch-rules` (wired in core/go/cmd/buenzli, so core imports no stack) scan it and find
// the :buenzli_elixir dependency and its tag through it. The setup check and fetch-rules read apps_path:
// through it too; the pin edit reads apps_path: itself, more strictly, since it refuses what it
// cannot read for certain. Lines end at "\n", "\r\n" and a lone "\r"
// only. Unlike pycompat.SplitLines, these are not line ends here: \v, \f, U+001C to U+001E, U+0085,
// U+2028 and U+2029.
package mixscan

import (
	"context"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

// PySpace is the class of Unicode white space (the characters Python's str.isspace counts; kept
// byte-identical with 0.4.0 output): ASCII whitespace, the information separators U+001C to
// U+001F, U+0085 and every Unicode space (category Z). RE2's \s is ASCII only, so the Elixir
// patterns spell the class out with this.
const PySpace = `[\t\n\v\f\r \x{1c}-\x{1f}\x{85}\p{Z}]`

// appsPathRe is the apps_path: keyword with its string value.
var appsPathRe = regexp.MustCompile(`apps_path:` + PySpace + `*"([^"]*)"`)

// Dependency is the name of the Mix dependency that holds the pin.
const Dependency = "buenzli_elixir"

// dependencyRe is the start of a {:buenzli_elixir, ...} tuple; the atom ends there.
var dependencyRe = regexp.MustCompile(`\{` + PySpace + `*:` + Dependency + `([^A-Za-z0-9_?!]|$)`)

// credoRe is the start of a {:credo, ...} tuple.
var credoRe = regexp.MustCompile(`\{` + PySpace + `*:credo([^A-Za-z0-9_?!]|$)`)

// Line is one line of a mix.exs: Raw as written (without its line end), Code the same line with
// every comment, string, charlist, sigil and heredoc span blanked to spaces (same byte length), so
// a keyword is found only where Elixir would read it as code.
type Line struct{ Raw, Code string }

// ReadCapped reads a regular Mix project file (mix.exs, mix.lock) of at most setup.MaxFileBytes
// (rule INPUT-03); a larger one is an error, and so is a FIFO, a device or a folder
// (core/go/fileio: never a blocking open).
func ReadCapped(path string) ([]byte, error) { return fileio.Read(path, setup.MaxFileBytes) }

// LogSkipped is the setup check's hook log line for a file or folder at path that cannot be read,
// through the hooklog.Logger of ctx (rule INPUT-01); one that is not there leaves none.
func LogSkipped(ctx context.Context, path string, err error) {
	if !fileio.IsNotExist(err, path) {
		hooklog.Event(ctx, map[string]any{"event": "setup_check", "outcome": "skipped", "file": path,
			"reason": err.Error(), "error": string(errkind.Of(err))}, "setup_check")
	}
}

// Lines reads a mix.exs (at most setup.MaxFileBytes; a larger or unreadable file is logged as
// skipped through the hooklog.Logger of ctx, rules INPUT-01 and INPUT-03, and gives nil, like a missing
// one).
func Lines(ctx context.Context, path string) []Line {
	data, err := ReadCapped(path)
	if err != nil {
		LogSkipped(ctx, path, err)
		return nil
	}
	return Decode(data)
}

// Decode is the one way file bytes reach the scanner (invalid UTF-8 becomes U+FFFD).
func Decode(data []byte) []Line { return scan(pycompat.DecodeReplace(data)) }

// Join returns the Raw and the Code of lines as one text each, with "\n" between the lines; an
// offset means the same place in both.
func Join(lines []Line) (raw, code string) {
	var r, c strings.Builder
	for i, l := range lines {
		if i > 0 {
			r.WriteByte('\n')
			c.WriteByte('\n')
		}
		r.WriteString(l.Raw)
		c.WriteString(l.Code)
	}
	return r.String(), c.String()
}

// Dependencies returns the offset of the "{" of each {:buenzli_elixir, ...} tuple in code, a text
// of Join.
func Dependencies(code string) []int {
	var at []int
	for _, m := range dependencyRe.FindAllStringIndex(code, -1) {
		at = append(at, m[0])
	}
	return at
}

// HasCredo reports a {:credo, ...} tuple in code, a text of Join.
func HasCredo(code string) bool { return credoRe.MatchString(code) }

// AppsDir is the first AppsPath of lines, "" when there is none.
func AppsDir(lines []Line) string {
	for _, line := range lines {
		if v, ok := line.AppsPath(); ok {
			return v
		}
	}
	return ""
}

// UmbrellaFile reads the mix.exs at path through ReadCapped and reports IsUmbrella of it: the
// reader fetch-rules' umbrella warning is wired to (a missing file is an fs.ErrNotExist error, one
// over the cap an error naming it).
func UmbrellaFile(path string) (bool, error) {
	data, err := ReadCapped(path)
	if err != nil {
		return false, err
	}
	return IsUmbrella(data), nil
}

// IsUmbrella reports a mix.exs that holds apps_path: as code (the fetch-rules umbrella warning).
func IsUmbrella(mixExs []byte) bool {
	for _, l := range Decode(mixExs) {
		if l.IsUmbrella() {
			return true
		}
	}
	return false
}

func closerOf(c byte) byte {
	switch c {
	case '(':
		return ')'
	case '[':
		return ']'
	case '{':
		return '}'
	case '<':
		return '>'
	}
	return c
}

// stringEnd is the index after the closer of a string whose body starts at j. A backslash takes
// the next byte with it, so an escaped closer does not end the string (an uppercase sigil reads
// only that escape, deprecated, and keeps both bytes of the others). With interp "#{...}" is
// skipped as code (its own strings and braces nest).
func stringEnd(text string, j int, closer string, interp bool) int {
	for j < len(text) {
		switch {
		case text[j] == '\\':
			j += 2
		case interp && strings.HasPrefix(text[j:], "#{"):
			j = interpEnd(text, j+2)
		case strings.HasPrefix(text[j:], closer):
			return j + len(closer)
		default:
			j++
		}
	}
	return len(text)
}

// interpEnd is the index after the "}" that closes an interpolation whose body starts at j. The
// body is code: its comments, strings, sigils and ?c literals are skipped as at the top level.
func interpEnd(text string, j int) int {
	depth := 1
	for j < len(text) {
		if end := span(text, j); end > j { // first, so ?{ and ?} are no braces
			j = end
			continue
		}
		switch text[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return j + 1
			}
		}
		j++
	}
	return len(text)
}

// span is the end of the non-code span (comment, string, charlist, heredoc, sigil, ?c literal) that
// starts at i, or i when none starts there; a comment ends before its "\n".
func span(text string, i int) int {
	c := text[i]
	rest := text[i:]
	switch {
	case c == '#':
		j := strings.IndexByte(rest, '\n')
		if j < 0 {
			j = len(rest)
		}
		return i + j
	case c == '~' && sigilStart(rest) > 0:
		n := sigilStart(rest) // bytes of "~" and the letters
		interp := rest[1] >= 'a' && rest[1] <= 'z'
		if strings.HasPrefix(rest[n:], `"""`) || strings.HasPrefix(rest[n:], `'''`) {
			return stringEnd(text, i+n+3, rest[n:n+3], interp)
		}
		return stringEnd(text, i+n+1, string(closerOf(rest[n])), interp)
	case strings.HasPrefix(rest, `"""`) || strings.HasPrefix(rest, `'''`):
		return stringEnd(text, i+3, rest[:3], true)
	case c == '"' || c == '\'':
		return stringEnd(text, i+1, string(c), true)
	case c == '?' && i+1 < len(text) && (i == 0 || !isIdentByte(text[i-1])):
		// a character literal such as ?" must not open a string
		n := 1
		if text[i+1] == '\\' {
			n = 2
		}
		_, size := utf8.DecodeRuneInString(text[i+n:])
		return min(i+n+size, len(text))
	}
	return i
}

// scan blanks the non-code spans of a mix.exs. It approximates Elixir's lexer for the reads of
// app:, apps_path:, the umbrella check and the dependency only: comments, "..." and '...' strings
// with nested "#{...}", heredocs, ?c character literals and sigils (~s(...), uppercase and
// multi-letter ones such as ~HEEX without interpolation).
func scan(text string) []Line {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	code := []byte(text)
	i := 0
	for i < len(text) {
		end := span(text, i)
		if end == i {
			i++
			continue
		}
		for k := i; k < end; k++ {
			if code[k] != '\n' {
				code[k] = ' '
			}
		}
		i = end
	}
	raw, cod := strings.Split(text, "\n"), strings.Split(string(code), "\n")
	if n := len(raw); n > 0 && raw[n-1] == "" { // the text ends with a line end: no last empty line
		raw, cod = raw[:n-1], cod[:n-1]
	}
	lines := make([]Line, len(raw))
	for k := range raw {
		lines[k] = Line{Raw: raw[k], Code: cod[k]}
	}
	return lines
}

// sigilStart is the length of "~" plus the sigil name at the start of s when a delimiter follows
// (one lowercase letter, or one or more uppercase ones), else 0.
func sigilStart(s string) int {
	n := 1
	if len(s) > 1 && s[1] >= 'a' && s[1] <= 'z' {
		n = 2
	} else {
		for n < len(s) && s[n] >= 'A' && s[n] <= 'Z' {
			n++
		}
	}
	if n == 1 || n >= len(s) || strings.IndexByte(`([{</|"'`, s[n]) < 0 {
		return 0
	}
	return n
}

func isIdentByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

// IsUmbrella reports a mix.exs line that holds apps_path: as code.
func (l Line) IsUmbrella() bool { return strings.Contains(l.Code, "apps_path:") }

// AppsPath is the "apps_path:" string value of a line whose apps_path: is code, cleaned as a slash
// path ("./apps" and "apps/" are "apps"); "" when empty, false when the line has none.
func (l Line) AppsPath() (string, bool) {
	for _, loc := range appsPathRe.FindAllStringSubmatchIndex(l.Raw, -1) {
		if l.Code[loc[0]:loc[0]+len("apps_path:")] == "apps_path:" {
			if value := l.Raw[loc[2]:loc[3]]; value != "" {
				return path.Clean(value), true
			}
			return "", true
		}
	}
	return "", false
}
