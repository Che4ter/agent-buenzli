package speccheck

import (
	"context"
	"strings"
	"testing"
)

const planSpec = "# Spec\n\n## Screens, actors and data flow\n\n" +
	"| Flow | Screen (new/existing) | Route, access scope | Actor, where checked | Reads from | Writes through, dedupe key | Updated by (topic, message) | Reference module, difference |\n" +
	"|---|---|---|---|---|---|---|---|\n" +
	"| Librarian lists loans | `Mod.Real` | /loans | librarian | x | x | x | x |\n" +
	"| Guest reserves a book | `Mod.Real` (new) | /guest | guest | x | x | x | x |\n"

func planDoc(tasks string) string {
	return "# Plan\n\n**Spec:** `docs/specs/a.md`\n\n" + tasks
}

func checkPlan(t *testing.T, root, plan string) ([]Finding, []Note) {
	t.Helper()
	put(t, root, "docs/plans/p.md", plan)
	f, n, err := CheckPlan(context.Background(), root, "docs/plans/p.md", DefaultGlobs())
	if err != nil {
		t.Fatal(err)
	}
	return f, n
}

func texts(fs []Finding) string {
	var b strings.Builder
	for _, f := range fs {
		b.WriteString(f.String() + "\n")
	}
	return b.String()
}

const goodTasks = "### Task 1: List\n\nFlow: Librarian lists loans (trace: TestList; query-count: TestListCount)\n\n" +
	"### Task 2: Reserve\n\nFlow: Guest reserves a book (trace: TestReserve; query-count: none: one row per request)\n"

func TestPlanClean(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	if f, n := checkPlan(t, root, planDoc(goodTasks)); len(f) != 0 || len(n) != 0 {
		t.Fatalf("%s %v", texts(f), n)
	}
}

func TestPlanEveryFlowOwnedOnce(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	// the second flow is owned by no task; the first by two
	tasks := "### Task 1: A\n\nFlow: Librarian lists loans (trace: T1; query-count: C1)\n\n" +
		"### Task 2: B\n\nFlow: Librarian lists loans (trace: T2; query-count: C2)\n"
	f, _ := checkPlan(t, root, planDoc(tasks))
	if len(f) != 2 {
		t.Fatalf("want 2 findings:\n%s", texts(f))
	}
	all := texts(f)
	if !strings.Contains(all, `"Guest reserves a book"`) || !strings.Contains(all, "no task owns") ||
		!strings.Contains(all, `"Librarian lists loans"`) || !strings.Contains(all, "Task 1") {
		t.Fatalf("%s", all)
	}
	for _, x := range f {
		if x.Rule != "SPEC-08" || x.Rel != "docs/plans/p.md" || x.Line == 0 {
			t.Fatalf("%+v", x)
		}
	}
	// the duplicate finding sits on the second owning line (line 11 of the plan)
	if f[1].Line != 11 && f[0].Line != 11 {
		t.Fatalf("lines: %s", all)
	}
}

func TestPlanTraceRequired(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	tasks := "### Task 1: A\n\nFlow: Librarian lists loans (trace: ; query-count: C1)\n\n" +
		"### Task 2: B\n\nFlow: Guest reserves a book (query-count: none: x)\n"
	f, _ := checkPlan(t, root, planDoc(tasks))
	all := texts(f)
	if len(f) != 2 || strings.Count(all, "trace") < 2 {
		t.Fatalf("%s", all)
	}
}

func TestPlanQueryCountOrNone(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	tasks := "### Task 1: A\n\nFlow: Librarian lists loans (trace: T1; query-count: none)\n\n" +
		"### Task 2: B\n\nFlow: Guest reserves a book (trace: T2)\n"
	f, _ := checkPlan(t, root, planDoc(tasks))
	all := texts(f)
	if len(f) != 2 || strings.Count(all, "query-count") < 2 || !strings.Contains(all, "none: <reason>") {
		t.Fatalf("%s", all)
	}
}

