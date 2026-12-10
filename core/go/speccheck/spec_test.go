package speccheck

import (
	"strings"
	"testing"
)

const header = "| Flow | Screen (new/existing) | Route, access scope | Actor, where checked | Reads from | Writes through, dedupe key | Updated by (topic, message) | Reference module, difference |\n"
const sep = "|---|---|---|---|---|---|---|---|\n"
const row1 = "| Guest reserves a book | `LendingDeskWeb.GuestLive.Show` (new) | `/guest`, guest scope | invited guest | `LendingDesk.Loans.available/1` | `LendingDesk.Reservations.create/2`, request id | topic `loans`, `:changed` | none |\n"

func TestSectionAndColumns(t *testing.T) {
	spec, fs := ParseSpec("docs/a/specs/x.md", []byte("# T\n\n## Screens, actors and data flow\n\n"+header+sep+row1))
	if len(fs) != 0 {
		t.Fatalf("findings: %v", fs)
	}
	if !spec.Section || spec.NotApplicable || len(spec.Rows) != 1 {
		t.Fatalf("spec: %+v", spec)
	}
	r := spec.Rows[0]
	if r.Line != 7 || r.Cells["Flow"] != "Guest reserves a book" || r.Cells["Reads from"] != "`LendingDesk.Loans.available/1`" {
		t.Fatalf("row: %+v", r)
	}
}

func TestMissingColumnNamed(t *testing.T) {
	h := "| Flow | Screen (new/existing) | Route, access scope | Actor, where checked | Reads from | Writes through, dedupe key | Updated by (topic, message) |\n"
	_, fs := ParseSpec("s.md", []byte("## Screens, actors and data flow\n\n"+h+"|---|---|---|---|---|---|---|\n"))
	if len(fs) != 1 || fs[0].Rule != "SPEC-01" || !strings.Contains(fs[0].Text, "Reference module, difference") {
		t.Fatalf("got %v", fs)
	}
	_, fs = ParseSpec("s.md", []byte("## Screens, actors and data flow\n\n"+strings.Replace(header, "| Flow |", "| Flow | Extra |", 1)+sep))
	found := false
	for _, f := range fs {
		if strings.Contains(f.Text, "Extra") {
			found = true
		}
	}
	if !found {
		t.Fatalf("extra column not named: %v", fs)
	}
}

func TestNotApplicableLine(t *testing.T) {
	spec, fs := ParseSpec("s.md", []byte("# T\n\nScreens, actors and data flow: not applicable: a CLI refactor\n"))
	if len(fs) != 0 || !spec.NotApplicable || spec.Section {
		t.Fatalf("%+v %v", spec, fs)
	}
	_, fs = ParseSpec("s.md", []byte("Screens, actors and data flow: not applicable:   \n"))
	if len(fs) != 1 {
		t.Fatalf("empty reason must not count: %v", fs)
	}
	_, fs = ParseSpec("s.md", []byte("```\nScreens, actors and data flow: not applicable: x\n```\n"))
	if len(fs) != 1 {
		t.Fatalf("fenced line must not count: %v", fs)
	}
}

func TestBothSectionAndLine(t *testing.T) {
	_, fs := ParseSpec("s.md", []byte("Screens, actors and data flow: not applicable: none\n\n## Screens, actors and data flow\n\n"+header+sep+row1))
	if len(fs) != 1 || fs[0].Rule != "SPEC-01" || !strings.Contains(fs[0].Text, "both") {
		t.Fatalf("got %v", fs)
	}
}

func TestMissingSectionNamesBothWays(t *testing.T) {
	_, fs := ParseSpec("s.md", []byte("# Refactor\n\nSome text.\n"))
	if len(fs) != 1 || fs[0].Rule != "SPEC-01" {
		t.Fatalf("got %v", fs)
	}
	for _, want := range []string{"## Screens, actors and data flow", "Screens, actors and data flow: not applicable: <reason>"} {
		if !strings.Contains(fs[0].Text, want) {
			t.Errorf("text lacks %q: %s", want, fs[0].Text)
		}
	}
}

func TestTableTolerance(t *testing.T) {
	data := "## Screens, actors and data flow\n\n" +
		"|  Flow  |Screen (new/existing)| Route, access scope | Actor, where checked | Reads from | Writes through, dedupe key | Updated by (topic, message) | Reference module, difference\n" +
		"| --- |:---|---|---|---|---|---|---:|\n" +
		"| Guest reserves \\| returns |  `A.B`  | r | a | x | y | z | none\n" +
		"\n" +
		"| Second flow | `C.D` | r | a | x | y | z | none |\n"
	spec, fs := ParseSpec("s.md", []byte(data))
	if len(fs) != 0 {
		t.Fatalf("findings: %v", fs)
	}
	if len(spec.Rows) != 2 {
		t.Fatalf("rows: %+v", spec.Rows)
	}
	if spec.Rows[0].Cells["Flow"] != "Guest reserves | returns" || spec.Rows[0].Cells["Screen (new/existing)"] != "`A.B`" || spec.Rows[0].Cells["Reference module, difference"] != "none" {
		t.Fatalf("cells: %+v", spec.Rows[0].Cells)
	}
	if spec.Rows[1].Line != 7 {
		t.Fatalf("line: %d", spec.Rows[1].Line)
	}
}

