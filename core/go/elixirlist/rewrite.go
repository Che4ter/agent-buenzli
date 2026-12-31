package elixirlist

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
)

var (
	headerLine   = regexp.MustCompile(`^\s*\[`)
	listHeader   = regexp.MustCompile(`^\s*\[\[\s*elixir\s*\.\s*files\s*\]\]`)
	elixirHeader = regexp.MustCompile(`^\s*\[\s*elixir\s*\]`)
	moduleHeader = regexp.MustCompile(`^\s*\[\s*modules\s*\]`)
	overrideName = regexp.MustCompile(`^\s*\[\s*overrides\s*\.\s*["']([^"']+)["']\s*\]`)
	otpAppLine   = regexp.MustCompile(`^\s*otp_app\s*=`)
	elixirLine   = regexp.MustCompile(`^\s*elixir\s*=\s*\[\s*\]`)
)

// section is the lines of one table, the comment right above its header included; the first section
// of a file has no header (at is -1).
type section struct {
	lines []string
	at    int // of the header in lines
}

func (s section) header() string {
	if s.at < 0 {
		return ""
	}
	return s.lines[s.at]
}

// sections cuts text into its tables. It takes every line that starts with "[" for a header; the
// caller reads the result back, so a text where that is wrong is refused.
func sections(text string) []section {
	current := section{at: -1}
	var out []section
	for _, line := range strings.Split(text, "\n") {
		if !headerLine.MatchString(line) {
			current.lines = append(current.lines, line)
			continue
		}
		above := len(current.lines)
		for above > current.at+1 && strings.HasPrefix(strings.TrimSpace(current.lines[above-1]), "#") {
			above--
		}
		next := section{lines: slices.Clone(current.lines[above:])}
		next.at = len(next.lines)
		next.lines = append(next.lines, line)
		current.lines = current.lines[:above]
		out = append(out, current)
		current = next
	}
	return append(out, current)
}

// withoutOldAdvice returns text without the comments that the example config and --init wrote about
// the list; app is the name that stands for the example's in them.
func withoutOldAdvice(text, app string) string {
	var out []string
	dropped := false // the line before
	for _, line := range strings.Split(text, "\n") {
		comment := strings.TrimSpace(line)
		if app != "" {
			comment = strings.ReplaceAll(comment, app, exampleApp)
		}
		afterBlank := len(out) == 0 || strings.TrimSpace(out[len(out)-1]) == ""
		if comment != "" && isOldAdvice(comment) || dropped && (comment == "#" || comment == "" && afterBlank) {
			dropped = true
			continue
		}
		dropped = false
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// rewrite returns text in the new form, and the comments that stood in what it left out; a text that
// needs no change comes back as it is.
func (c *converter) rewrite(text string) (converted string, lost []string) {
	crlf := strings.Contains(text, "\r\n")
	before := text
	text = strings.ReplaceAll(text, "\r\n", "\n")
	app := ""
	if c.old.OTPApp != nil {
		app = *c.old.OTPApp
	}
	var kept []string
	entry, hasModules := 0, false
	for _, s := range sections(withoutOldAdvice(text, app)) {
		header := s.header()
		override := overrideName.FindStringSubmatch(header)
		switch {
		case listHeader.MatchString(header):
			name := ""
			if entry < len(c.old.Files) {
				name = c.old.Files[entry].Name
			}
			entry++
			lost = append(lost, comments(name, s.lines)...)
			continue
		case override != nil && slices.Contains(c.dropped, override[1]):
			lost = append(lost, comments(override[1], s.lines)...)
			continue
		case elixirHeader.MatchString(header) && !hasContent(s.lines[s.at+1:]) && s.at == 0:
			continue
		case moduleHeader.MatchString(header) && len(c.modules) > 0:
			hasModules = true
			s.lines = slices.DeleteFunc(s.lines, elixirLine.MatchString)
			s.lines = slices.Insert(s.lines, s.at+1, "elixir = "+tomlList(c.modules))
		case s.at < 0 && c.appFolder() == "":
			for i, line := range s.lines {
				if otpAppLine.MatchString(line) {
					lost = append(lost, comments("otp_app", s.lines[i:i+1])...)
					s.lines = slices.Delete(s.lines, i, i+1)
					break
				}
			}
		}
		kept = append(kept, s.lines...)
	}
	out := strings.TrimRight(strings.Join(kept, "\n"), "\n")
	if out == strings.TrimRight(text, "\n") && len(c.added) == 0 {
		return before, nil
	}
	out += "\n\n" + c.tablesFrom(!hasModules)
	out = strings.TrimRight(out, "\n") + "\n"
	if crlf {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return out, lost
}

// tables is the new tables, for a person to put in place.
func (c *converter) tables() string { return c.tablesFrom(true) }

func (c *converter) tablesFrom(withModules bool) string {
	var b strings.Builder
	if withModules && len(c.modules) > 0 {
		fmt.Fprintf(&b, "[modules]\nelixir = %s\n\n", tomlList(c.modules))
	}
	for _, name := range c.added {
		fmt.Fprintf(&b, "[overrides.%s]\n%s\n", tomlString(name), overrideLines(c.choices[name]))
	}
	return b.String()
}

func overrideLines(o projconfig.Override) string {
	var b strings.Builder
	if o.Skip {
		b.WriteString("skip = true\n")
	}
	if o.Upstream != nil {
		b.WriteString("upstream = " + tomlList(o.Upstream) + "\n")
	}
	if o.House != "" {
		b.WriteString("house = " + tomlString(o.House) + "\n")
	}
	if o.HasPaths {
		b.WriteString("paths = " + tomlList(o.Paths) + "\n")
	}
	if o.AddPaths != nil {
		b.WriteString("add_paths = " + tomlList(o.AddPaths) + "\n")
	}
	return b.String()
}

// hasContent reports whether a line holds more than blanks.
func hasContent(lines []string) bool {
	return slices.ContainsFunc(lines, func(line string) bool { return strings.TrimSpace(line) != "" })
}

// comments returns the comments in lines, each with the name of what they stood in.
func comments(name string, lines []string) []string {
	var out []string
	for _, line := range lines {
		if text := commentOf(line); text != "" {
			out = append(out, "  "+name+": "+text)
		}
	}
	return out
}

// commentOf returns the comment of a line, "" without one: from the first # outside a string.
func commentOf(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		switch b := line[i]; {
		case quote == 0 && b == '#':
			return strings.TrimSpace(line[i:])
		case quote == 0 && (b == '"' || b == '\''):
			quote = b
		case quote == '"' && b == '\\':
			i++
		case b == quote:
			quote = 0
		}
	}
	return ""
}

// tomlList is list on one line, or one element a line where that is too long to read.
func tomlList(list []string) string {
	if line := "[" + quoted(list) + "]"; len(line) <= 100 {
		return line
	}
	var b strings.Builder
	b.WriteString("[\n")
	for _, s := range list {
		b.WriteString("  " + tomlString(s) + ",\n")
	}
	return b.String() + "]"
}

// tomlString is s as a basic string of TOML.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