func TestPlanSpecMissing(t *testing.T) {
	root := t.TempDir()
	f, n := checkPlan(t, root, planDoc(goodTasks)) // docs/specs/a.md does not exist
	if len(f) != 0 || len(n) != 1 || !strings.Contains(n[0].Text, "SPEC-08 not checked") || !strings.Contains(n[0].Text, "docs/specs/a.md") {
		t.Fatalf("%s %v", texts(f), n)
	}
	f, n = checkPlan(t, root, "# Plan\n\n"+goodTasks) // no **Spec:** line
	if len(f) != 0 || len(n) != 1 || !strings.Contains(n[0].Text, "no **Spec:** line") {
		t.Fatalf("%s %v", texts(f), n)
	}
}

// A plan with no spec says so with `**Spec:** none: <reason>`: silent with a reason, one
// note asking for the reason without one; a plan with no Spec line keeps its note.
func TestPlanSpecNone(t *testing.T) {
	root := t.TempDir()
	for _, line := range []string{
		"**Spec:** none: a one-file fix, no screen or flow",
		"**Spec:**   none:a typo fix  ",
	} {
		f, n := checkPlan(t, root, "# Plan\n\n"+line+"\n\n### Task 1: Fix\n\nFix it.\n")
		if len(f) != 0 || len(n) != 0 {
			t.Fatalf("%q: %s %v", line, texts(f), n)
		}
	}
	for _, line := range []string{"**Spec:** none", "**Spec:** none:", "**Spec:** none:   "} {
		f, n := checkPlan(t, root, "# Plan\n\n"+line+"\n\n### Task 1: Fix\n\nFix it.\n")
		want := "SPEC-08 not checked: `**Spec:** none` gives no reason: write `**Spec:** none: <reason>`"
		if len(f) != 0 || len(n) != 1 || n[0].Text != want || n[0].Transient {
			t.Fatalf("%q: %s %v", line, texts(f), n)
		}
	}
	// Near-misses of the accepted form get the form note, not "cannot be read".
	for _, line := range []string{"**Spec:** None: a typo fix", "**Spec:** none - a typo fix", "**Spec:** NONE", "**Spec:** None"} {
		f, n := checkPlan(t, root, "# Plan\n\n"+line+"\n\n### Task 1: Fix\n\nFix it.\n")
		want := "SPEC-08 not checked: the **Spec:** line is not in the form for a plan without a spec: write `**Spec:** none: <reason>`"
		if len(f) != 0 || len(n) != 1 || n[0].Text != want || n[0].Transient {
			t.Fatalf("%q: %s %v", line, texts(f), n)
		}
	}
	// A path that only starts with "none" stays a path.
	f, n := checkPlan(t, root, "# Plan\n\n**Spec:** none-spec.md\n")
	if len(f) != 0 || len(n) != 1 || !strings.Contains(n[0].Text, "none-spec.md") {
		t.Fatalf("%s %v", texts(f), n)
	}
	f, n = checkPlan(t, root, "# Plan\n\n### Task 1: Fix\n\nFix it.\n") // no Spec line
	if len(f) != 0 || len(n) != 1 || n[0].Text != "SPEC-08 not checked: the plan has no **Spec:** line: write `**Spec:** <path from the project root>`, or `**Spec:** none: <reason>` for a plan without a spec" {
		t.Fatalf("%s %v", texts(f), n)
	}
	// A spec file whose name starts with "none" is still a path.
	f, n = checkPlan(t, root, "# Plan\n\n**Spec:** `docs/specs/none.md`\n")
	if len(f) != 0 || len(n) != 1 || !strings.Contains(n[0].Text, "docs/specs/none.md") {
		t.Fatalf("%s %v", texts(f), n)
	}
}

