// Package speccheck checks a spec for the rules SPEC-01 (the screens, actors and data flow section
// and its columns; for a project without a UI SPEC-10, the structure and boundaries section) and
// SPEC-02 (the names the flow rows cite exist in the code; a per-stack Resolver judges them), and a
// plan for SPEC-08. It only reads; it never blocks (rule INPUT-01).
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

// flowSection is the section of SPEC-01.
var flowSection = newSectionFormat("SPEC-01", SectionHeading,
	"no flow section: add the section \""+SectionHeading+"\" with the flow table, or, when the spec touches no screen, route or access, the line \"Screens, actors and data flow: not applicable: <reason>\" (a non-empty reason, on its own line)",
	"(screen, actor) pair",
	"Flow",
	"Screen (new/existing)",
	"Route, access scope",
	"Actor, where checked",
	"Reads from",
	"Writes through, dedupe key",
	"Updated by (topic, message)",
	"Reference module, difference",
)

// sectionFormat is a section a spec carries as a table, or replaces by its not-applicable line.
type sectionFormat struct {
	rule, heading string
	naLine        string // the not-applicable line as the findings quote it
	na            *regexp.Regexp
	missing       string // the finding for a spec with neither
	perRow        string // what one table row stands for
	columns       []string
}

// newSectionFormat is the format of the section "## <name>", whose not-applicable line starts with
// "<name>: not applicable: ".
func newSectionFormat(rule, heading, missing, perRow string, columns ...string) sectionFormat {
	prefix := strings.TrimPrefix(heading, "## ") + ": not applicable: "
	return sectionFormat{
		rule: rule, heading: heading, naLine: prefix + "<reason>",
		na:      regexp.MustCompile("^" + regexp.QuoteMeta(prefix) + `\S.*$`),
		missing: missing, perRow: perRow, columns: columns,
	}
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
// of once per session. Unchecked marks a file that the run could not check: the CLI then does not
// end like a clean run.
type Note struct {
	Rel, Text string
	Transient bool
	Unchecked bool
}

// Row is one table row: the raw cell text by column name.
type Row struct {
	Line  int
	Cells map[string]string
}

// Spec is what was read of one section: whether it and its not-applicable line exist and the rows.
type Spec struct {
	Rel           string
	Section       bool
	NotApplicable bool
	Rows          []Row
}

var separatorCell = regexp.MustCompile(`^:?-+:?$`)

// ParseSpec reads the flow section of a spec and reports the SPEC-01 findings.
func ParseSpec(rel string, data []byte) (Spec, []Finding) {
	return parseSection(rel, data, flowSection)
}

// parseSection reads the section of format f and reports the findings of its rule.
func parseSection(rel string, data []byte, f sectionFormat) (Spec, []Finding) {
	spec := Spec{Rel: rel}
	if len(data) > MaxFileBytes {
		return spec, []Finding{{rel, 1, f.rule, "too large to check"}}
	}
	fs := func(line int, text string) Finding { return Finding{rel, line, f.rule, text} }
	sc := scanSpec(string(data), f)
	spec.Section = sc.sectionLine > 0
	spec.NotApplicable = sc.naLine > 0

	switch {
	case spec.Section && spec.NotApplicable:
		return spec, []Finding{fs(sc.naLine, "the spec has both the section \""+f.heading+"\" and the line \""+f.naLine+"\"; keep one of them")}
	case !spec.Section && !spec.NotApplicable:
		return spec, []Finding{fs(1, f.missing)}
	case spec.NotApplicable:
		return spec, nil
	}
	header, headerLine, rows := firstTable(sc.section)
	if header == nil {
		return spec, []Finding{fs(sc.sectionLine, "the section has no table; add one row per "+f.perRow+" with the columns "+strings.Join(f.columns, " | "))}
	}
	spec.Rows = rows
	var out []Finding
	missing, extra := 0, 0
	for _, c := range f.columns {
		if !slices.Contains(header, c) {
			out = append(out, fs(headerLine, "missing column \""+c+"\""))
			missing++
		}
	}
	for _, h := range header {
		if !slices.Contains(f.columns, h) {
			out = append(out, fs(headerLine, "extra column \""+h+"\"; the columns are exactly "+strings.Join(f.columns, " | ")))
			extra++
		}
	}
	if missing == 0 && extra == 0 && strings.Join(header, "|") != strings.Join(f.columns, "|") {
		out = append(out, fs(headerLine, "the columns are not in order; they are "+strings.Join(f.columns, " | ")))
	}
	if len(rows) == 0 && len(out) == 0 {
		out = append(out, fs(headerLine, "the table has no rows; add one per "+f.perRow))
	}
	return spec, out
}

// secLine is one line of the section, outside a code fence.
type secLine struct {
	n    int
	text string
}

// specScan is what parseSection reads from a spec's text: the line of the section's first heading
// and of its first not-applicable line (0: none) and the section's lines outside a fence.
type specScan struct {
	sectionLine, naLine int
	section             []secLine
}

// scanSpec finds the section of format f and its not-applicable line in a spec's text.
func scanSpec(text string, f sectionFormat) specScan {
	var out specScan
	var fence mdscan.Fence
	inSection := false
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, "\r")
		n := i + 1
		if fence.Step(line) {
			continue
		}
		if f.na.MatchString(line) && out.naLine == 0 {
			out.naLine = n
		}
		if strings.HasPrefix(line, "## ") || line == "##" {
			inSection = false
			if strings.TrimRight(line, " \t") == f.heading && out.sectionLine == 0 {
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

// firstTable is the first table of the section (GFM): a header row with a pipe followed by a
// separator row; the leading and trailing pipes are optional. Blank lines inside the table are
// tolerated; a blank line followed by a new header and separator row starts another table, which
// ends this one. header is nil when the section has no table.
func firstTable(sec []secLine) (header []string, headerLine int, rows []Row) {
	for k := range sec {
		if !strings.Contains(sec[k].text, "|") || k+1 >= len(sec) || !isSepLine(sec[k+1].text) {
			continue
		}
		header, headerLine = mdscan.Row(sec[k].text), sec[k].n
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
			cells := mdscan.Row(t)
			r := Row{Line: sec[j].n, Cells: map[string]string{}}
			for i, name := range header {
				if i < len(cells) {
					r.Cells[name] = cells[i]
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
	return strings.Contains(line, "|") && isSeparator(mdscan.Row(line))
}

func isSeparator(cells []string) bool {
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		if !separatorCell.MatchString(c) {
			return false
		}
	}
	return true
}

func (f Finding) String() string { return fmt.Sprintf("%s:%d: %s: %s", f.Rel, f.Line, f.Rule, f.Text) }
