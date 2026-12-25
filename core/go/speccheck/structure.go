package speccheck

import "strings"

// structureHeading is the exact heading of the section of a spec without a UI.
const structureHeading = "## Structure and boundaries"

// structureColumns are the columns of the SPEC-10 table, in order.
var structureColumns = []string{"Unit (new/existing)", "Responsibility", "May depend on", "Entry points", "Owns data"}

// structureSection is the section of SPEC-10.
var structureSection = newSectionFormat("SPEC-10", structureHeading,
	"no structure section: add the section \""+structureHeading+"\" with the table (columns "+strings.Join(structureColumns, " | ")+"), or, when the spec adds or changes no unit, the line \"Structure and boundaries: not applicable: <reason>\" (a non-empty reason, on its own line)",
	"unit the change adds or changes",
	structureColumns...,
)

// parseStructure reports the SPEC-10 findings of a spec of a project without a UI: the section
// "## Structure and boundaries" with its table, or its not-applicable line.
func parseStructure(rel string, data []byte) []Finding {
	_, findings := parseSection(rel, data, structureSection)
	return findings
}
