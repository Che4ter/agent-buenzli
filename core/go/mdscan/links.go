package mdscan

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Link is an inline link or image of a Markdown file.
type Link struct {
	// Target is the destination without anchor and title, percent-decoded (as written when it
	// does not decode); "" for a link to an anchor of its own file.
	Target string
	Line   int // 1-based, the line of the "](" before the destination
}

// Links are the inline links and images of text in order. Fenced code blocks and code spans hold
// none, and a code span ends with its block at the latest: a paragraph, list item, heading, table
// row (with or without outer pipes) or block quote. A destination is read as CommonMark does (<...>, balanced parentheses,
// backslash escapes, a title in "...", '...' or (...)); beyond it, a bare destination may hold a
// space before a parenthesis group (`spec (draft).md`). Reference links are not read.
func Links(text string) []Link {
	var out []Link
	var fence Fence
	var para []string
	first, depth := 1, 0
	table, delimiter := false, -1 // inside a pipe table; the index of its delimiter row
	flush := func() {
		out = appendLinks(out, strings.Join(para, "\n"), first)
		para = nil
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		l = strings.TrimRight(l, "\r")
		if fence.Step(l) {
			flush()
			table = false
			continue
		}
		d, l := unquote(l)
		blank, single := strings.TrimSpace(l) == "", lineBlock.MatchString(l)
		// A table ends at a blank line or where another block starts; every line of it is a block.
		otherBlock := (single || listItem.MatchString(l)) && !strings.HasPrefix(strings.TrimSpace(l), "|")
		switch {
		case i+1 < len(lines) && tableStarts(l, d, lines[i+1]):
			table, delimiter = true, i+1
		case blank || d != depth || (otherBlock && i != delimiter):
			table = false
		}
		single = single || table
		// A shallower line that starts no block continues the quoted paragraph (lazy line).
		if blank || single || d > depth || listItem.MatchString(l) {
			flush()
			depth = d
		}
		if blank {
			continue
		}
		if len(para) == 0 {
			first, depth = i+1, d
		}
		para = append(para, l)
		if single {
			flush()
		}
	}
	flush()
	return out
}

var (
	// listItem starts a list item.
	listItem = regexp.MustCompile(`^\s*(?:[-+*]|\d{1,9}[.)])(?:\s|$)`)
	// lineBlock is a line that is a block of its own, or ends one: a table row, an ATX heading, a
	// setext underline or a thematic break.
	lineBlock = regexp.MustCompile(`^(?:\s*\||\s{0,3}#{1,6}(?:\s|$)|\s{0,3}(?:=+|-{2,}|\*{3,}|_{3,})\s*$)`)
)

// tableStarts reports whether header, quoted depth deep, and the line after it open a pipe table
// (GFM): a delimiter row with a pipe and as many cells as the header.
func tableStarts(header string, depth int, next string) bool {
	d, next := unquote(strings.TrimRight(next, "\r"))
	if d != depth || !strings.Contains(next, "|") {
		return false
	}
	cells := Row(next)
	if slices.ContainsFunc(cells, func(c string) bool { return !delimiterCell.MatchString(c) }) {
		return false
	}
	return len(Row(header)) == len(cells)
}

// delimiterCell is one cell of a table's delimiter row: dashes with optional alignment colons.
var delimiterCell = regexp.MustCompile(`^:?-+:?$`)

// unquote drops the block quote markers of line; depth counts them.
func unquote(line string) (depth int, rest string) {
	for {
		t := strings.TrimLeft(line, " ")
		if !strings.HasPrefix(t, ">") {
			return depth, line
		}
		depth, line = depth+1, t[1:]
	}
}

const (
	// maxLinkTail bounds what is read after a "](" (destination, title and ")"). A cut link is
	// none. Unmeasured: far above a path limit.
	maxLinkTail = 4096
	// maxParenDepth is how deep a destination nests parentheses (unit: levels), the bound of the
	// CommonMark reference implementation. With it and the characters that end an angle
	// destination or a title in parentheses, a text of many "](" is not read again and again.
	maxParenDepth = 32
)

// appendLinks appends the links of one paragraph that starts at line first.
func appendLinks(out []Link, para string, first int) []Link {
	para = DropCodeSpans(para)
	line := first
	for i := 0; i+1 < len(para); i++ {
		if para[i] == '\n' {
			line++
		}
		if para[i] != ']' || para[i+1] != '(' || escaped(para, i) {
			continue
		}
		if target, _, ok := destination(tail(para, i+2)); ok {
			out = append(out, Link{Target: target, Line: line})
		}
	}
	return out
}

