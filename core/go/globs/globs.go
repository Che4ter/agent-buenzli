// Package globs matches path-scoped rule globs for harnesses without native path rules.
//
// Claude Code's own matcher is the reference (https://code.claude.com/docs/en/memory,
// "Path-specific rules", read 2026-12-12). A glob is matched against a '/'-separated path
// relative to the project root:
//   - A glob without "/" matches at any depth (`*.md`, `mix.exs`); a glob with a leading "/" is
//     anchored at the root (`/*.md`); every other glob is anchored at the root.
//   - `**` as a whole segment is zero or more segments; `*` and `?` never cross "/"; `[abc]`,
//     `[a-c]` and `[!abc]` (or `[^abc]`) are bracket expressions that never match "/" (as `*` and
//     `?`), a `[` that opens none makes the glob match nothing; `{a,b,*c}` expands (several
//     groups multiply, nesting works) within one budget (MaxExpansions, MaxExpansionBytes) that
//     the globs of one rule share under CompileRule, in order (Compile: the glob alone); a glob
//     without a brace group does not count against it, and a glob that would exceed what is left
//     is used unexpanded with literal braces; a brace without a top-level comma is literal; `\x` is a
//     literal x; every other character is literal.
//   - Dot files and dot folders match like any other name (OQ 55).
//   - A trailing `/**` also matches the folder path itself (`lib/**` on `lib`; OQ 59).
//   - A ".." segment in a glob never matches; a path that is empty, absolute, or holds an empty,
//     "." or ".." segment never matches.
//
// Go's regexp (RE2) has no lookahead: the `(?!/)[...]` form of a non-negated bracket becomes
// the class without "/" (a range spanning 0x2F is split in two), and an invalid glob is a Matcher
// that never matches.
package globs

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

// MaxExpansions is the most patterns the brace expansions of one rule may produce together (a
// count of patterns), as Claude Code bounds a rule's `paths` list.
const MaxExpansions = 1000

// MaxExpansionBytes is the most the patterns of those expansions may hold together (a count of
// bytes, UTF-8), Claude Code's second bound of the same budget.
const MaxExpansionBytes = 4 * 1024 * 1024

// maxExpandDepth bounds the expansion: a glob nested deeper is used unexpanded.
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

// budget is what a brace expansion may produce: patterns and their bytes.
type budget struct{ patterns, bytes int }

var full = budget{MaxExpansions, MaxExpansionBytes}

func (b budget) fits(in budget) bool { return b.patterns <= in.patterns && b.bytes <= in.bytes }

// compiled is a cache entry: the Matcher and what its expansion used (zero for a glob whose
// expansion does not fit the full budget, cached as its unexpanded form).
type compiled struct {
	m    Matcher
	used budget
}

var (
	cacheMu sync.Mutex
	cache   = map[string]compiled{}
)

// literalKey is the cache key of a glob's unexpanded form; NUL is never part of a glob.
func literalKey(glob string) string { return "\x00literal\x00" + glob }

func lookup(key string) (compiled, bool) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	c, ok := cache[key]
	return c, ok
}

func store(key string, c compiled) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if len(cache) >= cacheSize {
		cache = map[string]compiled{}
	}
	cache[key] = c
}

// Compile returns the Matcher of glob, expanded within the whole budget; a Matcher that never
// matches for an invalid glob. It never panics.
func Compile(glob string) Matcher { return compile(glob, nil) }

// compile is Compile; built, when not nil, counts the patterns its expansion produced.
func compile(glob string, built *int) Matcher {
	if c, ok := lookup(glob); ok {
		return c.m
	}
	return safely(func() Matcher {
		if c, ok := expanded(glob, full, built); ok {
			return c.m
		}
		m := unexpanded(glob)
		store(glob, compiled{m: m}) // no smaller budget fits it either
		return m
	})
}

// CompileRule returns the Matchers of the globs of one rule, in order, under one shared budget:
// each glob with a brace group uses what its expansion produced, and one that would exceed what
// is left is used unexpanded (later ones may still fit); a glob without a brace group does not
// count. It never expands more than the budget for one glob, and never panics.
func CompileRule(rule []string) []Matcher { return compileRule(rule, nil) }

// compileRule is CompileRule; built, when not nil, counts the patterns its expansions produced.
func compileRule(rule []string, built *int) []Matcher {
	left := full
	out := make([]Matcher, len(rule))
	for i, glob := range rule {
		out[i] = safely(func() Matcher {
			if !hasGroup([]rune(glob)) {
				return compile(glob, built)
			}
			c, ok := lookup(glob)
			switch {
			case ok && c.used.patterns > 0 && c.used.fits(left):
			case ok, left.patterns <= 0: // the expansion does not fit what is left
				return unexpanded(glob)
			default:
				if c, ok = expanded(glob, left, built); !ok {
					return unexpanded(glob)
				}
			}
			left.patterns -= c.used.patterns
			left.bytes -= c.used.bytes
			return c.m
		})
	}
	return out
}

// safely runs compile; a broken glob matches nothing, it never breaks a hook.
func safely(compile func() Matcher) (m Matcher) {
	defer func() {
		if r := recover(); r != nil {
			m = Matcher{}
		}
	}()
	return compile()
}

// expanded compiles glob with its brace expansion within room and caches it; false when the
// expansion does not fit. built, when not nil, counts the patterns expandN produced.
func expanded(glob string, room budget, built *int) (compiled, bool) {
	patterns, used, ok := expandN([]rune(glob), 0, room, built)
	if !ok {
		return compiled{}, false
	}
	c := compiled{m: build(patterns), used: used}
	store(glob, c)
	return c, true
}

