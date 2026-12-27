package rulecompare

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// minWords is how many telling words both items need before their likeness says anything (count).
	minWords = 5
	// minShare is the part of the shorter item's telling words that the other one holds when both
	// are the same rule. Measured on the playbook's own history and a project with a numbering of
	// its own: a rule and its wording of an earlier release share 0.63 or more (508 pairs of five
	// releases), two rules that only have the id in common 0.40 or less (72 pairs).
	minShare = 0.5
)

// note is a rule's trailing note, *(check: …)* or *(review: …)*: it names tools, not the subject.
var note = regexp.MustCompile(`\*\(.*?\)\*`)

// common is the words that every rule may use, whatever it is about.
var common = func() map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(`after and are before but can does each for from has have into its may
		never not one only per than that the their them then they this use used when which with`) {
		out[w] = true
	}
	return out
}()

// alike reports whether the items a and b may be wordings of one rule. True when one of them is too
// short to tell. A translation of a rule is not alike.
func alike(a, b string) bool {
	x, y := telling(a), telling(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(x) < minWords {
		return true
	}
	shared := 0
	for w := range x {
		if y[w] {
			shared++
		}
	}
	return float64(shared) >= minShare*float64(len(x))
}

// telling is the words of the item that say what it is about: in lower case, three characters or
// longer, without the common ones and the notes.
func telling(item string) map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsFuncSeq(strings.ToLower(note.ReplaceAllString(item, " ")), func(r rune) bool {
		return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if utf8.RuneCountInString(w) >= 3 && !common[w] {
			out[w] = true
		}
	}
	return out
}
