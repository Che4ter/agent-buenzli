package speccheck

import (
	"strings"
	"testing"
)

// TestPlanFlowElsewhere: a flow that another plan builds, or that no plan owns yet, needs one line outside
// the tasks; the plan it names must own the flow.
func TestPlanFlowElsewhere(t *testing.T) {
	const task1 = "### Task 1: List\n\nFlow: Librarian lists loans (trace: TestList; query-count: TestListCount)\n\n"
	const reserve = "Flow: Guest reserves a book (trace: TestReserve; query-count: none: one row)\n"
	plans := map[string]string{
		"docs/plans/second.md":     planDoc("### Task 1: Reserve\n\n" + reserve),
		"docs/plans/without.md":    planDoc(task1),
		"docs/plans/passes-on.md":  planDoc(task1 + "## Elsewhere\n\nFlow: Guest reserves a book (elsewhere: docs/plans/second.md)\n"),
		"docs/plans/no-task.md":    planDoc(reserve),
		"docs/plans/other-spec.md": strings.Replace(planDoc("### Task 1: Reserve\n\n"+reserve), "specs/a.md", "specs/b.md", 1),
	}
	line := func(where string) string {
		return "## Elsewhere\n\nFlow: Guest reserves a book (elsewhere: " + where + ")\n\n" + task1
	}
	tests := []struct {
		name, tasks string
		finding     string // "" for none; else a part of the one finding
		note        string
	}{
		{"another plan, by path", line("docs/plans/second.md"), "", ""},
		{"another plan, in backticks", line("`docs/plans/second.md`"), "", ""},
		{"another plan, by link", line("[second](second.md)"), "", ""},
		{"not planned yet", line("not planned yet: waits for the import"), "", `no plan owns the flow "Guest reserves a book" yet: waits for the import`},
		{"not planned yet, no reason", line("not planned yet"), "without a reason", ""},
		{"not planned yet, empty reason", line("not planned yet: "), "without a reason", ""},
		{"not planned yet, another form", line("Not planned yet, later"), "in another form", ""},
		{"no such plan", line("docs/plans/gone.md"), "docs/plans/gone.md, named for the flow \"Guest reserves a book\", cannot be read", ""},
		{"a plan outside the root", line("../x.md"), "outside the root", ""},
		{"a plan without the flow", line("docs/plans/without.md"), "has no task that owns it", ""},
		{"a plan that passes it on", line("docs/plans/passes-on.md"), "has no task that owns it", ""},
		{"a plan with the flow outside its tasks", line("docs/plans/no-task.md"), "has no task that owns it", ""},
		{"a plan of another spec", line("docs/plans/other-spec.md"), "is no plan of the spec docs/specs/a.md", ""},
		{"nothing named", line("") + "### Task 2: R\n\n" + reserve, "malformed flow line", ""},
		{"no closing bracket", "Flow: Guest reserves a book (elsewhere: docs/plans/second.md\n\n" + task1 + "### Task 2: R\n\n" + reserve, "malformed flow line", ""},
		{"inside a task", task1 + "Flow: Guest reserves a book (elsewhere: docs/plans/second.md)\n\n### Task 2: R\n\n" + reserve, "outside the tasks", ""},
		{"both ways", line("docs/plans/second.md") + "### Task 2: R\n\n" + reserve, "keep one of the two lines", ""},
		{"twice", "Flow: Guest reserves a book (elsewhere: docs/plans/second.md)\n" + line("docs/plans/second.md"), "twice", ""},
		{"a flow the spec lacks", line("docs/plans/second.md") + "## More\n\nFlow: Guest pays (elsewhere: docs/plans/second.md)\n", `does not have the flow "Guest pays"`, ""},
		{"the word in a query-count reason", task1 + "### Task 2: R\n\nFlow: Guest reserves a book (trace: T; query-count: none: counted (elsewhere: x))\n", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			put(t, root, "docs/specs/a.md", planSpec)
			for p, text := range plans {
				put(t, root, p, text)
			}
			f, n := checkPlan(t, root, planDoc(tc.tasks))
			if (tc.finding == "") != (len(f) == 0) || len(f) > 1 || !strings.Contains(texts(f), tc.finding) {
				t.Errorf("CheckPlan() findings = %q, want %q", texts(f), tc.finding)
			}
			if (tc.note == "") != (len(n) == 0) || len(n) == 1 && (n[0].Text != tc.note || n[0].Unchecked) {
				t.Errorf("CheckPlan() notes = %+v, want %q", n, tc.note)
			}
		})
	}
}

// TestPlanFlowElsewhereStaged: the gate reads the named plan from the index, like the spec.
func TestPlanFlowElsewhereStaged(t *testing.T) {
	root := repo(t)
	put(t, root, "docs/specs/a.md", planSpec)
	put(t, root, "docs/plans/p.md", planDoc("## Elsewhere\n\nFlow: Guest reserves a book (elsewhere: docs/plans/second.md)\n\n"+
		"### Task 1: List\n\nFlow: Librarian lists loans (trace: T; query-count: C)\n"))
	git(t, root, "add", ".")
	put(t, root, "docs/plans/second.md", planDoc("### Task 1: Reserve\n\nFlow: Guest reserves a book (trace: T; query-count: C)\n"))
	if f, _ := staged(t, root); len(f) != 1 || !strings.Contains(f[0].Text, "docs/plans/second.md") || !strings.Contains(f[0].Text, "cannot be read") {
		t.Errorf("the named plan is not staged: findings = %q, want one", texts(f))
	}
	put(t, root, "docs/plans/second.md", "# Plan\n\n**Spec:** none: a draft\n")
	git(t, root, "add", ".")
	put(t, root, "docs/plans/second.md", planDoc("## Elsewhere\n\nFlow: Librarian lists loans (elsewhere: docs/plans/p.md)\n\n"+
		"### Task 1: Reserve\n\nFlow: Guest reserves a book (trace: T; query-count: C)\n"))
	if f, _ := staged(t, root); len(f) != 1 || !strings.Contains(f[0].Text, "is no plan of the spec") {
		t.Errorf("the index holds the draft: findings = %q, want one", texts(f))
	}
	git(t, root, "add", ".")
	if f, _ := staged(t, root); len(f) != 0 {
		t.Errorf("both plans staged: findings = %q, want none", texts(f))
	}
}