func TestPlanSpecNotApplicable(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", "Screens, actors and data flow: not applicable: a refactor\n")
	f, n := checkPlan(t, root, planDoc(goodTasks))
	if len(f) != 0 || len(n) != 1 || !strings.Contains(n[0].Text, "SPEC-08 not checked") {
		t.Fatalf("%s %v", texts(f), n)
	}
}

// Such a note stops a commit, so it says what the spec lacks.
func TestPlanSpecWithoutFlowSection(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", "# Loans\n\nText.\n")
	f, n := checkPlan(t, root, planDoc(goodTasks))
	want := "SPEC-08 not checked: the spec docs/specs/a.md has no flow table: add it there, or its line \"Screens, actors and data flow: not applicable: <reason>\""
	if len(f) != 0 || len(n) != 1 || n[0].Text != want {
		t.Fatalf("%s %v, want the note %q", texts(f), n, want)
	}
}

func TestPlanUnknownFlowAndOutsideTask(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	tasks := "Flow: Librarian lists loans (trace: T; query-count: C)\n\n" + goodTasks +
		"\nFlow: Nobody does this (trace: T; query-count: C)\n"
	f, _ := checkPlan(t, root, planDoc(tasks))
	all := texts(f)
	if !strings.Contains(all, "outside a `### Task N:` section") || !strings.Contains(all, `"Nobody does this"`) {
		t.Fatalf("%s", all)
	}
}

func TestPlanFlowNameTrimmedAndFenceIgnored(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	tasks := "### Task 1: A\n\nFlow:   Librarian lists loans   (trace: T; query-count: C)\n\n```\nFlow: Ghost (trace: T; query-count: C)\n```\n\n" +
		"### Task 2: B\n\nFlow: Guest reserves a book (trace: T2; query-count: none: r)\n"
	if f, n := checkPlan(t, root, planDoc(tasks)); len(f) != 0 {
		t.Fatalf("%s %v", texts(f), n)
	}
}

func TestPlanTestNameWithParen(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	tasks := "### Task 1: A\n\nFlow: Librarian lists loans (trace: TestList (edge case); query-count: TestCount (n+1))\n\n" +
		"### Task 2: B\n\nFlow: Guest reserves a book (trace: T2; query-count: none: r)\n"
	if f, n := checkPlan(t, root, planDoc(tasks)); len(f) != 0 {
		t.Fatalf("%s %v", texts(f), n)
	}
}

func TestPlanOtherHeadingEndsTask(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	tasks := goodTasks + "\n### Notes\n\nFlow: Librarian lists loans (trace: T; query-count: C)\n"
	f, _ := checkPlan(t, root, planDoc(tasks))
	if len(f) != 1 || !strings.Contains(f[0].Text, "outside a `### Task N:` section") {
		t.Fatalf("%s", texts(f))
	}
}

func TestPlanThreeOwners(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	tasks := goodTasks + "\n### Task 3: C\n\nFlow: Librarian lists loans (trace: T3; query-count: C3)\n\n### Task 4: D\n\nFlow: Librarian lists loans (trace: T4; query-count: C4)\n"
	f, _ := checkPlan(t, root, planDoc(tasks))
	if len(f) != 2 || !strings.Contains(f[0].Text, "Task 3") || !strings.Contains(f[1].Text, "Task 4") {
		t.Fatalf("%s", texts(f))
	}
}

func TestPlanSpecPathEscapesRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	put(t, outside, "a.md", planSpec)
	for _, p := range []string{"../a.md", "../../../../" + strings.TrimPrefix(outside, "/") + "/a.md", outside + "/a.md"} {
		t.Run(p, func(t *testing.T) {
			put(t, root, "docs/plans/p.md", "# Plan\n\n**Spec:** `"+p+"`\n\n"+goodTasks)
			f, n, err := CheckPlan(context.Background(), root, "docs/plans/p.md", DefaultGlobs())
			if err != nil || len(f) != 0 || len(n) != 1 || !strings.Contains(n[0].Text, "outside the root") {
				t.Fatalf("%q: %s %v %v", p, texts(f), n, err)
			}
		})
	}
}

