// Package globs matches path-scoped rule globs for harnesses without native path rules (a port of
// 0.4.0 globs.py).
//
// Claude Code's own matcher is the reference (https://code.claude.com/docs/en/memory,
// "Path-specific rules", read 2026-12-05). A glob is matched against a '/'-separated path
// relative to the project root:
//   - A glob without "/" matches at any depth (`*.md`, `mix.exs`); a glob with a leading "/" is
//     anchored at the root (`/*.md`); every other glob is anchored at the root.
//   - `**` as a whole segment is zero or more segments; `*` and `?` never cross "/"; `[abc]`,
//     `[a-c]` and `[!abc]` (or `[^abc]`) are bracket expressions that never match "/" (as `*` and
//     `?`), a `[` that opens none makes the glob match nothing; `{a,b,*c}` expands (several
//     groups multiply, nesting works) up to MaxExpansions, above that the glob is used
//     unexpanded with literal braces; a brace without a top-level comma is literal; `\x` is a
//     literal x; every other character is literal.
//   - Dot files and dot folders match like any other name (OQ 55).
//   - A trailing `/**` also matches the folder path itself (`lib/**` on `lib`; OQ 59).
//   - A ".." segment in a glob never matches; a path that is empty, absolute, or holds an empty,
//     "." or ".." segment never matches.
//
// Go's regexp (RE2) has no lookahead: the 0.4.0 `(?!/)[...]` of a non-negated bracket becomes
// the class without "/" (a range spanning 0x2F is split in two), and an invalid glob is a Matcher
// that never matches.
package globs

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// MaxExpansions is the most patterns a brace expansion may produce (a count of patterns).
const MaxExpansions = 1000

// maxExpandDepth stands in for Python's RecursionError: a glob nested deeper is used unexpanded.
const maxExpandDepth = 900

// cacheSize bounds the compiled globs kept (a count; the cache is dropped whole when full).
const cacheSize = 4096

// Matcher is a compiled glob. The zero value never matches.
type Matcher struct{ re *regexp.Regexp }

// Never reports whether the glob is invalid (it matches nothing).
func (m Matcher) Never() bool { return m.re == nil }

// Match reports whether relpath ('/'-separated, relative to the project root) matches.
func (m Matcher) Match(relpath string) bool {
	return m.re != nil && validPath(relpath) && m.re.MatchString(relpath)
}

var (
	cacheMu sync.Mutex
	cache   = map[string]Matcher{}
)

// Compile returns the Matcher of glob; a Matcher that never matches for an invalid glob. It never
// panics.
func Compile(glob string) (m Matcher) {
	cacheMu.Lock()
	cached, ok := cache[glob]
	cacheMu.Unlock()
	if ok {
		return cached
	}
	defer func() {
		if r := recover(); r != nil { // a broken glob matches nothing, it never breaks a hook
			m = Matcher{}
		}
	}()
	m = build(glob)
	cacheMu.Lock()
	if len(cache) >= cacheSize {
		cache = map[string]Matcher{}
	}
	cache[glob] = m
	cacheMu.Unlock()
	return m
}

// Matches reports whether relpath matches glob.
func Matches(glob, relpath string) bool {
	if !validPath(relpath) {
		return false
	}
	return Compile(glob).Match(relpath)
}

func validPath(relpath string) bool {
	if relpath == "" || strings.HasPrefix(relpath, "/") {
		return false
	}
	for _, seg := range strings.Split(relpath, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func build(glob string) Matcher {
	patterns, ok := expand([]rune(glob), 0)
	if !ok {
		patterns = [][]rune{[]rune(strings.NewReplacer("{", `\{`, "}", `\}`).Replace(glob))}
	}
	var alternatives []string
	for _, p := range patterns {
		if t, ok := translate(p); ok {
			alternatives = append(alternatives, t)
		}
	}
	if len(alternatives) == 0 {
		return Matcher{}
	}
	re, err := regexp.Compile(`(?s)\A(?:` + strings.Join(alternatives, "|") + `)\z`)
	if err != nil {
		return Matcher{}
	}
	return Matcher{re: re}
}

// closingBrace is the index of the "}" closing the "{" at start, when the group has a top-level
// comma; -1 otherwise.
func closingBrace(glob []rune, start int) int {
	depth, comma := 0, false
	for i := start; i < len(glob); i++ {
		switch glob[i] {
		case '\\':
			i++
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				if comma {
					return i
				}
				return -1
			}
		case ',':
			if depth == 1 {
				comma = true
			}
		}
	}
	return -1
}

func splitAlternatives(body []rune) [][]rune {
	var parts [][]rune
	var cur []rune
	depth := 0
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c == '\\' && i+1 < len(body) {
			cur = append(cur, body[i], body[i+1])
			i++
			continue
		}
		switch c {
		case '{':
			depth++
		case '}':
			depth--
		}
		if c == ',' && depth == 0 {
			parts = append(parts, cur)
			cur = nil
		} else {
			cur = append(cur, c)
		}
	}
	return append(parts, cur)
}

