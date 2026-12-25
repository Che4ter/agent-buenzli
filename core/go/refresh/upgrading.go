package refresh

import (
	"slices"
	"strings"
	"unicode"

	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// upgradingHeading opens a section of a release that says what a project has to do.
const upgradingHeading = "### Upgrading from"

// upgrading returns the "Upgrading from" sections of the final releases of changelog that are newer
// than old and not newer than new, oldest first, each below the heading of its release. A heading
// inside a fenced block is text. Control characters are dropped.
func upgrading(changelog []byte, old, new versions.V) []string {
	type section struct {
		v     versions.V
		lines []string
	}
	var found []*section
	var release *section // the release being read, when it is one of those asked for
	var fence mdscan.Fence
	taking := false
	for line := range strings.SplitSeq(string(changelog), "\n") {
		line = Printable(line)
		if !fence.Step(line) {
			switch {
			case strings.HasPrefix(line, "## "):
				release, taking = nil, false
				word, _, _ := strings.Cut(strings.TrimPrefix(line, "## "), " ")
				if v, err := versions.Parse(word); err == nil && v.Pre == "" && v.Compare(old) > 0 && v.Compare(new) <= 0 {
					release = &section{v: v, lines: []string{line}}
				}
			case strings.HasPrefix(line, "### "):
				taking = release != nil && strings.HasPrefix(line, upgradingHeading)
				if taking && !slices.Contains(found, release) {
					found = append(found, release)
				}
			}
		}
		if taking {
			release.lines = append(release.lines, line)
		}
	}
	slices.SortStableFunc(found, func(a, b *section) int { return a.v.Compare(b.v) })
	out := make([]string, len(found))
	for i, s := range found {
		out[i] = strings.TrimRight(strings.Join(s.lines, "\n"), "\n ")
	}
	return out
}

// Printable returns line without control characters other than tabs.
func Printable(line string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' {
			return -1
		}
		return r
	}, line)
}