func planWithSpecLine(specLine, tasks string) string {
	return "# Plan\n\n**Spec:** " + specLine + "\n\n" + tasks
}

func TestPlanSpecMarkdownLink(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/x.md", planSpec)
	// a link is relative to the plan's own folder; the words in the link text are not the path
	f, n := checkPlan(t, root, planWithSpecLine("[Screen 6 design](../specs/x.md)", "### Task 1: A\n\nFlow: Librarian lists loans (trace: T; query-count: C)\n"))
	if len(n) != 0 || len(f) != 1 || !strings.Contains(f[0].Text, `"Guest reserves a book"`) {
		t.Fatalf("SPEC-08 must run on the linked spec: %s %v", texts(f), n)
	}
	if f, n := checkPlan(t, root, planWithSpecLine("[Screen 6 design](../specs/x.md)", goodTasks)); len(f) != 0 || len(n) != 0 {
		t.Fatalf("%s %v", texts(f), n)
	}
}

func TestPlanSpecMarkdownLinkFragment(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/x.md", planSpec)
	for _, line := range []string{"[design](../specs/x.md#screens)", "[design](<../specs/x.md#screens>)", `[design](../specs/x.md "title")`} {
		t.Run(line, func(t *testing.T) {
			if f, n := checkPlan(t, root, planWithSpecLine(line, goodTasks)); len(f) != 0 || len(n) != 0 {
				t.Fatalf("%s: %s %v", line, texts(f), n)
			}
		})
	}
}

func TestPlanSpecMarkdownLinkEscapes(t *testing.T) {
	root := t.TempDir()
	for _, line := range []string{"[d](../../../a.md)", "[d](/etc/a.md)", "[d](../../../../../../../../etc/a.md#x)"} {
		t.Run(line, func(t *testing.T) {
			f, n := checkPlan(t, root, planWithSpecLine(line, goodTasks))
			if len(f) != 0 || len(n) != 1 || !strings.Contains(n[0].Text, "outside the root") {
				t.Fatalf("%s: %s %v", line, texts(f), n)
			}
		})
	}
}

func TestPlanSpecUnreadableNoteText(t *testing.T) {
	root := t.TempDir()
	_, n := checkPlan(t, root, planWithSpecLine("[Screen 6 design](../specs/gone.md)", goodTasks))
	want := "SPEC-08 not checked: the spec docs/specs/gone.md named in the **Spec:** line cannot be read: write `**Spec:** <path from the project root>`, or `**Spec:** none: <reason>` for a plan without a spec"
	if len(n) != 1 || n[0].Text != want {
		t.Fatalf("%v", n)
	}
	// the backtick and word forms stay relative to the root
	_, n = checkPlan(t, root, planWithSpecLine("`docs/specs/gone.md` (draft)", goodTasks))
	if len(n) != 1 || n[0].Text != want {
		t.Fatalf("%v", n)
	}
	_, n = checkPlan(t, root, planWithSpecLine("docs/specs/gone.md", goodTasks))
	if len(n) != 1 || n[0].Text != want {
		t.Fatalf("%v", n)
	}
}

func TestPlanFlowNameContainingTrace(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	tasks := "### Task 1: A\n\nFlow: Librarian lists loans (trace: desk) (trace: TestList; query-count: none: no reads)\n\n" +
		"### Task 2: B\n\nFlow: Guest reserves a book (trace: T2; query-count: none: r)\n"
	f, n := checkPlan(t, root, planDoc(tasks))
	if len(n) != 0 || len(f) != 2 || !strings.Contains(texts(f), `"Librarian lists loans (trace: desk)"`) {
		t.Fatalf("the flow name keeps its own (trace: ...): %s %v", texts(f), n)
	}
	name, trace, query, ok := parseFlowLine("Flow: Return (trace: desk) (trace: TestReturn; query-count: none: no reads)")
	if !ok || name != "Return (trace: desk)" || trace != "TestReturn" || query != "none: no reads" {
		t.Fatalf("%q %q %q %v", name, trace, query, ok)
	}
}