// expand is the brace expansion; ok is false past MaxExpansions patterns (or a nesting deeper
// than maxExpandDepth).
func expand(glob []rune, depth int) (out [][]rune, ok bool) {
	if depth > maxExpandDepth {
		return nil, false
	}
	for i := 0; i < len(glob); i++ {
		switch glob[i] {
		case '\\':
			i++
		case '{':
			closeAt := closingBrace(glob, i)
			if closeAt < 0 {
				continue
			}
			head, tail := glob[:i], glob[closeAt+1:]
			var result [][]rune
			for _, alt := range splitAlternatives(glob[i+1 : closeAt]) {
				joined := make([]rune, 0, len(head)+len(alt)+len(tail))
				joined = append(append(append(joined, head...), alt...), tail...)
				sub, ok := expand(joined, depth+1)
				if !ok {
					return nil, false
				}
				for _, e := range sub {
					result = append(result, e)
					if len(result) > MaxExpansions {
						return nil, false
					}
				}
			}
			return result, true
		}
	}
	return [][]rune{glob}, true
}

type runeRange struct{ lo, hi rune }

func lit(r rune) string { return fmt.Sprintf(`\x{%x}`, r) }

// bracket is the regexp class and the index after "]" for the "[" at start; ok is false when it
// opens none.
func bracket(seg []rune, start int) (class string, next int, ok bool) {
	i := start + 1
	negate := i < len(seg) && (seg[i] == '!' || seg[i] == '^')
	if negate {
		i++
	}
	var members []runeRange
	first := true
	for i < len(seg) {
		c := seg[i]
		if c == ']' && !first {
			return class0(members, negate), i + 1, true
		}
		if c == '\\' && i+1 < len(seg) {
			i++
			c = seg[i]
		}
		if (c != ']' || first) && i+2 < len(seg) && seg[i+1] == '-' && seg[i+2] != ']' {
			low, high := c, seg[i+2]
			if low > high {
				return "", 0, false
			}
			members = append(members, runeRange{low, high})
			i += 3
		} else {
			members = append(members, runeRange{c, c})
			i++
		}
		first = false
	}
	return "", 0, false
}

// class0 builds the class of the members, never holding "/": a negated class lists it, a plain
// class has it cut out of every range.
func class0(members []runeRange, negate bool) string {
	var b strings.Builder
	if negate {
		b.WriteString("[^/")
		for _, m := range members {
			b.WriteString(lit(m.lo) + "-" + lit(m.hi))
		}
		b.WriteString("]")
		return b.String()
	}
	found := false
	b.WriteString("[")
	for _, m := range members {
		for _, r := range cutSlash(m) {
			b.WriteString(lit(r.lo) + "-" + lit(r.hi))
			found = true
		}
	}
	if !found {
		return `[^\x{0}-\x{10ffff}]` // an empty class: matches nothing
	}
	b.WriteString("]")
	return b.String()
}

func cutSlash(m runeRange) []runeRange {
	if m.lo > '/' || m.hi < '/' {
		return []runeRange{m}
	}
	var out []runeRange
	if m.lo < '/' {
		out = append(out, runeRange{m.lo, '/' - 1})
	}
	if m.hi > '/' {
		out = append(out, runeRange{'/' + 1, m.hi})
	}
	return out
}

func segment(seg []rune) (string, bool) {
	var out strings.Builder
	for i := 0; i < len(seg); {
		c := seg[i]
		switch {
		case c == '*':
			out.WriteString("[^/]*")
		case c == '?':
			out.WriteString("[^/]")
		case c == '[':
			class, next, ok := bracket(seg, i)
			if !ok {
				return "", false
			}
			out.WriteString(class)
			i = next
			continue
		case c == '\\' && i+1 < len(seg):
			i++
			out.WriteString(regexp.QuoteMeta(string(seg[i])))
		default:
			out.WriteString(regexp.QuoteMeta(string(c)))
		}
		i++
	}
	return out.String(), true
}

func translate(glob []rune) (string, bool) {
	s := string(glob)
	if s == "" || s == "/" {
		return "", false
	}
	if strings.HasPrefix(s, "/") {
		s = s[1:]
	} else if !strings.Contains(s, "/") {
		s = "**/" + s
	}
	segs := strings.Split(s, "/")
	for _, seg := range segs {
		if seg == ".." {
			return "", false
		}
	}
	var out strings.Builder
	separator := false
	for i, seg := range segs {
		last := i == len(segs)-1
		if seg == "**" {
			if last {
				if separator {
					out.WriteString("(?:/.*)?")
				} else {
					out.WriteString(".*")
				}
			} else {
				if separator {
					out.WriteString("/(?:[^/]+/)*")
				} else {
					out.WriteString("(?:[^/]+/)*")
				}
				separator = false
				continue
			}
		} else {
			t, ok := segment([]rune(seg))
			if !ok {
				return "", false
			}
			if separator {
				out.WriteString("/")
			}
			out.WriteString(t)
		}
		separator = true
	}
	return out.String(), true
}
