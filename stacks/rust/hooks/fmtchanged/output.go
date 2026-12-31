package fmtchanged

import (
	"bytes"
	"regexp"

	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
)

// diffHeader starts a part of the diff; its number is the line on disk of the part's first line.
// rustfmt of Rust 1.61 to 1.80 writes " at line " where later releases write ":".
var diffHeader = regexp.MustCompile(`^Diff in <stdin>(?::| at line )([0-9]+):$`)

// newlineStyle is all that rustfmt prints for a file that differs in its line ends only.
const newlineStyle = "Incorrect newline style in <stdin>"

// readOutput is what rustfmt's standard output says about the file it got as source: clean for one
// of the outputs that mean no difference, else the hunks of the diff. Neither means that the output
// is not one of rustfmt's known forms. cut is that out stops at the cap of what is read.
//
// A file with #![rustfmt::skip], or below disable_all_formatting, is printed back, without its byte
// order mark and with one kind of line end; its text may hold lines that look like a diff.
func readOutput(out, source []byte, cut bool) (hunks []checkrun.Hunk, clean bool) {
	printed, file := plain(out), plain(source)
	switch {
	case len(out) == 0, bytes.Equal(printed, file), string(bytes.TrimRight(out, "\r\n")) == newlineStyle:
		return nil, true
	case cut && bytes.HasPrefix(file, bytes.TrimSuffix(printed, []byte("\r"))):
		return nil, true
	}
	return checkrun.Hunks(out, diffHeader, lineCount(source)), false
}

// plain is text without a byte order mark and with "\n" line ends.
func plain(text []byte) []byte {
	return bytes.ReplaceAll(bytes.TrimPrefix(text, []byte("\ufeff")), []byte("\r\n"), []byte("\n"))
}
