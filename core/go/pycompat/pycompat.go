// Package pycompat holds the few Python behaviours the hooks reproduce byte for byte because stored
// names and hashes of 0.4.0 depend on them: str(Path(p)), json.dumps of a string with ensure_ascii,
// and bytes.decode("utf-8", errors="replace").
package pycompat

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Path is str(Path(p)) for a POSIX-style path: empty and "." segments dropped, ".." kept. A leading
// "//" is collapsed to "/" (Python keeps it on POSIX; unreachable for a resolved real root).
func Path(p string) string {
	slash := filepath.ToSlash(p)
	var parts []string
	for _, s := range strings.Split(slash, "/") {
		if s != "" && s != "." {
			parts = append(parts, s)
		}
	}
	out := strings.Join(parts, "/")
	if strings.HasPrefix(slash, "/") {
		return "/" + out
	}
	if out == "" {
		return "."
	}
	return out
}

// DecodeReplace is bytes decoded as UTF-8 with every invalid sequence replaced by one U+FFFD, the
// way Python's errors="replace" does (a maximal valid prefix of a sequence is one replacement).
func DecodeReplace(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var out strings.Builder
	for i := 0; i < len(b); {
		if r, size := utf8.DecodeRune(b[i:]); r != utf8.RuneError || size > 1 {
			out.Write(b[i : i+size])
			i += size
			continue
		}
		out.WriteRune(utf8.RuneError)
		i += badLength(b[i:])
	}
	return out.String()
}

// badLength is how many bytes of the invalid sequence at the start of b form one replacement.
func badLength(b []byte) int {
	n, _ := BadSequence(b)
	return n
}

// BadSequence is the invalid UTF-8 sequence at the start of b as Python's decoder reads it: how many
// bytes form one replacement (errors="replace") and the reason its UnicodeDecodeError names
// ("invalid start byte", "invalid continuation byte" or "unexpected end of data").
func BadSequence(b []byte) (n int, reason string) {
	lead := b[0]
	var need int
	lo, hi := byte(0x80), byte(0xBF)
	switch {
	case lead >= 0xC2 && lead <= 0xDF:
		need = 1
	case lead >= 0xE0 && lead <= 0xEF:
		need = 2
		switch lead {
		case 0xE0:
			lo = 0xA0
		case 0xED:
			hi = 0x9F
		}
	case lead >= 0xF0 && lead <= 0xF4:
		need = 3
		switch lead {
		case 0xF0:
			lo = 0x90
		case 0xF4:
			hi = 0x8F
		}
	default:
		return 1, "invalid start byte"
	}
	for n = 1; n <= need && n < len(b); n++ {
		if b[n] < lo || b[n] > hi {
			return n, "invalid continuation byte"
		}
		lo, hi = 0x80, 0xBF
	}
	return n, "unexpected end of data"
}

// JSONString is s as Python's json.dumps writes a string (ensure_ascii: every non-ASCII
// character as \uXXXX, an astral one as a surrogate pair; an invalid byte as the lone surrogate
// Python's surrogateescape gives it).
func JSONString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			fmt.Fprintf(&b, `\u%04x`, 0xDC00+int(s[i]))
			i++
			continue
		}
		i += size
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		case r < 0x7f: // Python escapes everything outside space..~, DEL included
			b.WriteRune(r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			r -= 0x10000
			fmt.Fprintf(&b, `\u%04x\u%04x`, 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		}
	}
	b.WriteByte('"')
	return b.String()
}

// UniversalNewlines is text as Python's text mode reads it: "\r\n" and a lone "\r" become "\n".
func UniversalNewlines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// IsPySpace is Python's str.isspace for one character.
func IsPySpace(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) }

// SplitLines is Python's str.splitlines (no line ends kept): "\r\n" is one break.
func SplitLines(s string) []string {
	spans := splitSpans(s, func(r rune) bool {
		switch r {
		case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
			return true
		}
		return false
	})
	var lines []string
	for _, sp := range spans {
		lines = append(lines, s[sp[0]:sp[1]])
	}
	return lines
}

// SplitLinesBytes is bytes.splitlines (no line ends kept): it splits at "\n", "\r\n" and a lone "\r"
// only, not at the further separators of SplitLines. The lines share b.
func SplitLinesBytes(b []byte) [][]byte {
	spans := splitSpans(string(b), func(r rune) bool { return r == '\n' || r == '\r' })
	var lines [][]byte
	for _, sp := range spans {
		lines = append(lines, b[sp[0]:sp[1]])
	}
	return lines
}

// splitSpans is the shared core of both splitters: the byte spans of the lines of s, where a
// character for which isBreak is true ends a line and "\r\n" counts as one break.
func splitSpans(s string, isBreak func(rune) bool) [][2]int {
	var spans [][2]int
	start := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if !isBreak(r) {
			continue
		}
		spans = append(spans, [2]int{start, i - size})
		start = i
		if r == '\r' && strings.HasPrefix(s[start:], "\n") {
			start++
			i++
		}
	}
	if start < len(s) {
		spans = append(spans, [2]int{start, len(s)})
	}
	return spans
}

// IsFile is Path.is_file(): a regular file after following links; any error is false.
func IsFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// IsDir is Path.is_dir(): a directory after following links; any error is false.
func IsDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// Within is path.is_relative_to(root), lexical: both are cleaned first, and path is inside root when
// it equals root or lies below it. On Windows the whole path compares case-insensitively (NTFS) and "/" and
// "\" are alike (Claude Code hands the project dir with "/" and a payload with "\"). The fold is
// strings.ToLower: locale-specific folding and 8.3 short names are not handled. A UNC path is
// cleaned like a rooted path (leading slashes collapse), which is enough for containment.
func Within(root, p string) bool { return withinOS(runtime.GOOS, root, p) }

// withinOS is Within for a named GOOS, so the Windows rules run in a test on any host.
func withinOS(goos, root, p string) bool {
	rv, rr := cleanFor(goos, root)
	pv, pr := cleanFor(goos, p)
	if rv != pv {
		return false
	}
	if pr == rr {
		return true
	}
	return strings.HasPrefix(pr, strings.TrimRight(rr, "/")+"/")
}

// cleanFor is the cleaned, slash-separated p; on Windows lower-cased, with the drive letter split off.
func cleanFor(goos, p string) (volume, rest string) {
	if goos == "windows" {
		p = strings.ToLower(strings.ReplaceAll(p, `\`, "/"))
		if len(p) >= 2 && p[1] == ':' {
			volume, p = p[:2], p[2:]
		}
	}
	return volume, path.Clean(p)
}
