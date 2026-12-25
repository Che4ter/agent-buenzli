package tomlfile

import (
	"errors"
	"strings"
)

// limits are the bounds of one scan.
type limits struct{ depth, arrays, cost int }

// usage is what a scan counted: the parts of the deepest key, the most arrays open inside each other
// and the estimated cost of the key names in bytes.
type usage struct{ depth, arrays, cost int }

// errUnreadable ends a scan at text that is not TOML; the library reports it.
var errUnreadable = errors.New("not TOML")

// keyPath is a full key name: its number of parts and the bytes of their text.
type keyPath struct{ parts, bytes int }

// frame is an open array or inline table and the key it is the value of.
type frame struct {
	key   keyPath
	array bool
}

// scanner reads TOML text once, from left to right. Up to the first error in the text it sees the
// same keys, tables and arrays as the library; after it, what it sees does not matter, because the
// library stops there.
type scanner struct {
	text  string
	pos   int
	lim   limits
	table keyPath // the last [table] or [[table]] header
	open  []frame
	used  usage

	arrays int // the arrays in open
}

// scan counts what decoding text would use and stops with a *DepthError or *CostError at the first
// bound of lim it passes. Text that is not TOML ends the scan without an error.
func scan(text string, lim limits) (usage, error) {
	for _, bom := range []string{"\xff\xfe", "\xfe\xff", "\xef\xbb\xbf"} { // the library drops one of them
		if rest, ok := strings.CutPrefix(text, bom); ok {
			text = rest
			break
		}
	}
	s := &scanner{text: text, lim: lim}
	for {
		s.skip(" \t\r\n,")
		if s.pos >= len(s.text) {
			break
		}
		if err := s.item(); errors.Is(err, errUnreadable) {
			break
		} else if err != nil {
			return s.used, err
		}
	}
	return s.used, nil
}

// item reads a comment, a table header, a key with the start of its value, an array element or the
// end of an array or inline table.
func (s *scanner) item() error {
	c := s.text[s.pos]
	if c == '#' {
		s.skipTo("\n")
		return nil
	}
	if len(s.open) == 0 {
		if c == '[' {
			return s.header()
		}
		return s.keyValue(s.table)
	}
	in := s.open[len(s.open)-1]
	switch {
	case in.array && c == ']':
		s.arrays--
	case !in.array && c == '}':
	case in.array:
		return s.value(in.key)
	default:
		return s.keyValue(in.key)
	}
	s.open = s.open[:len(s.open)-1]
	s.pos++
	return nil
}

// header reads [a.b] or [[a.b]].
func (s *scanner) header() error {
	brackets := 1
	if strings.HasPrefix(s.text[s.pos:], "[[") {
		brackets = 2
	}
	s.pos += brackets
	key, err := s.key(keyPath{}, ']')
	if err != nil {
		return err
	}
	s.table = key
	s.pos += brackets - 1
	return nil
}

// keyValue reads a key below parent, the = and the start of the value.
func (s *scanner) keyValue(parent keyPath) error {
	key, err := s.key(parent, '=')
	if err != nil {
		return err
	}
	s.skip(" \t")
	return s.value(key)
}

// key reads the parts of a key below parent and the byte end after them.
func (s *scanner) key(parent keyPath, end byte) (keyPath, error) {
	key := parent
	for {
		s.skip(" \t")
		start := s.pos
		if c := s.peek(); c == '"' || c == '\'' {
			if err := s.line(c); err != nil {
				return key, err
			}
		} else if s.skip(bareKey); s.pos == start {
			return key, errUnreadable
		}
		key.parts++
		key.bytes += s.pos - start
		s.used.depth = max(s.used.depth, key.parts)
		if key.parts > s.lim.depth {
			return key, &DepthError{Line: s.lineNumber(), Limit: s.lim.depth}
		}
		if err := s.charge(key); err != nil {
			return key, err
		}
		s.skip(" \t")
		c := s.peek()
		s.pos++
		switch c {
		case '.':
		case end:
			return key, nil
		default:
			return key, errUnreadable
		}
	}
}

// bareKey are the bytes of a key part without quotes.
const bareKey = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-"

// value reads a string or another scalar of key, or opens its array or inline table.
func (s *scanner) value(key keyPath) error {
	switch c := s.peek(); c {
	case '"', '\'':
		if rest := s.text[s.pos:]; strings.HasPrefix(rest, `"""`) || strings.HasPrefix(rest, "'''") {
			return s.multiline(c)
		}
		return s.line(c)
	case '[', '{':
		if c == '[' {
			s.arrays++
			s.used.arrays = max(s.used.arrays, s.arrays)
			if s.arrays > s.lim.arrays {
				return &DepthError{Line: s.lineNumber(), Limit: s.lim.arrays, Arrays: true}
			}
		}
		s.open = append(s.open, frame{key: key, array: c == '['})
		s.pos++
		return s.charge(key)
	}
	start := s.pos
	if s.skipTo(",]}#\n"); s.pos == start {
		return errUnreadable
	}
	return nil
}

// line reads a string on one line, from its opening quote on.
func (s *scanner) line(quote byte) error {
	for s.pos++; s.pos < len(s.text); s.pos++ {
		switch c := s.text[s.pos]; {
		case c == quote:
			s.pos++
			return nil
		case c == '\n':
			return errUnreadable
		case c == '\\' && quote == '"':
			s.pos++
		}
	}
	return errUnreadable
}

// multiline reads a string in three quotes, from its opening quotes on. It ends with a run of three
// or more quotes: those before the last three belong to the string.
func (s *scanner) multiline(quote byte) error {
	s.pos += 3
	for s.pos < len(s.text) {
		switch c := s.text[s.pos]; {
		case c == quote:
			start := s.pos
			for s.peek() == quote {
				s.pos++
			}
			if s.pos-start >= 3 {
				return nil
			}
		case c == '\\' && quote == '"':
			s.pos += 2
		default:
			s.pos++
		}
	}
	return errUnreadable
}

// charge adds the memory the library allocates for one part of a key, one array or one inline table
// of key: it builds the full name again each time, more than once. The three factors are upper bounds
// of what was measured (TestCostCoversAllocation).
func (s *scanner) charge(key keyPath) error {
	s.used.cost += 500 + 80*key.parts + 20*key.bytes
	if s.used.cost > s.lim.cost {
		return &CostError{Line: s.lineNumber()}
	}
	return nil
}

// peek returns the next byte, 0 at the end of the text.
func (s *scanner) peek() byte {
	if s.pos >= len(s.text) {
		return 0
	}
	return s.text[s.pos]
}

// skip moves past the bytes of set.
func (s *scanner) skip(set string) {
	for s.pos < len(s.text) && strings.IndexByte(set, s.text[s.pos]) >= 0 {
		s.pos++
	}
}

// skipTo moves to the next byte of set or the end of the text.
func (s *scanner) skipTo(set string) {
	for s.pos < len(s.text) && strings.IndexByte(set, s.text[s.pos]) < 0 {
		s.pos++
	}
}

// lineNumber is the 1-based line of the next byte; the text must not have ended.
func (s *scanner) lineNumber() int {
	return 1 + strings.Count(s.text[:s.pos], "\n")
}