func TestFencedTableIgnored(t *testing.T) {
	data := "## Screens, actors and data flow\n\n```\n" + header + sep + row1 + "```\n"
	spec, fs := ParseSpec("s.md", []byte(data))
	if len(spec.Rows) != 0 || len(fs) == 0 {
		t.Fatalf("fenced table must not count: %+v %v", spec, fs)
	}
	// a fenced heading is no section
	spec, fs = ParseSpec("s.md", []byte("```\n## Screens, actors and data flow\n```\n"))
	if spec.Section || len(fs) != 1 {
		t.Fatalf("fenced heading: %+v %v", spec, fs)
	}
}

func TestTooLarge(t *testing.T) {
	data := []byte(strings.Repeat("a", MaxFileBytes+1))
	_, fs := ParseSpec("s.md", data)
	if len(fs) != 1 || !strings.Contains(fs[0].Text, "too large to check") {
		t.Fatalf("got %v", fs)
	}
	_, fs = ParseSpec("s.md", []byte(strings.Repeat("a", MaxFileBytes)))
	if len(fs) != 1 || strings.Contains(fs[0].Text, "too large") {
		t.Fatalf("exactly at the cap is checked: %v", fs)
	}
}

func TestTableWithoutLeadingPipe(t *testing.T) {
	h := strings.TrimPrefix(strings.TrimSuffix(header, " |\n"), "| ") + "\n"
	r := strings.TrimPrefix(strings.TrimSuffix(row1, " |\n"), "| ") + "\n"
	spec, fs := ParseSpec("s.md", []byte("## Screens, actors and data flow\n\n"+h+"---|---|---|---|---|---|---|---\n"+r))
	if len(fs) != 0 || len(spec.Rows) != 1 || spec.Rows[0].Cells["Flow"] != "Guest reserves a book" {
		t.Fatalf("%+v %v", spec, fs)
	}
}

func TestSecondTableEndsFlowTable(t *testing.T) {
	second := "\n| Term | Meaning |\n|---|---|\n| a | b |\n"
	spec, fs := ParseSpec("s.md", []byte("## Screens, actors and data flow\n\n"+header+sep+row1+second))
	if len(fs) != 0 || len(spec.Rows) != 1 {
		t.Fatalf("second table must be ignored: %+v %v", spec, fs)
	}
	// a blank line followed by data rows continues the table
	spec, fs = ParseSpec("s.md", []byte("## Screens, actors and data flow\n\n"+header+sep+row1+"\n"+row1))
	if len(fs) != 0 || len(spec.Rows) != 2 {
		t.Fatalf("data rows after a blank line continue: %+v %v", spec, fs)
	}
}

func TestFenceClosing(t *testing.T) {
	// an info string never closes a fence
	spec, _ := ParseSpec("s.md", []byte("## Screens, actors and data flow\n\n```\n```elixir\n"+header+sep+row1+"```\n"))
	if len(spec.Rows) != 0 {
		t.Fatalf("```elixir inside a fence must not close it: %+v", spec)
	}
	// a longer opener needs an equally long closer
	spec, _ = ParseSpec("s.md", []byte("## Screens, actors and data flow\n\n````\n```\n"+header+sep+row1+"```\n````\n"))
	if len(spec.Rows) != 0 {
		t.Fatalf("short closer must not close a four-tick fence: %+v", spec)
	}
	// a proper close ends it
	spec, _ = ParseSpec("s.md", []byte("## Screens, actors and data flow\n\n```elixir\nx\n```\n\n"+header+sep+row1))
	if len(spec.Rows) != 1 {
		t.Fatalf("%+v", spec)
	}
}

// TestFenceRuleSharedWithDocs: spec-check follows fenced blocks with mdscan.Fence, the tracker of
// `docs check` (GO-10): a backtick line whose info string holds a backtick is text and opens no
// block, so the table after it is read; a real fence still hides what it holds.
func TestFenceRuleSharedWithDocs(t *testing.T) {
	spec, _ := ParseSpec("s.md", []byte("## Screens, actors and data flow\n\n``` `x`\n\n"+header+sep+row1))
	if len(spec.Rows) != 1 {
		t.Fatalf("rows %d after a backtick info string, want 1", len(spec.Rows))
	}
	spec, _ = ParseSpec("s.md", []byte("## Screens, actors and data flow\n\n```\n"+header+sep+row1+"```\n"))
	if len(spec.Rows) != 0 {
		t.Fatalf("rows %d inside a fence, want 0", len(spec.Rows))
	}
}
