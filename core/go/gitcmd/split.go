package gitcmd

import (
	"regexp"
	"strings"
)

// operator is what ends a command.
type operator int

const (
	opEnd        operator = iota // `;`, a newline or the end of the text
	opAnd                        // `&&`
	opOr                         // `||`
	opPipe                       // `|` or `|&`
	opBackground                 // `&`
)

// word is one word of a command with its quotes and backslashes resolved.
type word struct {
	text    string
	expands bool // holds an unquoted or double-quoted `$` or backtick, or an unquoted glob, brace or leading `~`
	parens  bool // holds an unquoted `()`
}

// segment is one simple command: its words without the redirections, and the operator after it.
type segment struct {
	words []word
	op    operator
}

// Patterns of redirections: what may stand before the `<` or `>` of one (a file descriptor or `&`),
// and one with no target in the same word (`>`, `2>>`, `&>`).
var (
	redirectStart    = regexp.MustCompile(`^(?:[0-9]+|&)?$`)
	redirectOperator = regexp.MustCompile(`^(?:[0-9]+|&)?(?:<|>|>>|<<|<<<|<>|>&|<&)$`)
)

// lexer reads the commands of s, or of one `( … )` in it.
type lexer struct {
	s        string
	closers  []int // closers(s)
	segs     []segment
	words    []word
	cur      []byte
	inWord   bool
	quoted   bool // the current word holds a quote or backslash
	expands  bool // see word
	parens   bool // see word
	arith    bool // reads an arithmetic expression, where `<<` is a shift
	redirect bool // the current word is a redirection
	target   bool // the next word is the target of a redirection
	heredocs []heredoc
	hasCase  bool // a word is an unquoted `case`
}

// heredoc is a `<<` whose body starts after the current line.
type heredoc struct {
	end  string
	tabs bool // `<<-`: leading tabs do not count
}

// split tokenizes command into its simple commands. Quotes (single, double, `$'…'`) and backslash
// are resolved; an unterminated quote runs to the end; a `#` at the start of a word begins a comment
// to the end of the line; `( … )`, `$( … )`, `${ … }` and backticks are part of one word, whose text
// holds only their first character; heredoc bodies are left out. A `)` without its `(` ends the
// reading and drops the command it stands in: what it closes is not known.
func split(command string) []segment {
	l := lexer{s: command, closers: closers(command)}
	l.read(0)
	return l.segs
}

// read reads commands from i to the `)` that ends them and returns its index, or len(s) without one.
func (l *lexer) read(i int) int {
	s := l.s
	for ; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ')':
			return i
		case c == '\\':
			if i+1 >= len(s) {
				continue
			}
			i++
			if s[i] == '\n' { // line continuation
				continue
			}
			l.quote()
			l.add(s[i : i+1])
		case c == '\'':
			l.quote()
			end := closing(s, i)
			l.add(s[i+1 : end])
			i = end
		case c == '"':
			i = l.doubleQuote(i)
		case strings.HasPrefix(s[i:], "$'"):
			l.expand("$")
			i = closingEscaped(s, i+1)
		case c == '$' || c == '`':
			l.expand(s[i : i+1])
			i = l.expansion(i)
		case c == '(':
			end := l.paren(i)
			if strings.TrimSpace(s[i+1:end]) == "" {
				l.expand("()") // after a name: a function definition
				l.parens = true
			} else {
				l.expand("(")
			}
			i = end
		case c == ' ' || c == '\t' || c == '\r':
			l.endWord()
		case c == '&' && i+1 < len(s) && s[i+1] == '>': // &>out
			l.endWord()
			l.add("&")
		case c == '&' && i > 0 && (s[i-1] == '>' || s[i-1] == '<'): // 2>&1, >&2, <&0
			l.add("&")
		case c == '<' || c == '>':
			i += l.angle(s[i:]) - 1
		case c == '\n':
			l.endSegment(opEnd)
			i = l.skipHeredocs(i)
		case c == ';':
			l.endSegment(opEnd)
		case c == '|' || c == '&':
			op := opPipe
			switch {
			case i+1 < len(s) && s[i+1] == c:
				i++
				op = opAnd
				if c == '|' {
					op = opOr
				}
			case c == '&':
				op = opBackground
			}
			l.endSegment(op)
		case c == '#' && !l.inWord:
			for i+1 < len(s) && s[i+1] != '\n' {
				i++
			}
		case strings.IndexByte("*?[{", c) >= 0 || c == '~' && !l.inWord:
			l.expand(s[i : i+1])
		default:
			l.add(s[i : i+1])
		}
	}
	l.endSegment(opEnd)
	return len(s)
}

// doubleQuote reads the double-quoted text that starts at i and returns the index of its closing
// quote, or one not below len(s) without it.
func (l *lexer) doubleQuote(i int) int {
	s := l.s
	l.quote()
	for i++; i < len(s) && s[i] != '"'; i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && isDQEscape(s[i+1]):
			i++
			l.add(s[i : i+1])
		case s[i] == '$' || s[i] == '`':
			l.expand(s[i : i+1])
			i = l.expansion(i)
		default:
			l.add(s[i : i+1])
		}
	}
	return i
}

// expansion returns the index of the last character of the `$( … )`, `${ … }` or backticks that
// start at i, one not below len(s) when they do not end, or i for another `$`.
func (l *lexer) expansion(i int) int {
	switch rest := l.s[i:]; {
	case rest[0] == '`':
		return closingEscaped(l.s, i)
	case strings.HasPrefix(rest, "$("):
		return l.paren(i + 1)
	case strings.HasPrefix(rest, "${"):
		return l.brace(i + 1)
	}
	return i
}