func TestPlanSpecLinkWithBracketAndParen(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a (draft).md", planSpec)
	for _, line := range []string{`[spec \[v2\]](../specs/a (draft).md)`, `[spec](<../specs/a (draft).md>)`, `[spec](../specs/a (draft).md "title")`, `[spec \[v2\]](../specs/a (draft).md#x)`} {
		t.Run(line, func(t *testing.T) {
			if f, n := checkPlan(t, root, planWithSpecLine(line, goodTasks)); len(f) != 0 || len(n) != 0 {
				t.Fatalf("%s: %s %v", line, texts(f), n)
			}
		})
	}
}

func TestPlanSpecLinkParenTitle(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	for _, line := range []string{`[x](../specs/a.md "title")`, `[x](../specs/a.md (title))`, `[x](../specs/a.md 'title')`} {
		t.Run(line, func(t *testing.T) {
			if f, n := checkPlan(t, root, planWithSpecLine(line, goodTasks)); len(f) != 0 || len(n) != 0 {
				t.Fatalf("%s: %s %v", line, texts(f), n)
			}
		})
	}
}

func TestPlanSpecLinkAngleBracketKeepsParen(t *testing.T) {
	root := t.TempDir()
	// two specs: "a" owns one flow, "a (draft)" owns two; which one is read shows in the findings
	put(t, root, "docs/specs/a", planSpec)
	put(t, root, "docs/specs/a (draft)", strings.Replace(planSpec, "| Guest reserves a book | `Mod.Real` (new) | /guest | guest | x | x | x | x |\n", "", 1))
	oneFlow := "### Task 1: A\n\nFlow: Librarian lists loans (trace: T; query-count: C)\n"
	// angle brackets keep the parenthesis: the spec "a (draft)" has one flow, all owned
	if f, n := checkPlan(t, root, planWithSpecLine("[x](<../specs/a (draft)>)", oneFlow)); len(f) != 0 || len(n) != 0 {
		t.Fatalf("angle form must read %q: %s %v", "a (draft)", texts(f), n)
	}
	// the bare form reads "a" (the parenthesis is a title); that spec has a second, unowned flow
	f, _ := checkPlan(t, root, planWithSpecLine("[x](../specs/a (draft))", oneFlow))
	if len(f) != 1 || !strings.Contains(f[0].Text, `"Guest reserves a book"`) {
		t.Fatalf("bare form must read %q: %s", "a", texts(f))
	}
}

func TestPlanNoUIWithoutFlowTableIsSilent(t *testing.T) {
	cases := []struct{ name, spec string }{
		{"structure table", noUISpec},
		{"structure line", structureNA},
		{"no section at all", "# T\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			put(t, root, "docs/specs/a.md", c.spec)
			put(t, root, "docs/plans/p.md", planDoc("### Task 1: x\n"))
			f, n, err := CheckPlan(t.Context(), root, "docs/plans/p.md", Globs{NoUI: true})
			if err != nil || len(f) != 0 || len(n) != 0 {
				t.Errorf("CheckPlan(no UI, %s) = %v, %v, %v; want nothing", c.name, f, n, err)
			}
		})
	}
	t.Run("a flow table is still checked", func(t *testing.T) {
		root := t.TempDir()
		put(t, root, "docs/specs/a.md", planSpec)
		put(t, root, "docs/plans/p.md", planDoc("### Task 1: x\n"))
		f, _, err := CheckPlan(t.Context(), root, "docs/plans/p.md", Globs{NoUI: true})
		if err != nil || len(f) != 2 {
			t.Errorf("CheckPlan(no UI, flow table) = %v, %v; want 2 SPEC-08 findings", f, err)
		}
	})
}
