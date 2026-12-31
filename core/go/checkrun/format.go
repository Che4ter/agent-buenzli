package checkrun

import (
	"bytes"
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/reported"
)

// maxRanges is how many ranges of lines the finding of a formatter names (count; not measured).
const maxRanges = 10

// A Hunk is one unbroken group of removed and added lines of a formatter's diff: the lines on disk that
// it would change, both included.
type Hunk struct{ First, Last int }

// maxLineNumber bounds the number of a header, so that counting on from it cannot overflow.
const maxLineNumber = 1 << 30

// Hunks reads the diff out of a formatter for a file of count lines. header is the line that starts a
// part of it; its first group is the number of the part's first line on disk. A
// group with removed lines changes those lines; a group of added lines only counts as the line
// before and the line after it, as far as the file of count lines has them. Output without a header line
// has no hunk, nor has a file without a line: nothing in it is unformatted yet.
func Hunks(out []byte, header *regexp.Regexp, count int) []Hunk {
	if count == 0 {
		return nil
	}
	var hunks []Hunk
	removed := 0
	next := 0 // the line on disk of the next line of the part; 0 = outside a part
	added := false
	flush := func() {
		switch {
		case removed > 0:
			hunks = append(hunks, Hunk{next - removed, max(next-removed, min(next-1, count))})
		case added:
			hunks = append(hunks, Hunk{max(1, next-1), max(1, min(next, count))})
		}
		removed, added = 0, false
	}
	for line := range bytes.Lines(out) {
		line = bytes.TrimRight(line, "\r\n")
		if m := header.FindSubmatch(line); m != nil {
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
			removed++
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

// Unformatted is the finding that the formatter tool would change file at hunks. It is told once per file, with the hunks that touch a changed line.
func Unformatted(tool, file string, hunks []Hunk) Finding {
	places := make([]Place, len(hunks))
	for i, h := range hunks {
		places[i] = Place{File: file, First: h.First, Last: h.Last}
	}
	return Finding{
		Places: places,
		Scope:  file,
		Key:    reported.Key{File: file, Message: "not " + tool + "-formatted"},
		Say: func(touched []Place) string {
			ranges, one := ranges(touched)
			if one {
				return "line " + ranges + " is not formatted as " + tool + " formats it"
			}
			return "lines " + ranges + " are not formatted as " + tool + " formats them"
		},
	}
}

// ranges writes places as "7-8, 17"; one is true for a single line.
func ranges(places []Place) (text string, one bool) {
	var joined []Place // neighbours are one range
	for _, p := range slices.SortedFunc(slices.Values(places), func(a, b Place) int { return cmp.Compare(a.First, b.First) }) {
		if n := len(joined); n > 0 && p.First <= joined[n-1].Last+1 {
			joined[n-1].Last = max(joined[n-1].Last, p.Last)
			continue
		}
		joined = append(joined, p)
	}
	var out []string
	for i, p := range joined {
		if i == maxRanges {
			out = append(out, "and more")
			break
		}
		if p.First == p.Last {
			out = append(out, strconv.Itoa(p.First))
		} else {
			out = append(out, fmt.Sprintf("%d-%d", p.First, p.Last))
		}
	}
	return strings.Join(out, ", "), len(joined) == 1 && joined[0].First == joined[0].Last
}