// paren returns the index of the `)` that closes the `(` at i, or len(s) when there is none or a
// `case` inside makes it unclear, since a pattern ends with `)` too.
func (l *lexer) paren(i int) int {
	// A `$(` starts commands again, also inside arithmetic.
	arith := l.arithmetic(i) || l.arith && l.s[i-1] != '$'
	sub := lexer{s: l.s, closers: l.closers, heredocs: l.heredocs, arith: arith}
	end := sub.read(i + 1)
	if sub.hasCase {
		return len(l.s)
	}
	l.heredocs = sub.heredocs // the body of a heredoc may start after the `)`
	return end
}

// arithmetic reports whether the `(` at i is the second of a `((` that closes with `))`.
func (l *lexer) arithmetic(i int) bool {
	return i > 0 && l.s[i-1] == '(' && strings.HasPrefix(l.s[l.closers[i]:], "))")
}

// closers is, for the index of each `(` of s, the index of the `)` that closes it, or len(s)
// without one. Parentheses are counted without regard to quotes.
func closers(s string) []int {
	out := make([]int, len(s))
	var open []int
	for i := range len(s) {
		switch s[i] {
		case '(':
			out[i] = len(s)
			open = append(open, i)
		case ')':
			if len(open) > 0 {
				out[open[len(open)-1]] = i
				open = open[:len(open)-1]
			}
		}
	}
	return out
}

// brace returns the index of the `}` that closes the `{` of a `${` at i, or one not below
// len(s) without it.
func (l *lexer) brace(i int) int {
	for i++; i < len(l.s) && l.s[i] != '}'; i++ {
		switch l.s[i] {
		case '\\':
			i++
		case '\'':
			i = closing(l.s, i)
		case '"':
			i = l.doubleQuote(i)
		case '$', '`':
			i = l.expansion(i)
		}
	}
	return i
}

// add appends text to the current word.
func (l *lexer) add(text string) { l.cur, l.inWord = append(l.cur, text...), true }

// expand appends text that the shell expands to the current word.
func (l *lexer) expand(text string) {
	l.add(text)
	l.expands = true
}

// quote marks the current word as begun and quoted.
func (l *lexer) quote() { l.inWord, l.quoted = true, true }

// endWord ends the current word; a redirection and its target are dropped.
func (l *lexer) endWord() {
	switch {
	case !l.inWord:
		return
	case l.redirect:
		l.target = redirectOperator.Match(l.cur)
	case l.target:
		l.target = false
	default:
		l.hasCase = l.hasCase || !l.quoted && string(l.cur) == "case"
		l.words = append(l.words, word{text: string(l.cur), expands: l.expands, parens: l.parens})
	}
	l.cur, l.inWord, l.quoted = l.cur[:0], false, false
	l.expands, l.parens, l.redirect = false, false, false
}

// endSegment ends the current command with op; without words there is none, and op separates
// nothing.
func (l *lexer) endSegment(op operator) {
	l.endWord()
	if len(l.words) > 0 {
		l.segs = append(l.segs, segment{words: l.words, op: op})
	}
	l.words = nil
}

// angle reads the `<` or `>` that starts s and returns the number of bytes read.
func (l *lexer) angle(s string) int {
	if !l.redirect {
		if l.quoted || !redirectStart.Match(l.cur) {
			l.endWord() // `x>out` is the word x and a redirection
		}
		l.redirect = true
	}
	switch {
	case strings.HasPrefix(s, "<<<"):
		l.add("<<<")
		return 3
	case strings.HasPrefix(s, "<<") && l.arith:
		l.add("<<")
		return 2
	case strings.HasPrefix(s, "<<"):
		return l.heredoc(s)
	}
	l.add(s[:1])
	return 1
}

// heredoc reads the `<<` that starts s with its delimiter and returns the number of bytes read.
func (l *lexer) heredoc(s string) int {
	i := len("<<")
	var h heredoc
	if i < len(s) && s[i] == '-' {
		h.tabs = true
		i++
	}
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	var end []byte
	for ; i < len(s) && strings.IndexByte(" \t\n;|&<>()", s[i]) < 0; i++ {
		switch s[i] {
		case '\'', '"':
			stop := closing(s, i)
			end = append(end, s[i+1:stop]...)
			i = stop
		case '\\':
		default:
			end = append(end, s[i])
		}
	}
	h.end = string(end)
	l.heredocs = append(l.heredocs, h)
	l.add("<<" + h.end + " ") // the blank: a redirection that has its target
	l.endWord()
	return i
}

// skipHeredocs returns the index of the newline that ends the heredoc bodies which start after the
// newline at i; a body without its end line runs to the end of s.
func (l *lexer) skipHeredocs(i int) int {
	s := l.s
	for _, h := range l.heredocs {
		for i < len(s) {
			line, _, _ := strings.Cut(s[i+1:], "\n")
			i += 1 + len(line)
			if h.tabs {
				line = strings.TrimLeft(line, "\t")
			}
			if line == h.end {
				break
			}
		}
	}
	l.heredocs = nil
	return i
}

func isDQEscape(c byte) bool { return c == '\\' || c == '"' || c == '$' || c == '`' }

// closing returns the index of the next quote like the one at i, or len(s) without one.
func closing(s string, i int) int {
	if n := strings.IndexByte(s[i+1:], s[i]); n >= 0 {
		return i + 1 + n
	}
	return len(s)
}

// closingEscaped is closing where a backslash takes the next character's meaning away.
func closingEscaped(s string, i int) int {
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case s[i]:
			return j
		}
	}
	return len(s)
}
