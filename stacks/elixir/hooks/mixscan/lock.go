package mixscan

import (
	"regexp"
	"strings"
)

var (
	lockTag   = regexp.MustCompile(`^\s*"` + Dependency + `":.*\btag:\s*"([^"]*)"`)
	lockEntry = regexp.MustCompile(`^\s*"` + Dependency + `":`)
)

// LockedTag is the tag of the :buenzli_elixir entry in lock, the text of a mix.lock; "" for none.
func LockedTag(lock []byte) string {
	for line := range strings.SplitSeq(string(lock), "\n") {
		if m := lockTag.FindStringSubmatch(line); m != nil {
			return m[1]
		}
		if lockEntry.MatchString(line) {
			break
		}
	}
	return ""
}