// unexpanded is the Matcher of glob with its braces literal.
func unexpanded(glob string) Matcher {
	key := literalKey(glob)
	if c, ok := lookup(key); ok {
		return c.m
	}
	m := build([][]rune{literalBraces([]rune(glob))})
	store(key, compiled{m: m})
	return m
}

// literalBraces is glob with every brace that is not escaped yet escaped; an escape (`\x`) is
// kept as it is.
func literalBraces(glob []rune) []rune {
	out := make([]rune, 0, len(glob))
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; {
		case c == '\\' && i+1 < len(glob):
			out = append(out, c, glob[i+1])
			i++
		case c == '{' || c == '}':
			out = append(out, '\\', c)
		default:
			out = append(out, c)
		}
	}
	return out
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

func build(patterns [][]rune) Matcher {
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

// firstGroup is the first brace group of glob that expands (a "{" whose group has a top-level
// comma, and its "}"); -1, -1 when there is none. One pass over glob, so a glob of many unclosed
// braces costs its length, not its length squared.
func firstGroup(glob []rune) (open, closeAt int) {
	type frame struct {
		at    int
		comma bool
	}
	var stack []frame
	open, closeAt = -1, -1
	for i := 0; i < len(glob); i++ {
		switch glob[i] {
		case '\\':
			i++
		case '{':
			stack = append(stack, frame{at: i})
		case ',':
			if len(stack) > 0 {
				stack[len(stack)-1].comma = true
			}
		case '}':
			if len(stack) == 0 {
				continue
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top.comma && (open < 0 || top.at < open) {
				open, closeAt = top.at, i
			}
		}
	}
	return open, closeAt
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

// hasGroup reports whether glob holds a brace group that expands.
func hasGroup(glob []rune) bool {
	open, _ := firstGroup(glob)
	return open >= 0
}

func runeBytes(runes []rune) int {
	n := 0
	for _, r := range runes {
		n += utf8.RuneLen(r)
	}
	return n
}

// over is just above the whole budget: size saturates there.
var over = budget{MaxExpansions + 1, MaxExpansionBytes + 1}

func addSat(a, b, limit int) int { return min(a+b, limit) }

func mulSat(a, b, limit int) int {
	if a == 0 || b == 0 {
		return 0
	}
	if a > limit/b {
		return limit
	}
	return min(a*b, limit)
}

// size is what the brace expansion of glob produces (its patterns and their bytes together),
// counted without building it and saturated at over; false for a nesting deeper than
// maxExpandDepth. Each group multiplies: the patterns of head{alts}tail are those of the alts
// times those of the tail.
func size(glob []rune, depth int) (budget, bool) {
	if depth > maxExpandDepth {
		return budget{}, false
	}
	open, closeAt := firstGroup(glob)
	if open < 0 {
		return budget{1, runeBytes(glob)}, true
	}
	var group budget
	for _, alt := range splitAlternatives(glob[open+1 : closeAt]) {
		a, ok := size(alt, depth+1)
		if !ok {
			return budget{}, false
		}
		group = budget{addSat(group.patterns, a.patterns, over.patterns), addSat(group.bytes, a.bytes, over.bytes)}
	}
	tail, ok := size(glob[closeAt+1:], depth+1)
	if !ok {
		return budget{}, false
	}
	patterns := mulSat(group.patterns, tail.patterns, over.patterns)
	head := mulSat(runeBytes(glob[:open]), mulSat(group.patterns, tail.patterns, over.bytes), over.bytes)
	bytes := addSat(head, addSat(mulSat(group.bytes, tail.patterns, over.bytes), mulSat(tail.bytes, group.patterns, over.bytes), over.bytes), over.bytes)
	return budget{patterns, bytes}, true
}

// expandN is the brace expansion within room, and what it used; ok is false when it would exceed
// room (or nest deeper than maxExpandDepth). size decides that first, so an expansion that does
// not fit is never built; expandN still stops at room by itself. built, when not nil, counts each
// pattern produced, those of an expansion that fails later included.
func expandN(glob []rune, depth int, room budget, built *int) (out [][]rune, used budget, ok bool) {
	if depth == 0 {
		if need, ok := size(glob, 0); !ok || !need.fits(room) {
			return nil, budget{}, false
		}
	}
	if depth > maxExpandDepth {
		return nil, budget{}, false
	}
	open, closeAt := firstGroup(glob)
	if open < 0 {
		n := runeBytes(glob)
		if room.patterns < 1 || n > room.bytes {
			return nil, budget{}, false
		}
		if built != nil {
			*built++
		}
		return [][]rune{glob}, budget{1, n}, true
	}
	head, tail := glob[:open], glob[closeAt+1:]
	var result [][]rune
	for _, alt := range splitAlternatives(glob[open+1 : closeAt]) {
		joined := make([]rune, 0, len(head)+len(alt)+len(tail))
		joined = append(append(append(joined, head...), alt...), tail...)
		sub, subUsed, ok := expandN(joined, depth+1, budget{room.patterns - used.patterns, room.bytes - used.bytes}, built)
		if !ok {
			return nil, budget{}, false
		}
		result = append(result, sub...)
		used.patterns += subUsed.patterns
		used.bytes += subUsed.bytes
	}
	return result, used, true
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
