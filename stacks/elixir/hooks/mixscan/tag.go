package mixscan

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	optionKey = regexp.MustCompile(`^\s*([a-zA-Z_][a-zA-Z0-9_]*[?!]?):\s`)
	// tagLiteral is the option tag: with a plain string: no escape, no interpolation, no heredoc.
	tagLiteral = regexp.MustCompile(`^tag:\s+"([^"\\#\r\n]+)"`)
)

// Tag returns where raw holds the value of the option tag: of the dependency that opens at
// code[open] (raw and code are the texts of Join, open an offset of Dependencies), or why the
// dependency cannot be edited, worded to follow "the :buenzli_elixir dependency in <file> ".
func Tag(raw, code string, open int) (from, to int, reason string) {
	const unread = "is written in a form that is not read"
	end, ok := CloseOf(code, open)
	if !ok {
		return 0, 0, unread
	}
	args := split(code, part{open + 1, end - 1})
	if strings.TrimSpace(code[args[0].from:args[0].to]) != ":"+Dependency {
		return 0, 0, unread
	}
	var options []part
	for _, arg := range args[1:] {
		text := strings.TrimRight(code[arg.from:arg.to], " \t\n")
		// where the text starts; a blank arg is followed by a comma or the bracket that closes
		list := arg.from + len(text) - len(strings.TrimLeft(text, " \t\n"))
		if code[list] == '[' {
			if closed, ok := CloseOf(code, list); ok && closed == arg.from+len(text) {
				options = append(options, split(code, part{list + 1, closed - 1})...)
				continue
			}
		}
		options = append(options, arg)
	}
	tags := 0
	for _, o := range options {
		text := code[o.from:o.to]
		if strings.TrimSpace(text) == "" { // the version requirement, a comment, or the end after a last comma
			continue
		}
		key := optionKey.FindStringSubmatchIndex(text)
		if key == nil {
			return 0, 0, unread
		}
		switch name := text[key[2]:key[3]]; name {
		case "ref", "branch", "path":
			return 0, 0, "has the option " + name + ":, so it is not pinned by a release tag"
		case "tag":
			tags++
			value := tagLiteral.FindStringSubmatchIndex(raw[o.from+key[2] : o.to])
			if value == nil || strings.TrimSpace(text[key[1]:]) != "" {
				return 0, 0, "has a tag: that is not a plain string"
			}
			start := o.from + key[2]
			from, to = start+value[2], start+value[3]
		}
	}
	if tags != 1 {
		return 0, 0, fmt.Sprintf("has %d options tag:, not one", tags)
	}
	return from, to, ""
}

// part is code[from:to] of a scanned text.
type part struct{ from, to int }

// CloseOf returns the offset after the bracket that closes the one at code[open].
func CloseOf(code string, open int) (end int, ok bool) {
	depth := 0
	for i := open; i < len(code); i++ {
		switch code[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth--; depth == 0 {
				return i + 1, true
			}
		}
	}
	return 0, false
}

// split returns the parts of s between the commas that stand in no inner bracket.
func split(code string, s part) []part {
	var parts []part
	depth, from := 0, s.from
	for i := s.from; i < s.to; i++ {
		switch code[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, part{from, i})
				from = i + 1
			}
		}
	}
	return append(parts, part{from, s.to})
}
