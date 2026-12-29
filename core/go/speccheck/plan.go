package speccheck

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
)

var (
	specHeader  = regexp.MustCompile(`^\*\*Spec:\*\*\s*(.*)$`)
	backtickRef = regexp.MustCompile("`([^`]+)`")
	taskHeading = regexp.MustCompile(`^###\s+Task\s+(\d+)\b`)
	// specNone is the value `none` or `none: <reason>` of a plan that has no spec.
	specNone = regexp.MustCompile(`^none(?::(.*))?$`)
	// specNoneNear is a near-miss of that form (`None: x`, `none - x`, `NONE`): it gets the form
	// note, not "cannot be read". A path that only starts with "none" (`none-spec.md`) stays a path.
	specNoneNear = regexp.MustCompile(`(?i)^none(?:[\s:]|$)`)
)

// notPlanned matches what an elsewhere line says while no plan owns its flow; the group is the reason.
var notPlanned = regexp.MustCompile(`^not planned yet(?::(.*))?$`)

// notPlannedNear is a near miss of that form (`Not planned yet, later`): it gets the form, not "cannot be read".
var notPlannedNear = regexp.MustCompile(`(?i)^not planned\b`)

const elsewhereSyntax = "`Flow: <flow name> (elsewhere: <plan file>)`, or `(elsewhere: not planned yet: <reason>)` while no plan owns it"

const flowSyntax = "`Flow: <flow name> (trace: <test name>; query-count: <test name>)`, with `query-count: none: <reason>` when no work grows per row"

// specForm ends a note about a plan whose spec cannot be found: what to write, since the note stops
// a commit (exit code 3).
const specForm = ": write `**Spec:** <path from the project root>`, or `**Spec:** none: <reason>` for a plan without a spec"

// CheckPlan reads root/rel (a plan) and its spec (the `**Spec:**` header line, relative to root)
// and returns the SPEC-08 findings, and one note per flow that no plan owns yet. Without a `**Spec:**` line, with a spec that is missing,
// unreadable or without the flow section, or with `**Spec:** none` without a reason, SPEC-08 is
// not checked: one note, never a finding. `**Spec:** none: <reason>` (a plan without a spec) is
// silent, and so is, with g.NoUI, a spec without a flow table. The error is for a cancelled context.
func CheckPlan(ctx context.Context, root, rel string, g Globs) ([]Finding, []Note, error) {
	data, small, err := ReadCapped(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		LogSkipped(ctx, rel, err)
		return nil, []Note{{Rel: rel, Text: "not checked: cannot read the file", Transient: true, Unchecked: true}}, nil
	}
	readSpec := func(p string) ([]byte, bool, error) {
		return ReadCapped(filepath.Join(root, filepath.FromSlash(p)))
	}
	return checkPlanData(ctx, rel, path.Dir(rel), data, small, g, readers{spec: readSpec, plan: readSpec})
}

type owner struct {
	task string
	line int
}

// readers read the files a plan names (relative to the root, with "/" separators): its spec, and the plan
// that builds a flow elsewhere.
type readers struct {
	spec, plan func(string) ([]byte, bool, error)
}

