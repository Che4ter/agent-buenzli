// Package notchecked words the lines with which a hook names what it did not check and counts the
// findings it does not repeat, so that silence never reads as no findings.
package notchecked

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// maxText is the longest text of outside origin (a path, a name, an error line) that goes into a
// message (unit: characters).
const maxText = 200

// StillOpen is the line for n findings of tool that the agent was told before and that are still on
// the lines its commit changes.
func StillOpen(tool string, n int) string {
	if n == 1 {
		return tool + ": 1 finding told before is still open on the lines this commit changes."
	}
	return fmt.Sprintf("%s: %d findings told before are still open on the lines this commit changes.", tool, n)
}

// OneLine is s, which may come from a repository or a tool, as part of a message: one line of at
// most limit characters, a cut one ending in "…". Every character that does not print, line breaks
// and terminal escapes among them, becomes a space, and the ends are trimmed.
func OneLine(s string, limit int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, strings.ToValidUTF8(s, "\ufffd")))
	if runes := []rune(s); len(runes) > limit {
		if limit <= 0 {
			return ""
		}
		return string(runes[:limit-1]) + "…"
	}
	return s
}

// Where names the folder root in a message, seen from base, the project root or else the working
// folder: "the project root", a path below it with "/", else root itself; through OneLine.
func Where(base, root string) string {
	if rel, ok := project.Rel(base, root); ok {
		if rel == "." {
			return "the project root"
		}
		root = rel
	}
	return OneLine(root, maxText)
}
