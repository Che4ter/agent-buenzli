// Package ruleids reads playbook rule lines (`- **ID** text`) and knows the registered id prefixes.
// It is core code: it names no stack and imports nothing under stacks/.
package ruleids

import (
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
)

// Line is one rule line of a rules file.
type Line struct {
	ID      string   // e.g. "ECTO-11"
	Prefix  string   // e.g. "ECTO"
	Text    string   // the line after the bold id, whitespace collapsed, trimmed
	Retired bool     // Text starts with "Retired:"
	See     []string // ids after the word "see" in a retired line, in order
	No      int      // 1-based line number
	// Body is the rest of the list item, one entry per non-blank line, whitespace collapsed: the
	// lines indented deeper than the bullet (sub-bullets, indented paragraphs and fences, blank
	// lines between them allowed) and lazy continuation lines (unindented text right after the
	// item, no blank line between). A heading, another list item at the bullet's indent or less, a
	// fence at that indent, or unindented text after a blank line ends the item. Nil for a
	// one-line item.
	Body []string
	End  int // 1-based number of the item's last line (its last body line; No for a one-line item)
}

// Item is the whole list item: Text, then each Body line, joined by line breaks.
func (l Line) Item() string {
	return strings.Join(append([]string{l.Text}, l.Body...), "\n")
}

// replacesRe is the annotation of a project's own rule that replaces others; group 1 is what is
// between "replaces" and the parenthesis.
var replacesRe = regexp.MustCompile(`\*\(replaces\s+([^()]+)\)\*`)