// tail is what is read of para for the link destination that starts at i.
func tail(para string, i int) string { return para[i:min(len(para), i+maxLinkTail)] }

// escaped reports whether the byte at i follows an odd number of backslashes.
func escaped(s string, i int) bool {
	n := 0
	for i > n && s[i-n-1] == '\\' {
		n++
	}
	return n%2 == 1
}

var (
	// parenGroup is a parenthesis group of one level on one line.
	parenGroup = regexp.MustCompile(`^\([^()\n]*\)`)
	// trailingGroup is the (title) form, which the destination loop reads as part of it.
	trailingGroup = regexp.MustCompile(`[ \t\n]+\([^()]*\)$`)
)

// destination reads what follows "](": the destination, an optional title and the closing
// parenthesis. ok is false when that is not there. read is the number of bytes it looked at.
func destination(s string) (target string, read int, ok bool) {
	i := skipSpace(s, 0)
	switch {
	case i < len(s) && s[i] == '<':
		end, ok := closing(s, i+1, '>', '<')
		if !ok || strings.Contains(s[i:end], "\n") {
			return "", end, false
		}
		target, i = unescape(s[i+1:end]), end+1
	default:
		var raw string
		raw, i = bare(s, i)
		if raw == "" {
			return "", i, false
		}
		target = trailingGroup.ReplaceAllString(raw, "")
	}
	i = skipSpace(s, i)
	if i < len(s) && (s[i] == '"' || s[i] == '\'' || s[i] == '(') {
		quote := s[i]
		open := quote // no quote of its own kind goes unescaped either: it is the end
		if quote == '(' {
			quote = ')'
		}
		end, ok := closing(s, i+1, quote, open)
		if !ok {
			return "", end, false
		}
		i = skipSpace(s, end+1)
	}
	if i >= len(s) || s[i] != ')' {
		return "", i, false
	}
	target, _, _ = strings.Cut(target, "#")
	target = strings.TrimSpace(target)
	if decoded, err := url.PathUnescape(target); err == nil {
		target = decoded
	}
	return target, i, true
}

// bare reads a destination without angle brackets from s[i:] and returns it with the index after
// it: it ends at a space outside parentheses or at a ")" that opens none.
func bare(s string, i int) (string, int) {
	var b strings.Builder
	depth := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && strings.IndexByte(punctuation, s[i+1]) >= 0:
			b.WriteByte(s[i+1])
			i += 2
			continue
		case c == '(':
			if depth == maxParenDepth {
				return "", i
			}
			depth++
		case c == ')':
			if depth == 0 {
				return b.String(), i
			}
			depth--
		case (c == ' ' || c == '\t' || c == '\n') && depth == 0:
			k := skipSpace(s, i)
			group := parenGroup.FindString(s[k:])
			if group == "" {
				return b.String(), i
			}
			b.WriteString(s[i : k+len(group)])
			i = k + len(group)
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), i
}

// punctuation is the ASCII punctuation, the characters a backslash escapes.
const punctuation = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

// unescape drops the backslash of every escaped punctuation character.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte(punctuation, s[i+1]) >= 0 {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func skipSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n') {
		i++
	}
	return i
}

// closing is the index of the first unescaped end in s[i:]; ok is false without one or with an
// unescaped open before it, and the index is then where the reading stopped.
func closing(s string, i int, end, open byte) (at int, ok bool) {
	for ; i < len(s); i++ {
		if (s[i] == end || s[i] == open) && !escaped(s, i) {
			return i, s[i] == end
		}
	}
	return i, false
}

// DropCodeSpans replaces every code span (a backtick run, the text, a run of the same length)
// with NUL bytes, which are no word boundary; line ends stay and an unclosed run stays as written.
func DropCodeSpans(text string) string {
	b := []byte(text)
	run := func(i int) int { // the length of the backtick run at i
		n := 0
		for i+n < len(b) && b[i+n] == '`' {
			n++
		}
		return n
	}
	for i := 0; i < len(b); {
		if b[i] != '`' {
			i++
			continue
		}
		n, end := run(i), -1
		for k := i + n; k < len(b); {
			if b[k] != '`' {
				k++
				continue
			}
			m := run(k)
			if m == n {
				end = k + m
				break
			}
			k += m
		}
		if end < 0 {
			i += n
			continue
		}
		for k := i; k < end; k++ {
			if b[k] != '\n' {
				b[k] = 0
			}
		}
		i = end
	}
	return string(b)
}