// checkPlanData is CheckPlan on a plan already read (planDir: the plan's folder relative to the root).
func checkPlanData(ctx context.Context, rel, planDir string, data []byte, small bool, g Globs, read readers) ([]Finding, []Note, error) {
	if !small {
		return []Finding{{rel, 1, "SPEC-08", "too large to check"}}, nil, nil
	}
	// Nothing was missed where SPEC-08 has nothing to say: a project without a UI, a plan that is
	// history, the README of the plans.
	state, _ := SpecStatus(data)
	due := !g.NoUI && state != "history" && !strings.EqualFold(path.Base(rel), "README.md")
	skip := func(why string) ([]Finding, []Note, error) {
		return nil, []Note{{Rel: rel, Text: "SPEC-08 not checked: " + why, Unchecked: due}}, nil
	}
	plan := scanPlan(string(data))
	if plan.specLine == 0 {
		return skip("the plan has no **Spec:** line" + specForm)
	}
	if plan.specNone {
		if plan.noneReason == "" {
			return skip("`**Spec:** none` gives no reason: write `**Spec:** none: <reason>`")
		}
		return nil, nil, nil // `**Spec:** none: <reason>`: a plan without a spec, accepted and silent
	}
	if plan.specNoneNear {
		return skip("the **Spec:** line is not in the form for a plan without a spec: write `**Spec:** none: <reason>`")
	}
	if plan.specPath == "" {
		return skip("the **Spec:** line names no spec path" + specForm)
	}
	specRel, inside := planSpecRel(planDir, plan.specPath, plan.specIsLink)
	if !inside {
		return skip(fmt.Sprintf("the spec path %s in the **Spec:** line is outside the root", specRel) + specForm)
	}
	specData, specSmall, err := read.spec(specRel)
	if err != nil {
		LogSkipped(ctx, specRel, err)
		return skip(fmt.Sprintf("the spec %s named in the **Spec:** line cannot be read", specRel) + specForm)
	}
	if !specSmall {
		return skip(fmt.Sprintf("the spec %s is too large to read", specRel))
	}
	spec, broken := ParseSpec(specRel, specData)
	if len(spec.Rows) == 0 {
		if g.NoUI { // a project without a UI has no flows to own
			return nil, nil, nil
		}
		// The spec says that it has none, or is history: the plan owns no flow. Else SPEC-01 reports
		// it, but only in a run on the spec, so this one could not check the plan.
		if state, _ := SpecStatus(specData); len(broken) > 0 && state != "history" {
			return skip(fmt.Sprintf("the spec %s has no flow table: add it there, or its line \"Screens, actors and data flow: not applicable: <reason>\"", specRel))
		}
		return nil, []Note{{Rel: rel, Text: fmt.Sprintf("SPEC-08 not checked: the spec %s has no flow table", specRel)}}, nil
	}
	want := map[string]bool{}
	var order []string
	for _, row := range spec.Rows {
		name := strings.TrimSpace(row.Cells["Flow"])
		if name != "" && !want[name] {
			want[name] = true
			order = append(order, name)
		}
	}
	fc := flowCheck{rel: rel, specRel: specRel, want: want, owners: map[string][]owner{}, elsewhere: map[string]int{}}
	fc.ownedBy = func(p, flow string) string { return ownedBy(ctx, p, flow, specRel, read.plan) }
	fc.planDir = planDir
	for _, fl := range plan.flows {
		if err := ctx.Err(); err != nil {
			return fc.out, fc.notes, err
		}
		fc.line(fl)
	}
	for _, name := range order {
		fc.owned(name, plan.specLine)
	}
	return fc.out, fc.notes, nil
}

// ownedBy is why the plan p (relative to the root) does not own the flow of the spec specRel, ""
// when one of its tasks does.
func ownedBy(ctx context.Context, p, flow, specRel string, read func(string) ([]byte, bool, error)) string {
	data, small, err := read(p)
	if err != nil {
		LogSkipped(ctx, p, err)
		return "cannot be read"
	}
	if !small {
		return "is too large to read"
	}
	other := scanPlan(string(data))
	if own, inside := planSpecRel(path.Dir(p), other.specPath, other.specIsLink); other.specPath == "" || !inside || own != specRel {
		return "is no plan of the spec " + specRel
	}
	for _, fl := range other.flows {
		if _, isElsewhere := cutElsewhere(fl.text); isElsewhere || fl.task == "" {
			continue
		}
		if name, _, _, ok := parseFlowLine(fl.text); ok && name == flow {
			return ""
		}
	}
	return "has no task that owns it"
}

// flowLine is one `Flow:` line of a plan.
type flowLine struct {
	n    int
	task string // "" outside a task section
	text string
}

// planScan is what checkPlanData reads from a plan: its first **Spec:** line (0: none) and the
// flow lines outside code fences. specNone marks the value `none` or `none: <reason>` (a plan
// without a spec; noneReason is the trimmed reason, "" when it has none).
type planScan struct {
	specLine   int
	specPath   string
	specIsLink bool
	specNone   bool
	noneReason string
	// specNoneNear marks a near-miss of the none form (see specNoneNear).
	specNoneNear bool
	flows        []flowLine
}

// scanPlan reads the **Spec:** line and the flow lines of a plan's text, each flow line with the
// task section it stands in.
func scanPlan(text string) planScan {
	var out planScan
	var fence mdscan.Fence
	task := ""
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if fence.Step(line) {
			continue
		}
		if m := specHeader.FindStringSubmatch(trimmed); m != nil && out.specLine == 0 {
			out.specLine = i + 1
			if n := specNone.FindStringSubmatch(strings.TrimSpace(m[1])); n != nil {
				out.specNone, out.noneReason = true, strings.TrimSpace(n[1])
				continue
			}
			if specNoneNear.MatchString(strings.TrimSpace(m[1])) {
				out.specNoneNear = true
				continue
			}
			out.specPath, out.specIsLink = parseSpecRef(m[1])
			continue
		}
		if m := taskHeading.FindStringSubmatch(trimmed); m != nil {
			task = "Task " + m[1]
			continue
		}
		if isHeading(trimmed, 3) { // a heading of level 1 to 3 that is not a Task heading ends the task
			task = ""
			continue
		}
		if strings.HasPrefix(trimmed, "Flow:") {
			out.flows = append(out.flows, flowLine{i + 1, task, trimmed})
		}
	}
	return out
}

