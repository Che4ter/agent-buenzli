package speccheck

import (
	"slices"
	"strings"
	"testing"
)

const unitHeader = "| Unit (new/existing) | Responsibility | May depend on | Entry points | Owns data |\n"
const unitSep = "|---|---|---|---|---|\n"
const unitRow = "| `lending/loans` (existing) | answers which books are free | `storage` | `Available` | loans |\n"
const structureHead = "## Structure and boundaries\n\n"
const structureNA = "Structure and boundaries: not applicable: a text change\n"

// noUISpec is a spec that satisfies SPEC-10.
const noUISpec = "# T\n\n" + structureHead + unitHeader + unitSep + unitRow

func TestParseStructure(t *testing.T) {
	const cols = "Unit (new/existing) | Responsibility | May depend on | Entry points | Owns data"
	cases := []struct {
		name, data string
		want       []string // one substring per finding, "<line>: <text>"
	}{
		{"clean table", noUISpec, nil},
		{"clean not-applicable line", "# T\n\n" + structureNA, nil},
		{"no section, no line", "# T\n\nNothing.\n", []string{`1: no structure section: add the section "## Structure and boundaries" with the table (columns ` + cols + `), or, when the spec adds or changes no unit, the line "Structure and boundaries: not applicable: <reason>"`}},
		{"old flow line", "Screens, actors and data flow: not applicable: a CLI\n", []string{"1: no structure section"}},
		{"line without a reason", "Structure and boundaries: not applicable:  \n", []string{"1: no structure section"}},
		{"fenced heading", "```\n" + structureHead + unitHeader + unitSep + unitRow + "```\n", []string{"1: no structure section"}},
		{"section and line", noUISpec + "\n" + structureNA, []string{`9: the spec has both the section "## Structure and boundaries" and the line "Structure and boundaries: not applicable: <reason>"`}},
		{"no table", structureHead + "Prose.\n", []string{"1: the section has no table; add one row per unit the change adds or changes with the columns " + cols}},
		{"missing column", structureHead + strings.Replace(unitHeader, " Owns data |", "", 1) + "|---|---|---|---|\n", []string{`3: missing column "Owns data"`}},
		{"extra column", structureHead + strings.Replace(unitHeader, "| Responsibility |", "| Responsibility | Extra |", 1) + "|---|---|---|---|---|---|\n", []string{`3: extra column "Extra"; the columns are exactly ` + cols}},
		{"reordered columns", structureHead + "| Responsibility | Unit (new/existing) | May depend on | Entry points | Owns data |\n" + unitSep + unitRow, []string{"3: the columns are not in order; they are " + cols}},
		{"no row", structureHead + unitHeader + unitSep, []string{"3: the table has no rows; add one per unit the change adds or changes"}},
		{"too large", strings.Repeat("a", MaxFileBytes+1), []string{"1: too large to check"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs := parseStructure("s.md", []byte(c.data))
			if len(fs) != len(c.want) {
				t.Fatalf("parseStructure(%s) = %v, want %d findings", c.name, fs, len(c.want))
			}
			for i, f := range fs {
				if got := f.String(); f.Rule != "SPEC-10" || !strings.Contains(got, strings.Replace(c.want[i], ": ", ": SPEC-10: ", 1)) {
					t.Errorf("parseStructure(%s)[%d] = %q, want %q", c.name, i, got, c.want[i])
				}
			}
		})
	}
}

func TestCheckSpecNoUI(t *testing.T) {
	noUI := Globs{NoUI: true}
	table := "## Screens, actors and data flow\n\n" + header + sep + "| Reserve | existing | r | a | x | y | z | none |\n"
	cases := []struct {
		name string
		data string
		g    Globs
		want []string // the rules of the findings
	}{
		{"ui, no section", "# T\n\nNothing.\n", DefaultGlobs(), []string{"SPEC-01"}},
		{"ui, structure section only", noUISpec, DefaultGlobs(), []string{"SPEC-01"}},
		{"ui, flow table, no structure", table, DefaultGlobs(), nil},
		{"ui = false, no section", "# T\n\nNothing.\n", noUI, []string{"SPEC-10"}},
		{"ui = false, structure table", noUISpec, noUI, nil},
		{"ui = false, structure line", structureNA, noUI, nil},
		{"ui = false, flow table only", table, noUI, []string{"SPEC-10"}},
		{"ui = false, flow line only", "Screens, actors and data flow: not applicable: no UI\n", noUI, []string{"SPEC-10"}},
		{"ui = false, broken flow section", structureNA + table + "\nScreens, actors and data flow: not applicable: x\n", noUI, nil},
		{"ui = false, history", "> **Status (2026-01-01):** history — shipped in abc\n", noUI, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs, _, err := Options{}.checkSpecData(t.Context(), t.TempDir(), "docs/specs/s.md", []byte(c.data), true, c.g, nil)
			var rules []string
			for _, f := range fs {
				rules = append(rules, f.Rule)
			}
			if err != nil || !slices.Equal(rules, c.want) {
				t.Errorf("checkSpecData(%s) = %v, %v; want rules %v", c.name, fs, err, c.want)
			}
		})
	}
	t.Run("ui = false, too large", func(t *testing.T) {
		fs, _, err := Options{}.checkSpecData(t.Context(), t.TempDir(), "docs/specs/s.md", nil, false, noUI, nil)
		if err != nil || len(fs) != 1 || fs[0].Rule != "SPEC-10" {
			t.Errorf("checkSpecData(too large) = %v, %v; want one SPEC-10", fs, err)
		}
	})
}
