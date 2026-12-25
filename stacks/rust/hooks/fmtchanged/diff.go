package fmtchanged

import (
	"bytes"
	"regexp"
	"strconv"
)

// A hunk is one unbroken group of removed and added lines of a rustfmt diff.
type hunk struct {
	Lines []int // the lines on disk it would change, ascending and unbroken, at least one
}

// diffHeader starts a part of the diff; its number is the line on disk of the part's first line.
// rustfmt of Rust 1.61 to 1.80 writes " at line " where later releases write ":".
var diffHeader = regexp.MustCompile(`^Diff in <stdin>(?::| at line )([0-9]+):$`)

// newlineStyle is all that rustfmt prints for a file that differs in its line ends only.
const newlineStyle = "Incorrect newline style in <stdin>"

// maxLineNumber bounds the number of a header, so that counting on from it cannot overflow.
const maxLineNumber = 1 << 30

// readOutput is what rustfmt's standard output says about the file it got as source: clean for one
// of the outputs that mean no difference, else the hunks of the diff. Neither means that the output
// is not one of rustfmt's known forms. cut is that out stops at the cap of what is read.
//
// A file with #![rustfmt::skip], or below disable_all_formatting, is printed back, without its byte
// order mark and with one kind of line end; its text may hold lines that look like a diff.
func readOutput(out, source []byte, cut bool) (hunks []hunk, clean bool) {
	printed, file := plain(out), plain(source)
	switch {
	case len(out) == 0, bytes.Equal(printed, file), string(bytes.TrimRight(out, "\r\n")) == newlineStyle:
		return nil, true
	case cut && bytes.HasPrefix(file, bytes.TrimSuffix(printed, []byte("\r"))):
		return nil, true
	}
	return parseHunks(out), false
}

// plain is text without a byte order mark and with "\n" line ends.
func plain(text []byte) []byte {
	return bytes.ReplaceAll(bytes.TrimPrefix(text, []byte("\ufeff")), []byte("\r\n"), []byte("\n"))
}

// parseHunks reads what `rustfmt --check --color never` prints for a file on standard input. A
// group with removed lines changes those lines; a group of added lines only counts as the line
// before and the line after it (the latter may be one past the end of the file). Output without a
// header line has no hunk.
func parseHunks(out []byte) []hunk {
	var hunks []hunk
	var removed []int
	next := 0 // the line on disk of the next line of the part; 0 = outside a part
	added := false
	flush := func() {
		switch {
		case len(removed) > 0:
			hunks = append(hunks, hunk{Lines: removed})
		case added && next > 1:
			hunks = append(hunks, hunk{Lines: []int{next - 1, next}})
		case added:
			hunks = append(hunks, hunk{Lines: []int{next}})
		}
		removed, added = nil, false
	}
	for line := range bytes.Lines(out) {
		line = bytes.TrimRight(line, "\r\n")
		if m := diffHeader.FindSubmatch(line); m != nil {
			flush()
			n, err := strconv.Atoi(string(m[1]))
			if err != nil || n > maxLineNumber {
				n = 0
			}
			next = n
			continue
		}
		if next == 0 {
			continue
		}
		switch {
		case bytes.HasPrefix(line, []byte("-")):
			removed = append(removed, next)
			next++
		case bytes.HasPrefix(line, []byte("+")):
			added = true
		case bytes.HasPrefix(line, []byte(" ")):
			flush()
			next++
		default: // not a line of the diff
			flush()
			next = 0
		}
	}
	flush()
	return hunks
}