// planSpecRel is the root-relative slash path of the spec a plan names (a Markdown link is
// relative to the plan's folder planDir) and whether it stays inside the root.
func planSpecRel(planDir, specPath string, isLink bool) (string, bool) {
	specRel := filepath.ToSlash(specPath)
	if isLink && !path.IsAbs(specRel) && !filepath.IsAbs(specPath) {
		specRel = path.Join(planDir, specRel)
	}
	specRel = path.Clean(specRel)
	if path.IsAbs(specRel) || filepath.IsAbs(specPath) || specRel == ".." || strings.HasPrefix(specRel, "../") {
		return specRel, false
	}
	return specRel, true
}

// flowCheck collects the SPEC-08 findings of one plan against the flows its spec wants.
type flowCheck struct {
	rel, specRel string
	want         map[string]bool
	owners       map[string][]owner
	elsewhere    map[string]int // the line that says that another plan builds the flow
	planDir      string
	ownedBy      func(plan, flow string) string // see ownedBy
	out          []Finding
	notes        []Note
}

func (fc *flowCheck) add(line int, format string, a ...any) {
	fc.out = append(fc.out, Finding{fc.rel, line, "SPEC-08", fmt.Sprintf(format, a...)})
}

// line checks one flow line and records its task as an owner of the flow.
func (fc *flowCheck) line(fl flowLine) {
	if at, ok := cutElsewhere(fl.text); ok {
		fc.lineElsewhere(fl, at)
		return
	}
	name, trace, query, ok := parseFlowLine(fl.text)
	if !ok {
		fc.add(fl.n, "malformed flow line; write %s", flowSyntax)
		return
	}
	if fl.task == "" {
		fc.add(fl.n, "flow line %q is outside a `### Task N:` section", name)
		return
	}
	if !fc.want[name] {
		fc.add(fl.n, "%s owns a flow %q that the spec does not have (spec: %s)", fl.task, name, fc.specRel)
		return
	}
	if trace == "" {
		fc.add(fl.n, "flow %q has no trace test: write `trace: <test name>`", name)
	}
	switch {
	case query == "":
		fc.add(fl.n, "flow %q has no query-count: write `query-count: <test name>` or `query-count: none: <reason>`", name)
	case query == "none" || strings.HasPrefix(query, "none:") && strings.TrimSpace(strings.TrimPrefix(query, "none:")) == "":
		fc.add(fl.n, "flow %q has `query-count: none` without a reason: write `query-count: none: <reason>`", name)
	}
	fc.owners[name] = append(fc.owners[name], owner{fl.task, fl.n})
}

// lineElsewhere checks a line about a flow that this plan does not build.
func (fc *flowCheck) lineElsewhere(fl flowLine, at elsewhere) {
	if at.flow == "" || at.where == "" {
		fc.add(fl.n, "malformed flow line; write %s", elsewhereSyntax)
		return
	}
	if fl.task != "" {
		fc.add(fl.n, "the line that the flow %q is built elsewhere stands in %s: put it outside the tasks, under a heading of its own", at.flow, fl.task)
		return
	}
	if !fc.want[at.flow] {
		fc.add(fl.n, "the spec %s does not have the flow %q", fc.specRel, at.flow)
		return
	}
	if first, twice := fc.elsewhere[at.flow]; twice {
		fc.add(fl.n, "the flow %q is named as built elsewhere twice (line %d)", at.flow, first)
		return
	}
	fc.elsewhere[at.flow] = fl.n
	if m := notPlanned.FindStringSubmatch(at.where); m != nil {
		if strings.TrimSpace(m[1]) == "" {
			fc.add(fl.n, "the flow %q is not planned yet, without a reason: write `(elsewhere: not planned yet: <reason>)`", at.flow)
			return
		}
		fc.notes = append(fc.notes, Note{Rel: fc.rel, Text: fmt.Sprintf("no plan owns the flow %q yet: %s", at.flow, strings.TrimSpace(m[1]))})
		return
	}
	if notPlannedNear.MatchString(at.where) {
		fc.add(fl.n, "the flow %q is not planned yet, in another form: write `(elsewhere: not planned yet: <reason>)`", at.flow)
		return
	}
	target, isLink := parseSpecRef(at.where)
	p, inside := planSpecRel(fc.planDir, target, isLink)
	if !inside {
		fc.add(fl.n, "the plan %s, named for the flow %q, is outside the root", p, at.flow)
		return
	}
	if why := fc.ownedBy(p, at.flow); why != "" {
		fc.add(fl.n, "the plan %s, named for the flow %q, %s", p, at.flow, why)
	}
}