// Replaces returns what the item says it replaces, `*(replaces KT-01, KT-02)*`: the parts between
// the commas as written, so that a caller can name one that is no id. Code and comments hold no annotation.
func (l Line) Replaces() []string {
	text := []string{l.Text}
	var fence fenceRun
	for _, line := range l.Body {
		switch {
		case fence.n > 0:
			if fence.closedBy(line) {
				fence = fenceRun{}
			}
		case openFence(line).n > 0:
			fence = openFence(line)
		default:
			text = append(text, line)
		}
	}
	var out []string
	for _, m := range replacesRe.FindAllStringSubmatch(mdscan.DropCodeSpans(mdscan.DropComments(strings.Join(text, "\n"))), -1) {
		for part := range strings.SplitSeq(m[1], ",") {
			if part = collapse(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

// prefixes maps each registered rule-id prefix to its stack ("core" for core prefixes). It is
// hand-kept and equals the second column of core/id-prefixes.txt (a test pins that).
var prefixes = map[string]string{
	"WRITE": "core", "TIME": "core", "INPUT": "core", "SPEC": "core", "FS": "core", "SUPPLY": "core", "STRUCT": "core",
	"LV": "elixir", "ECTO": "elixir", "FP": "elixir", "OTP": "elixir", "UNSAFE": "elixir",
	"TEST": "elixir", "CFG": "elixir", "WEB": "elixir", "SEC": "elixir", "OBAN": "elixir",
	"PUB": "elixir", "MIG": "elixir", "TOOL": "elixir", "I18N": "elixir", "JS": "elixir",
	"A11Y": "elixir", "PING": "elixir", "PAY": "elixir", "ELX": "elixir", "AUTHGEN": "elixir",
	"KT": "android", "KTCORO": "android", "KTTEST": "android", "AND": "android", "ANDUI": "android",
	"ANDA11Y": "android", "ANDDATA": "android", "ANDARCH": "android", "ANDSEC": "android", "GRADLE": "android",
	"GO": "go", "GOERR": "go", "GOCONC": "go", "GOTEST": "go", "GODEP": "go", "GOSEC": "go", "GODESIGN": "go",
	"RS": "rust", "RSERR": "rust", "RSASYNC": "rust", "RSTEST": "rust", "RSDEP": "rust", "RSSEC": "rust", "RSDESIGN": "rust", "ICED": "rust",
}

// Registered reports whether prefix is a registered rule-id prefix.
func Registered(prefix string) bool {
	_, ok := prefixes[prefix]
	return ok
}

// StackOf returns the stack of a registered prefix, or "" for an unregistered one.
func StackOf(prefix string) string { return prefixes[prefix] }

var (
	lineRe = regexp.MustCompile(`^\s*[-*]\s+\*\*([A-Z][A-Z0-9]*-[0-9]{2,3})\*\*\s*(.*)$`)
	idRe   = regexp.MustCompile(`\b[A-Z][A-Z0-9]*-[0-9]{2,3}\b`)
	seeRe  = regexp.MustCompile(`(?i)\bsee\b`)
)

// Parse returns the rule lines of text, each with the body of its list item. CRLF and a leading
// BOM read like LF; lines inside fenced code blocks (``` or ~~~) and inside an HTML comment
// that begins a line are no rule lines (a
// fence inside an item's body is part of that body). A fence closes as CommonMark says: the same character, at
// least as many, nothing after it but blanks. A fence inside an item's body also ends with the
// item: the first non-blank line at the bullet's indent or less closes it and the item (an
// unclosed body fence never runs to the end of the file).
func Parse(text string) []Line {
	text = strings.TrimPrefix(text, "\xef\xbb\xbf")
	var out []Line
	var fence fenceRun // the open fence; zero outside one
	fenceInBody := false
	cur := -1      // index in out of the open item, -1 for none
	curIndent := 0 // indent width of the open item's bullet
	afterBlank := false
	lastFull := 0     // the last non-blank line of a body fence
	comment := 0      // the line of the open HTML comment's end; 0 outside one
	unclosed := false // no comment ends from here on
	lines := strings.Split(text, "\n")
	for i, raw := range lines {
		raw = strings.TrimSuffix(raw, "\r")
		trimmed := strings.TrimSpace(raw)
		ind := indentWidth(raw)
		if fence.n > 0 && fenceInBody && trimmed != "" && ind <= curIndent {
			// the item ends here, and its unclosed fence with it, at its last non-blank line; the
			// line is read afresh
			out[cur].End = lastFull
			fence, fenceInBody, cur, afterBlank = fenceRun{}, false, -1, false
		}
		if fence.n > 0 { // inside a fence
			if fenceInBody {
				if trimmed != "" { // Body holds non-blank lines only; End still moves past a blank one
					out[cur].Body = append(out[cur].Body, collapse(trimmed))
					lastFull = i + 1
				}
				out[cur].End = i + 1
			}
			if fence.closedBy(trimmed) {
				fence, fenceInBody = fenceRun{}, false
			}
			continue
		}
		if i >= comment && !unclosed && strings.HasPrefix(trimmed, "<!--") {
			comment = commentEnd(lines, i)
			unclosed = comment == 0
			if cur >= 0 && (ind <= curIndent || leaves(lines[i+1:max(i+1, comment)], curIndent)) {
				cur = -1 // before the comment, which stays whole
			}
		}
		if i < comment { // in a comment, which belongs to the item it is indented below
			if cur >= 0 {
				out[cur].End = i + 1
				if trimmed != "" {
					out[cur].Body = append(out[cur].Body, collapse(trimmed))
				}
			}
			afterBlank = false
			continue
		}
		if m := openFence(trimmed); m.n > 0 {
			fence = m
			if cur >= 0 && ind > curIndent {
				fenceInBody = true
				out[cur].Body, out[cur].End, lastFull = append(out[cur].Body, collapse(trimmed)), i+1, i+1
				afterBlank = false
			} else {
				cur = -1
			}
			continue
		}
		if trimmed == "" {
			afterBlank = true
			continue
		}
		m := lineRe.FindStringSubmatch(raw)
		if cur >= 0 && m == nil {
			switch {
			case ind > curIndent:
				out[cur].Body, out[cur].End = append(out[cur].Body, collapse(trimmed)), i+1
				afterBlank = false
				continue
			case !afterBlank && !blockStart(trimmed):
				out[cur].Body, out[cur].End = append(out[cur].Body, collapse(trimmed)), i+1
				continue
			}
		}
		cur = -1
		afterBlank = false
		if m == nil {
			continue
		}
		out = append(out, ruleLine(m[1], m[2], i+1))
		cur, curIndent = len(out)-1, ind
	}
	return out
}

// leaves reports whether the rest of a comment has a line at the indent of the item's bullet or less, other
// than the comment's end: the comment then belongs to more than the item.
func leaves(rest []string, indent int) bool {
	return slices.ContainsFunc(rest, func(l string) bool {
		trimmed := strings.TrimSpace(l)
		return trimmed != "" && !strings.HasPrefix(trimmed, "-->") && indentWidth(l) <= indent
	})
}

// commentEnd is the number of the line on which the comment ends that line i (from 0) begins with. One that
// is never closed is text: then it is 0.
func commentEnd(lines []string, i int) int {
	_, first, _ := strings.Cut(lines[i], "<!--")
	if strings.Contains(first, "-->") {
		return i + 1
	}
	for n := i + 1; n < len(lines); n++ {
		if strings.Contains(lines[n], "-->") {
			return n + 1
		}
	}
	return 0
}

// ruleLine is the rule line of id with the item text rest at line no; a text that starts with
// "Retired:" marks it retired, and the ids after its "see" are its successors. A note of Annotate is no
// part of the text.
func ruleLine(id, rest string, no int) Line {
	l := Line{
		ID:     id,
		Prefix: id[:strings.LastIndex(id, "-")],
		Text:   noteRe.ReplaceAllString(collapse(rest), ""),
		No:     no,
		End:    no,
	}
	if strings.HasPrefix(l.Text, "Retired:") {
		l.Retired = true
		if loc := seeRe.FindStringIndex(l.Text); loc != nil {
			l.See = idRe.FindAllString(l.Text[loc[1]:], -1)
		}
	}
	return l
}

var listRe = regexp.MustCompile(`^\s*([-*+]|[0-9]+[.)])(\s|$)`)

// blockStart reports whether a trimmed line starts a block that ends a list item when it follows
// without indent: a heading, a list item or a comment.
func blockStart(trimmed string) bool {
	return strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "<!--") || listRe.MatchString(trimmed)
}

// indentWidth is the width of the leading white space, a tab counting to the next multiple of 4.
func indentWidth(raw string) int {
	w := 0
	for _, r := range raw {
		switch r {
		case ' ':
			w++
		case '\t':
			w += 4 - w%4
		default:
			return w
		}
	}
	return w
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

// fenceRun is the marker of an open fence: its character and how many of it; n 0 for none.
type fenceRun struct {
	char byte
	n    int
}

// openFence returns the fence a trimmed line opens: three or more ` or ~ (an info string may
// follow; a backtick fence's info string holds no backtick), else the zero fenceRun.
func openFence(trimmed string) fenceRun {
	if trimmed == "" || (trimmed[0] != '`' && trimmed[0] != '~') {
		return fenceRun{}
	}
	run := fenceRun{char: trimmed[0]}
	for run.n < len(trimmed) && trimmed[run.n] == run.char {
		run.n++
	}
	if run.n < 3 || (run.char == '`' && strings.ContainsRune(trimmed[run.n:], '`')) {
		return fenceRun{}
	}
	return run
}

// closedBy reports whether a trimmed line closes the fence f: the same character, at least f.n of
// it, and nothing else.
func (f fenceRun) closedBy(trimmed string) bool {
	m := openFence(trimmed)
	return m.char == f.char && m.n >= f.n && strings.TrimSpace(trimmed[m.n:]) == ""
}
