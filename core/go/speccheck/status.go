package speccheck

import (
	"bytes"
	"regexp"
)

// specStatusLine is the spec status line of core-spec.md: a date, an optional anchor inside the
// parenthesis, then the state word. The grammar of the text after the state word is
// `history — shipped in <sha> | superseded by <path>`; this regexp checks only the state word
// (`current` or `history`), not the dash or the text after it.
var specStatusLine = regexp.MustCompile(`^> \*\*Status \((\d{4}-\d{2}-\d{2})[^)]*\):\*\* (current|history)\b`)

// SpecStatus reads the spec status line: the first non-blank line after an optional UTF-8 byte
// order mark (CRLF line ends tolerated). It returns "current" or "history"; ok is false when that
// line is not a status line.
func SpecStatus(data []byte) (state string, ok bool) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	for len(data) > 0 {
		line := data
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			data = nil
		}
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		m := specStatusLine.FindSubmatch(line)
		if m == nil {
			return "", false
		}
		return string(m[2]), true
	}
	return "", false
}
