package ruleids

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	// noteRe is the note of Annotate at the start of a rule's text.
	noteRe = regexp.MustCompile(`^\*\(replaced by .*?: follow that one\)\*\s*`)
	// notesRe is each note of Annotate and AnnotateDigest, with the space before it.
	notesRe = regexp.MustCompile(` \*\((?:[A-Z][A-Z0-9]*-[0-9]{2,3} )?replaced by .*?: follow that one\)\*`)
	// boldRe is the bullet and the id of a rule line; the note goes behind it.
	boldRe = regexp.MustCompile(`^\s*[-*]\s+\*\*[A-Z0-9-]+\*\*`)
	// rangeRe is a range of rules, `GODESIGN-01 to GODESIGN-20`.
	rangeRe = regexp.MustCompile(`\b([A-Z][A-Z0-9]*)-([0-9]{2,3}) to ([A-Z][A-Z0-9]*)-([0-9]{2,3})\b`)
)

// note is the end of a note, from the words "replaced by" on.
func note(by string) string { return "replaced by " + by + ": follow that one)*" }

// Annotate returns text with a note behind the id of each rule line that by names, and the ids of all
// rule lines of text. by holds what replaces a rule, by its id. A retired rule gets no note. Parse
// reads a line with a note as the line without it.
func Annotate(text string, by map[string]string) (annotated string, ids []string) {
	lines := strings.Split(text, "\n")
	for _, l := range Parse(text) {
		ids = append(ids, l.ID)
		if own := by[l.ID]; own != "" && !l.Retired {
			raw := lines[l.No-1]
			at := len(boldRe.FindString(raw))
			lines[l.No-1] = raw[:at] + " *(" + note(own) + raw[at:]
		}
	}
	return strings.Join(lines, "\n"), ids
}

// AnnotateDigest returns the text of a digest with a note at the end of each list item that cites a
// rule of by, by its id or within a range. An item is one line.
func AnnotateDigest(text string, by map[string]string) string {
	if len(by) == 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	comment := 0 // the line of the open HTML comment's end; 0 outside one
	for i, raw := range lines {
		if i >= comment && strings.HasPrefix(strings.TrimSpace(raw), "<!--") {
			comment = commentEnd(lines, i)
		}
		if i < comment || !listRe.MatchString(raw) {
			continue
		}
		line, isCRLF := strings.CutSuffix(raw, "\r")
		for _, id := range slices.Sorted(maps.Keys(by)) {
			if cites(raw, id) {
				line += " *(" + id + " " + note(by[id])
			}
		}
		if isCRLF {
			line += "\r"
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// WithoutNotes returns text without the notes of Annotate and AnnotateDigest.
func WithoutNotes(text string) string { return notesRe.ReplaceAllString(text, "") }

// cites reports whether line names the rule id, alone or within a range.
func cites(line, id string) bool {
	if slices.Contains(idRe.FindAllString(line, -1), id) {
		return true
	}
	prefix, digits, _ := strings.Cut(id, "-")
	n, err := strconv.Atoi(digits)
	return err == nil && slices.ContainsFunc(rangeRe.FindAllStringSubmatch(line, -1), func(m []string) bool {
		from, _ := strconv.Atoi(m[2]) // rangeRe takes two or three digits
		to, _ := strconv.Atoi(m[4])
		return m[1] == prefix && m[3] == prefix && from <= n && n <= to
	})
}
