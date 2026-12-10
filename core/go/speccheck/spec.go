// Package speccheck checks a spec for the rules SPEC-01 (the screens, actors and data flow section
// and its columns) and SPEC-02 (the names its rows cite exist in the code; a per-stack Resolver
// judges them). It only reads; it never blocks (INPUT-01).
package speccheck

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
)

// MaxFileBytes caps what is read of a spec, a plan or a source file (INPUT-03).
const MaxFileBytes = 1 << 20

// SectionHeading is the exact heading of the flow section.
const SectionHeading = "## Screens, actors and data flow"

// Columns are the exact column names of the flow table, in order.
var Columns = []string{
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

// Note.Transient marks a note about this run (a deadline, an incomplete file index, an unreadable
// file): the hook sends it every time instead of once per session.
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
	lines := strings.Split(string(data), "\n")
	var out []Finding

	var fence mdscan.Fence
	sectionLine, naLine := 0, 0
	type secLine struct {
		n    int
		text string
	}
	var sec []secLine // the section's lines outside a fence
	inSection := false
	for i, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		n := i + 1
		if fence.Step(line) {
			continue
		}
		if notApplicable.MatchString(line) && naLine == 0 {
			naLine = n
		}
		if strings.HasPrefix(line, "## ") || line == "##" {
			inSection = false
			if strings.TrimRight(line, " \t") == SectionHeading && sectionLine == 0 {
				sectionLine, inSection = n, true
			}
			continue
		}
		if strings.HasPrefix(line, "# ") {
			inSection = false
		}
		if inSection {
			sec = append(sec, secLine{n, line})
		}
	}
	spec.Section = sectionLine > 0
	spec.NotApplicable = naLine > 0

	switch {
	case spec.Section && spec.NotApplicable:
		return spec, []Finding{fs(naLine, "the spec has both the section \""+SectionHeading+"\" and the line \"Screens, actors and data flow: not applicable: <reason>\"; keep one of them")}
	case !spec.Section && !spec.NotApplicable:
		return spec, []Finding{fs(1, "no flow section: add the section \""+SectionHeading+"\" with the flow table, or, when the spec touches no screen, route or access, the line \"Screens, actors and data flow: not applicable: <reason>\" (a non-empty reason, on its own line)")}
	case spec.NotApplicable:
		return spec, nil
	}

	// The table (GFM): a header row with a pipe followed by a separator row; the leading and trailing
	// pipes are optional. Blank lines inside the table are tolerated; a blank line followed by a new
	// header and separator row starts another table, which ends this one.
	var header []string
	headerLine := 0
	var rows []Row
	for k := range sec {
		if strings.Contains(sec[k].text, "|") && k+1 < len(sec) && isSepLine(sec[k+1].text) {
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
			break
		}
	}
	if header == nil {
		return spec, []Finding{fs(sectionLine, "the section has no table; add one row per (screen, actor) pair with the columns "+strings.Join(Columns, " | "))}
	}
	spec.Rows = rows
	missing, extra := 0, 0
	for _, c := range Columns {
		if !slices.Contains(header, c) {
			out = append(out, fs(headerLine, "missing column \""+c+"\""))
			missing++
		}
	}
	for _, h := range header {
		if !slices.Contains(Columns, h) {
			out = append(out, fs(headerLine, "extra column \""+h+"\"; the columns are exactly "+strings.Join(Columns, " | ")))
			extra++
		}
	}
	if missing == 0 && extra == 0 && strings.Join(header, "|") != strings.Join(Columns, "|") {
		out = append(out, fs(headerLine, "the columns are not in order; they are "+strings.Join(Columns, " | ")))
	}
	if len(rows) == 0 && len(out) == 0 {
		out = append(out, fs(headerLine, "the table has no rows; add one per (screen, actor) pair"))
	}
	return spec, out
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
