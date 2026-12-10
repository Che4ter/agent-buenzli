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
	specHeader = regexp.MustCompile(`^\*\*Spec:\*\*\s*(.*)$`)
	// The link text may hold escaped brackets; a bare target holds balanced parentheses as in
	// CommonMark (one level here); a space is also accepted before a paren group, and a group that
	// ends the target is then read as a (title), see linkTitleParen.
	mdLink = regexp.MustCompile(`\[(?:\\.|[^\]\\])*\]\(\s*(<[^>]*>|(?:[^()\s]|\([^()]*\)|\s+\([^()]*\))+)(?:\s+(?:"[^"]*"|'[^']*'))?\s*\)`)
	// linkTitleParen is the CommonMark title form `(title)` the target pattern also matched.
	linkTitleParen = regexp.MustCompile(`\s+\([^()]*\)$`)
	backtickRef    = regexp.MustCompile("`([^`]+)`")
	taskHeading    = regexp.MustCompile(`^###\s+Task\s+(\d+)\b`)
)

const flowSyntax = "`Flow: <flow name> (trace: <test name>; query-count: <test name>)`, with `query-count: none: <reason>` when no work grows per row"

// CheckPlan reads root/rel (a plan) and its spec (the `**Spec:**` header line, relative to root)
// and returns the SPEC-08 findings. Without a `**Spec:**` line, with a spec that is missing,
// unreadable or without the flow section, SPEC-08 is not checked: one note, never a finding. The
// error is for a cancelled context.
func CheckPlan(ctx context.Context, root, rel string) ([]Finding, []Note, error) {
	data, small, err := ReadCapped(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		LogSkipped(rel, err)
		return nil, []Note{{Rel: rel, Text: "not checked: cannot read the file", Transient: true}}, nil
	}
	readSpec := func(p string) ([]byte, bool, error) {
		return ReadCapped(filepath.Join(root, filepath.FromSlash(p)))
	}
	return checkPlanData(ctx, rel, path.Dir(rel), data, small, readSpec)
}

type owner struct {
	task string
	line int
}

// checkPlanData is CheckPlan on a plan already read (planDir: the plan's folder relative to the root); readSpec reads the spec path the plan names
// (relative to the root, with "/" separators).
func checkPlanData(ctx context.Context, rel, planDir string, data []byte, small bool, readSpec func(string) ([]byte, bool, error)) ([]Finding, []Note, error) {
	if !small {
		return []Finding{{rel, 1, "SPEC-08", "too large to check"}}, nil, nil
	}
	skip := func(why string) ([]Finding, []Note, error) {
		return nil, []Note{{Rel: rel, Text: "SPEC-08 not checked: " + why}}, nil
	}
	lines := strings.Split(string(data), "\n")
	var out []Finding
	add := func(line int, format string, a ...any) {
		out = append(out, Finding{rel, line, "SPEC-08", fmt.Sprintf(format, a...)})
	}

	specLine, specPath, specIsLink := 0, "", false
	type flowLine struct {
		n    int
		task string // "" outside a task section
		text string
	}
	var flows []flowLine
	var fence mdscan.Fence
	task := ""
	for i, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if fence.Step(line) {
			continue
		}
		if m := specHeader.FindStringSubmatch(trimmed); m != nil && specLine == 0 {
			specLine = i + 1
			specPath, specIsLink = parseSpecRef(m[1])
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
			flows = append(flows, flowLine{i + 1, task, trimmed})
		}
	}
	if specLine == 0 {
		return skip("the plan has no **Spec:** line")
	}
	if specPath == "" {
		return skip("the **Spec:** line names no spec path")
	}
	specRel := filepath.ToSlash(specPath)
	if specIsLink && !path.IsAbs(specRel) && !filepath.IsAbs(specPath) {
		specRel = path.Join(planDir, specRel) // a Markdown link is relative to the plan's folder
	}
	specRel = path.Clean(specRel)
	if path.IsAbs(specRel) || filepath.IsAbs(specPath) || specRel == ".." || strings.HasPrefix(specRel, "../") {
		return skip(fmt.Sprintf("the spec path %s in the **Spec:** line is outside the root", specRel))
	}
	specData, specSmall, err := readSpec(specRel)
	if err != nil {
		LogSkipped(specRel, err)
		return skip(fmt.Sprintf("the spec %s named in the **Spec:** line cannot be read", specRel))
	}
	if !specSmall {
		return skip(fmt.Sprintf("the spec %s is too large to read", specRel))
	}
	spec, _ := ParseSpec(specRel, specData)
	if len(spec.Rows) == 0 {
		return skip(fmt.Sprintf("the spec %s has no flow table", specRel))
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

	owners := map[string][]owner{}
	for _, fl := range flows {
		if err := ctx.Err(); err != nil {
			return out, nil, err
		}
		name, trace, query, ok := parseFlowLine(fl.text)
		if !ok {
			add(fl.n, "malformed flow line; write %s", flowSyntax)
			continue
		}
		if fl.task == "" {
			add(fl.n, "flow line %q is outside a `### Task N:` section", name)
			continue
		}
		if !want[name] {
			add(fl.n, "%s owns a flow %q that the spec does not have (spec: %s)", fl.task, name, specRel)
			continue
		}
		if trace == "" {
			add(fl.n, "flow %q has no trace test: write `trace: <test name>`", name)
		}
		switch {
		case query == "":
			add(fl.n, "flow %q has no query-count: write `query-count: <test name>` or `query-count: none: <reason>`", name)
		case query == "none" || strings.HasPrefix(query, "none:") && strings.TrimSpace(strings.TrimPrefix(query, "none:")) == "":
			add(fl.n, "flow %q has `query-count: none` without a reason: write `query-count: none: <reason>`", name)
		}
		owners[name] = append(owners[name], owner{fl.task, fl.n})
	}
	for _, name := range order {
		own := owners[name]
		switch {
		case len(own) == 0:
			add(specLine, "no task owns the flow %q of %s; give one task the line `Flow: %s (trace: <test>; query-count: <test>)`", name, specRel, name)
		case len(own) > 1:
			for _, extra := range own[1:] {
				add(extra.line, "the flow %q has more than one owner (%s at line %d, %s at line %d); exactly one task owns it", name, own[0].task, own[0].line, extra.task, extra.line)
			}
		}
	}
	return out, nil, nil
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

// parseSpecRef reads the value of the `**Spec:**` line: a Markdown link `[text](target)` gives the
// target (without a #fragment or <> brackets; relative to the plan's folder, isLink), else the first
// backtick span, else the first word (both relative to the root).
func parseSpecRef(rest string) (target string, isLink bool) {
	rest = strings.TrimSpace(rest)
	if m := mdLink.FindStringSubmatch(rest); m != nil {
		t := m[1]
		if strings.HasPrefix(t, "<") {
			t = strings.TrimSuffix(strings.TrimPrefix(t, "<"), ">")
		} else {
			t = linkTitleParen.ReplaceAllString(t, "")
		}
		if i := strings.IndexByte(t, '#'); i >= 0 {
			t = t[:i]
		}
		return strings.TrimSpace(t), true
	}
	if m := backtickRef.FindStringSubmatch(rest); m != nil {
		return strings.TrimSpace(m[1]), false
	}
	if f := strings.Fields(rest); len(f) > 0 {
		return f[0], false
	}
	return "", false
}
