// Package speccheck checks a spec for the rules SPEC-01 (the screens, actors and data flow section
// and its columns) and SPEC-02 (the names its rows cite exist in the code; a per-stack Resolver
// judges them). It only reads; it never blocks (rule INPUT-01).
package speccheck

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
)

// MaxFileBytes caps what is read of a spec, a plan or a source file (rule INPUT-03).
const MaxFileBytes = 1 << 20

// SectionHeading is the exact heading of the flow section.
const SectionHeading = "## Screens, actors and data flow"

// columns are the exact column names of the flow table, in order.
var columns = []string{
	"Flow",
	"Screen (new/existing)",
	"Route, access scope",
	"Actor, where checked",
	"Reads from",
	"Writes through, dedupe key",
	"Updated by (topic, message)",
	"Reference module, difference",
}

// Finding is one rule violation; Note is a remark that never changes the exit code.
type Finding struct {
	Rel  string
	Line int
	Rule string
	Text string
}

// Note is a finding-free message about a file or a run. Transient marks a note about this run (a
// deadline, an incomplete file index, an unreadable file): the hook sends it every time instead
// of once per session.
type Note struct {
	Rel, Text string
	Transient bool
}

// Row is one table row: the raw cell text by column name.
type Row struct {
	Line  int
	Cells map[string]string
}

// Spec is what ParseSpec read: whether the section and the not-applicable line exist and the rows.
type Spec struct {
	Rel           string
	Section       bool
	NotApplicable bool
	Rows          []Row
}

var separatorCell = regexp.MustCompile(`^:?-+:?$`)

var notApplicable = regexp.MustCompile(`^Screens, actors and data flow: not applicable: \S.*$`)

// ParseSpec reads the flow section of a spec and reports the SPEC-01 findings.
func ParseSpec(rel string, data []byte) (Spec, []Finding) {
	spec := Spec{Rel: rel}
	if len(data) > MaxFileBytes {
		return spec, []Finding{{rel, 1, "SPEC-01", "too large to check"}}
	}
	fs := func(line int, text string) Finding { return Finding{rel, line, "SPEC-01", text} }
	sc := scanSpec(string(data))
	spec.Section = sc.sectionLine > 0
	spec.NotApplicable = sc.naLine > 0

	switch {
	case spec.Section && spec.NotApplicable:
		return spec, []Finding{fs(sc.naLine, "the spec has both the section \""+SectionHeading+"\" and the line \"Screens, actors and data flow: not applicable: <reason>\"; keep one of them")}
	case !spec.Section && !spec.NotApplicable:
		return spec, []Finding{fs(1, "no flow section: add the section \""+SectionHeading+"\" with the flow table, or, when the spec touches no screen, route or access, the line \"Screens, actors and data flow: not applicable: <reason>\" (a non-empty reason, on its own line)")}
	case spec.NotApplicable:
		return spec, nil
	}
	header, headerLine, rows := flowTable(sc.section)
	if header == nil {
		return spec, []Finding{fs(sc.sectionLine, "the section has no table; add one row per (screen, actor) pair with the columns "+strings.Join(columns, " | "))}
	}
	spec.Rows = rows
	var out []Finding
	missing, extra := 0, 0
	for _, c := range columns {
		if !slices.Contains(header, c) {
			out = append(out, fs(headerLine, "missing column \""+c+"\""))
			missing++
		}
	}
	for _, h := range header {
		if !slices.Contains(columns, h) {
			out = append(out, fs(headerLine, "extra column \""+h+"\"; the columns are exactly "+strings.Join(columns, " | ")))
			extra++
		}
	}
	if missing == 0 && extra == 0 && strings.Join(header, "|") != strings.Join(columns, "|") {
		out = append(out, fs(headerLine, "the columns are not in order; they are "+strings.Join(columns, " | ")))
	}
	if len(rows) == 0 && len(out) == 0 {
		out = append(out, fs(headerLine, "the table has no rows; add one per (screen, actor) pair"))
	}
	return spec, out
}

// secLine is one line of the flow section, outside a code fence.
type secLine struct {
	n    int
	text string
}

// specScan is what ParseSpec reads from a spec's text: the line of the first flow section heading
// and of the first not-applicable line (0: none) and the section's lines outside a fence.
type specScan struct {
	sectionLine, naLine int
	section             []secLine
}

// scanSpec finds the flow section and the not-applicable line of a spec's text.
func scanSpec(text string) specScan {
	var out specScan
	var fence mdscan.Fence
	inSection := false
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, "\r")
		n := i + 1
		if fence.Step(line) {
			continue
		}
		if notApplicable.MatchString(line) && out.naLine == 0 {
			out.naLine = n
		}
		if strings.HasPrefix(line, "## ") || line == "##" {
			inSection = false
			if strings.TrimRight(line, " \t") == SectionHeading && out.sectionLine == 0 {
				out.sectionLine, inSection = n, true
			}
			continue
		}
		if strings.HasPrefix(line, "# ") {
			inSection = false
		}
		if inSection {
			out.section = append(out.section, secLine{n, line})
		}
	}
	return out
}

// flowTable is the first table of the section (GFM): a header row with a pipe followed by a
// separator row; the leading and trailing pipes are optional. Blank lines inside the table are
// tolerated; a blank line followed by a new header and separator row starts another table, which
// ends this one. header is nil when the section has no table.
func flowTable(sec []secLine) (header []string, headerLine int, rows []Row) {
	for k := range sec {
		if !strings.Contains(sec[k].text, "|") || k+1 >= len(sec) || !isSepLine(sec[k+1].text) {
			continue
		}
		header, headerLine = trimAll(splitRow(sec[k].text)), sec[k].n
		prevBlank := false
		for j := k + 2; j < len(sec); j++ {
			t := strings.TrimSpace(sec[j].text)
			if t == "" {
				prevBlank = true
				continue
			}
			if !strings.Contains(t, "|") || (prevBlank && j+1 < len(sec) && isSepLine(sec[j+1].text)) {
				break
			}
			prevBlank = false
			cells := splitRow(t)
			r := Row{Line: sec[j].n, Cells: map[string]string{}}
			for i, name := range header {
				if i < len(cells) {
					r.Cells[name] = strings.TrimSpace(cells[i])
				}
			}
			rows = append(rows, r)
		}
		return header, headerLine, rows
	}
	return nil, 0, nil
}

// isSepLine is a table separator row: pipes and cells of dashes with optional colons.
func isSepLine(line string) bool {
	return strings.Contains(line, "|") && isSeparator(splitRow(line))
}

// splitRow splits one table line on unescaped `|`; the outer pipes are optional and `\|` is a pipe
// inside a cell.
func splitRow(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line) && line[i+1] == '|':
			cur.WriteByte('|')
			i++
		case line[i] == '|':
			cells = append(cells, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(line[i])
		}
	}
	if strings.TrimSpace(cur.String()) != "" || len(cells) == 0 {
		cells = append(cells, cur.String()) // a missing trailing pipe: the last cell is still a cell
	}
	return cells
}

func isSeparator(cells []string) bool {
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		c = strings.TrimSpace(c)
		if !separatorCell.MatchString(c) {
			return false
		}
	}
	return true
}

func trimAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.TrimSpace(s)
	}
	return out
}

func (f Finding) String() string { return fmt.Sprintf("%s:%d: %s: %s", f.Rel, f.Line, f.Rule, f.Text) }