// owned checks that exactly one task owns the flow name of the spec (specLine: the plan's
// **Spec:** line, where a flow without an owner is reported).
func (fc *flowCheck) owned(name string, specLine int) {
	own := fc.owners[name]
	line, isElsewhere := fc.elsewhere[name]
	if isElsewhere && len(own) > 0 {
		fc.add(line, "the flow %q is named as built elsewhere, and %s owns it (line %d): keep one of the two lines", name, own[0].task, own[0].line)
	}
	switch {
	case len(own) == 0 && isElsewhere:
	case len(own) == 0:
		fc.add(specLine, "no task owns the flow %q of %s; give one task the line `Flow: %s (trace: <test>; query-count: <test>)`, or, when another plan builds it, write `Flow: %s (elsewhere: <plan file>)` outside the tasks", name, fc.specRel, name, name)
	case len(own) > 1:
		for _, extra := range own[1:] {
			fc.add(extra.line, "the flow %q has more than one owner (%s at line %d, %s at line %d); exactly one task owns it", name, own[0].task, own[0].line, extra.task, extra.line)
		}
	}
}

// elsewhere is what a line `Flow: <name> (elsewhere: <where>)` says.
type elsewhere struct{ flow, where string }

// cutElsewhere reads such a line. A line with a trace or a query-count part is a task's own line.
func cutElsewhere(text string) (elsewhere, bool) {
	if strings.Contains(text, "(trace:") || strings.Contains(text, "(query-count:") {
		return elsewhere{}, false
	}
	name, rest, ok := strings.Cut(strings.TrimPrefix(text, "Flow:"), "(elsewhere:")
	if !ok {
		return elsewhere{}, false
	}
	where, closed := strings.CutSuffix(strings.TrimSpace(rest), ")")
	if !closed {
		where = ""
	}
	return elsewhere{strings.TrimSpace(name), strings.TrimSpace(where)}, true
}

// parseFlowLine reads `Flow: <name> (trace: <test>; query-count: <value>)`. ok is false when the
// line has no parenthesised group at all; a missing or empty part comes back as "".
func parseFlowLine(text string) (name, trace, query string, ok bool) {
	body := strings.TrimSpace(strings.TrimPrefix(text, "Flow:"))
	if !strings.HasSuffix(body, ")") {
		return "", "", "", false
	}
	// The group opens at the last " (trace:" (a test name may hold " ("; a flow name may hold
	// " (trace:" itself), else at " (query-count:".
	open := strings.LastIndex(body, " (trace:")
	if open < 0 {
		open = strings.Index(body, " (query-count:")
	}
	if open < 0 {
		return "", "", "", false
	}
	name = strings.TrimSpace(body[:open])
	inner := strings.TrimSuffix(body[open+2:], ")")
	traceText, queryText, hasQuery := strings.Cut(inner, ";")
	traceText = strings.TrimSpace(traceText)
	if !strings.HasPrefix(traceText, "trace:") && !strings.HasPrefix(strings.TrimSpace(inner), "query-count:") {
		return "", "", "", false
	}
	if strings.HasPrefix(traceText, "trace:") {
		trace = strings.TrimSpace(strings.TrimPrefix(traceText, "trace:"))
	} else { // no trace part: the whole inner is the query-count part
		queryText, hasQuery = inner, true
	}
	if hasQuery {
		q := strings.TrimSpace(queryText)
		if strings.HasPrefix(q, "query-count:") {
			query = strings.TrimSpace(strings.TrimPrefix(q, "query-count:"))
		}
	}
	return name, trace, query, name != ""
}

// isHeading reports whether the line is an ATX heading of level 1 to max.
func isHeading(trimmed string, max int) bool {
	n := 0
	for n < len(trimmed) && trimmed[n] == '#' {
		n++
	}
	return n >= 1 && n <= max && len(trimmed) > n && trimmed[n] == ' '
}

// parseSpecRef reads the value of the `**Spec:**` line: a Markdown link gives its target (as
// mdscan.Links reads it; relative to the plan's folder, isLink), else the first backtick span,
// else the first word (both relative to the root).
func parseSpecRef(rest string) (target string, isLink bool) {
	rest = strings.TrimSpace(rest)
	if links := mdscan.Links(rest); len(links) > 0 {
		return links[0].Target, true
	}
	if m := backtickRef.FindStringSubmatch(rest); m != nil {
		return strings.TrimSpace(m[1]), false
	}
	if f := strings.Fields(rest); len(f) > 0 {
		return f[0], false
	}
	return "", false
}
