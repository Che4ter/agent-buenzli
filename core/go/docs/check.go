package docs

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
)

// Finding is one breach of the docs format 1 checklist (core/docs-approach/README.md section 8).
// Line is 1-based; 0 means the whole file (a file not read, a missing index).
type Finding struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Rule    string `json:"rule"`
	Message string `json:"message"`
}

// The check's read caps: the guard runs in a project's tests or CI, not in the setup hook, so
// it reads a whole docs tree (rule INPUT-03 still bounds it); a file it does not read is a finding.
const (
	defaultCheckMaxFiles = 10000 // Options.checkMaxFiles lowers it in a test
	checkMaxBytes        = 1 << 20
)

const (
	docsIndexPath     = "docs/README.md"
	decisionsDir      = "docs/decisions"
	decisionIndexPath = "docs/decisions/README.md"
	productLogFile    = "docs/product/decisions.md"
)

var (
	adrFileName = regexp.MustCompile(`^(\d{4})-[^/]+\.md$`)
	isoDay      = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	// adrStatus is the status grammar of approach section 3; partial supersessions may repeat.
	adrStatus  = regexp.MustCompile(`^(?:proposed|accepted|rejected|deprecated|superseded by ADR-\d{4}|accepted(?:; partly superseded by ADR-\d{4} \([^)]+\))+)$`)
	supersedes = regexp.MustCompile(`superseded by ADR-(\d{4})`)
	adrCite    = regexp.MustCompile(`\bADR-(\d{4})\b`)
	// productCite finds the D<n> candidates; productCites keeps those in a citation context.
	productCite = regexp.MustCompile(`D(\d+)`)
	legendLine  = regexp.MustCompile(`(?i)legend`)
)

type fmEntry struct {
	value string
	line  int
}

type adrRecord struct {
	rel, num string
	fm       map[string]fmEntry
	fmEnd    int // the line of the closing ---, 0 without front matter
}

// Check runs the docs format 1 checklist (approach section 8, with sections 2 and 3) on the
// project at root and returns the findings sorted by path and line. It only reads, never follows
// a symlink, and reads CRLF and a UTF-8 byte order mark. The error is an unreadable root or the
// context's.
//
// Checked: a status line on every doc under docs/ (history and decision records exempt, and specs
// and plans, by the [spec] globs, unless buenzli.toml at root records [spec] choice = "playbook";
// see specOrPlan); every current doc listed in docs/README.md (specs, plans and history exempt: the
// index names their folders) and every listed path present; decision records named NNNN-*.md, numbers unique (gaps
// allowed), MADR front matter with status (the section 3 grammar, partial supersession included)
// and date; supersession targets present; every record listed in docs/decisions/README.md with
// its status, every category in its legend; every ADR-NNNN cited in docs/ present, and every
// D<n> in a citation context when docs/product/decisions.md exists (see productCites). Any error
// reading buenzli.toml (an invalid [docs] or [spec] answer among them) is a *ConfigError.
func Check(ctx context.Context, root string) ([]Finding, error) {
	out, _, _, err := runCheck(ctx, root, defaultCheckMaxFiles)
	return out, err
}

// runCheck is Check that also returns the symlinks under docs/ it skipped (never followed, no
// finding; the CLI notes each on stderr). noFormat is true when the project has documents that
// need a status line and every one of them fails status_line: no document uses docs format 1 yet.
func runCheck(ctx context.Context, root string, maxFiles int) (findings []Finding, symlinks []string, noFormat bool, err error) {
	sv, err := readSpecView(root) // one parse for the [spec] answers and globs
	if err != nil {
		return nil, nil, false, &ConfigError{Err: err}
	}
	p, err := collect(ctx, root, sv, readLimits{files: maxFiles, bytes: checkMaxBytes, records: maxFiles})
	if err != nil {
		return nil, nil, false, err
	}
	c := &checker{p: p}
	c.skipped()
	c.records()
	c.statusLines()
	c.docsIndex()
	c.decisionIndex()
	c.citations()
	if c.err != nil {
		return nil, nil, false, c.err
	}
	slices.SortStableFunc(c.out, func(a, b Finding) int {
		if a.Path != b.Path {
			return cmp.Compare(a.Path, b.Path)
		}
		if a.Line != b.Line {
			return cmp.Compare(a.Line, b.Line)
		}
		return cmp.Compare(a.Rule, b.Rule)
	})
	return c.out, c.symlinks, c.statusEligible > 0 && c.statusFailed == c.statusEligible, nil
}

// ConfigError is a buenzli.toml at the root that cannot be read or is refused (an invalid [docs]
// or [spec] answer among them); the CLI exits 2 with its message.
type ConfigError struct{ Err error }

func (e *ConfigError) Error() string { return e.Err.Error() }
func (e *ConfigError) Unwrap() error { return e.Err }

type checker struct {
	p       *probe
	out     []Finding
	recs    []adrRecord
	numbers map[string]bool
	// p.spec: the [spec] globs and whether the project chose the playbook spec format ([spec]
	// choice = "playbook"), so specs and plans are held to the status line too
	// (core/process/rule-delivery.md section 5: the spec format is its own choice).
	symlinks []string // skipped symlinks under docs/
	// statusEligible counts the documents held to a status line, statusFailed those that fail it.
	statusEligible, statusFailed int
	res                          map[string]*regexp.Regexp
	// err is the first pattern that did not compile; runCheck returns it after the checks.
	err error
}

// neverMatches is what re hands back for a pattern that did not compile.
var neverMatches = regexp.MustCompile(`\z.\A`)

// re compiles pattern once per check. A pattern that does not compile is recorded in c.err (the
// first one) and gives a matcher that matches nothing. Every pattern is built from fixed text and
// regexp.QuoteMeta, so this is a defect in the check, reported as an error, never a panic.
func (c *checker) re(pattern string) *regexp.Regexp {
	if r, ok := c.res[pattern]; ok {
		return r
	}
	r, err := regexp.Compile(pattern)
	if err != nil {
		if c.err == nil {
			c.err = fmt.Errorf("docs check: pattern %q: %w", pattern, err)
		}
		r = neverMatches
	}
	if c.res == nil {
		c.res = map[string]*regexp.Regexp{}
	}
	c.res[pattern] = r
	return r
}

func (c *checker) add(rel string, line int, rule, format string, args ...any) {
	c.out = append(c.out, Finding{Path: rel, Line: line, Rule: rule, Message: fmt.Sprintf(format, args...)})
}

// isRecordFile: a Markdown file directly in docs/decisions/ other than its index and the
// project's copy of the record template (adr-template.md, which the index links).
func isRecordFile(rel string) bool {
	return path.Dir(rel) == decisionsDir && path.Base(rel) != "README.md" && !isTemplateCopy(rel)
}

// isTemplateCopy: a template copy in docs/decisions/ (a name with "template"); it carries
// placeholders, no status line and no number, and is not checked.
func isTemplateCopy(rel string) bool {
	return path.Dir(rel) == decisionsDir && strings.Contains(strings.ToLower(path.Base(rel)), "template")
}

// skipped turns every file of docs/ the probe did not read into a finding: the guard cannot vouch
// for it. The files past the cap are one finding on docs. A symlink is the exception: it is
// never followed and adds no finding, only a note (inventory still lists it as skipped).
func (c *checker) skipped() {
	for _, s := range c.p.skipped {
		rel, reason, _ := strings.Cut(s, ": ")
		if rel != "docs" && !strings.HasPrefix(rel, "docs/") {
			continue
		}
		if strings.HasPrefix(reason, "symlink") {
			c.symlinks = append(c.symlinks, rel)
			continue // never followed, and not a breach: the guard would stay red forever
		}
		rule := "status_line"
		if isRecordFile(rel) {
			rule = "adr_front_matter"
		}
		c.add(rel, 0, rule, "%s; not checked", reason)
	}
	if c.p.overflow > 0 {
		c.add("docs", 0, "status_line", "%s beyond the cap of %d; not checked", moreFiles(c.p.overflow), c.p.maxFiles)
	}
}

func (c *checker) records() {
	c.numbers = map[string]bool{}
	first := map[string]string{}
	for _, rel := range c.p.md {
		if !isRecordFile(rel) {
			continue
		}
		m := adrFileName.FindStringSubmatch(path.Base(rel))
		if m == nil {
			c.add(rel, 1, "adr_name", "a decision record is named NNNN-<slug>.md")
			continue
		}
		num := m[1]
		if other, ok := first[num]; ok {
			c.add(rel, 1, "adr_number_reused", "ADR-%s is also %s; numbers are never reused", num, other)
		} else {
			first[num] = rel
		}
		c.numbers[num] = true
		data, ok := c.p.data[rel]
		if !ok {
			continue
		}
		r := adrRecord{rel: rel, num: num}
		r.fm, r.fmEnd, _ = frontMatterFields(string(data))
		c.recs = append(c.recs, r)
		if r.fmEnd == 0 {
			c.add(rel, 1, "adr_front_matter", "no MADR front matter (--- block with status and date)")
			continue
		}
		st, hasStatus := r.fm["status"]
		switch {
		case !hasStatus || st.value == "":
			c.add(rel, 1, "adr_front_matter", "front matter has no status")
		case !adrStatus.MatchString(st.value):
			c.add(rel, st.line, "adr_front_matter", "status %q is not proposed, accepted, rejected, deprecated, superseded by ADR-NNNN or accepted; partly superseded by ADR-NNNN (<what>)", st.value)
		}
		if d, ok := r.fm["date"]; !ok || d.value == "" {
			c.add(rel, 1, "adr_front_matter", "front matter has no date")
		} else if !isoDay.MatchString(d.value) {
			c.add(rel, d.line, "adr_front_matter", "date %q is not YYYY-MM-DD", d.value)
		}
	}
	for _, r := range c.recs {
		st := r.fm["status"]
		for _, m := range supersedes.FindAllStringSubmatch(st.value, -1) {
			if !c.numbers[m[1]] {
				c.add(r.rel, st.line, "supersedes_missing", "ADR-%s does not exist", m[1])
			}
		}
	}
}

// frontMatterLines is the one front matter reader of scan and check (mdscan.FrontMatter, shared
// with spec-check, the setup check and fetch-rules).
func frontMatterLines(text string) (lines []string, body int, ok bool) {
	return mdscan.FrontMatter(text)
}

// frontMatterFields reads the `key: value` lines of the front matter with their 1-based line
// numbers; an indented line (a nested value) and a `#` comment line are not fields, and a value
// goes through yamlScalar. end is the closer's line.
func frontMatterFields(text string) (fm map[string]fmEntry, end int, ok bool) {
	lines, end, ok := frontMatterLines(text)
	if !ok {
		return nil, 0, false
	}
	fm = map[string]fmEntry{}
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		fm[strings.TrimSpace(k)] = fmEntry{value: yamlScalar(v), line: i + 2}
	}
	return fm, end, true
}

// yamlScalar reads one YAML scalar value: a double-quoted value is unquoted with the escapes \"
// and \\ (other escapes stay as written), a single-quoted value with a doubled quote read as one, and a
// comment after the closing quote is dropped (other text there keeps the raw value, which no
// grammar accepts); an unquoted value is cut at a ` #` comment
// and trimmed. An unterminated quote is read as an unquoted value.
func yamlScalar(v string) string {
	v = strings.TrimSpace(v)
	if v != "" && (v[0] == '"' || v[0] == '\'') {
		if s, rest, ok := unquote(v); ok {
			// after the closing quote only blanks or a comment may follow; other text makes
			// the line invalid YAML, so the raw value is kept for the grammar check to flag
			if r := strings.TrimSpace(rest); r == "" || strings.HasPrefix(r, "#") {
				return s
			}
			return v
		}
	}
	if strings.HasPrefix(v, "#") {
		return ""
	}
	if j := yamlComment.FindStringIndex(v); j != nil {
		v = v[:j[0]]
	}
	return strings.TrimSpace(v)
}

var yamlComment = regexp.MustCompile(`[ \t]#`)

// unquote reads the quoted scalar at the start of v and returns the text after its closing
// quote; ok is false without a closing quote.
func unquote(v string) (string, string, bool) {
	q := v[0]
	var b strings.Builder
	for i := 1; i < len(v); i++ {
		c := v[i]
		switch {
		case q == '"' && c == '\\' && i+1 < len(v) && (v[i+1] == '"' || v[i+1] == '\\'):
			b.WriteByte(v[i+1])
			i++
		case q == '\'' && c == '\'' && i+1 < len(v) && v[i+1] == '\'':
			b.WriteByte('\'')
			i++
		case c == q:
			return b.String(), v[i+1:], true
		default:
			b.WriteByte(c)
		}
	}
	return "", "", false
}

// exempt: under a history folder (approach section 2).
func underHistory(rel string) bool { return inSegment(rel, "history") }

// specOrPlan: a spec or plan file by the [spec] globs (specView.specOrPlan).
func (c *checker) specOrPlan(rel string) bool { return c.p.spec.specOrPlan(rel) }

func (c *checker) statusLines() {
	for _, rel := range c.p.md {
		data, ok := c.p.data[rel]
		if !ok || !c.p.statusEligible(rel) {
			continue
		}
		c.statusEligible++
		if _, ok := speccheck.SpecStatus(data); !ok {
			c.statusFailed++
			c.add(rel, 1, "status_line", "the first line is not `> **Status (YYYY-MM-DD):** current — …` or `history — …`")
		}
	}
}

// linkLines are the relative link targets of a Markdown file with the line of their first use.
func linkLines(rel string, data []byte) (targets []string, line map[string]int) {
	line = map[string]int{}
	for i, l := range strings.Split(string(data), "\n") {
		for t := range linkTargets(rel, []byte(l)) {
			if _, seen := line[t]; !seen {
				line[t] = i + 1
				targets = append(targets, t)
			}
		}
	}
	slices.Sort(targets)
	return targets, line
}

// deadLinks reports every relative link of an index that points at nothing.
func (c *checker) deadLinks(index string, data []byte) map[string]int {
	targets, line := linkLines(index, data)
	for _, t := range targets {
		if t == ".." || strings.HasPrefix(t, "../") {
			continue // outside the root: not this guard's business
		}
		if _, err := os.Lstat(filepath.Join(c.p.root, filepath.FromSlash(t))); err != nil {
			c.add(index, line[t], "index_dead", "%s does not exist", t)
		}
	}
	return line
}

func (c *checker) docsIndex() {
	data, ok := c.p.data[docsIndexPath]
	if !ok {
		if !c.wasSkipped(docsIndexPath) {
			c.add(docsIndexPath, 0, "index_missing", "no docs index: every current doc is listed in docs/README.md")
		}
		return
	}
	listed := c.deadLinks(docsIndexPath, data)
	for _, rel := range c.p.md {
		d, ok := c.p.data[rel]
		if !ok || rel == docsIndexPath || isRecordFile(rel) || underHistory(rel) ||
			// The folder exemption stays beside specOrPlan: a spec split into a folder under specs/ is
			// no spec file (so it needs a status line) but the index still names only its folder.
			inSegment(rel, "specs") || inSegment(rel, "plans") || c.specOrPlan(rel) {
			continue
		}
		if st, ok := speccheck.SpecStatus(d); !ok || st != "current" {
			continue
		}
		if _, ok := listed[rel]; !ok {
			c.add(rel, 1, "index_missing", "a current doc not listed in %s", docsIndexPath)
		}
	}
}

func (c *checker) wasSkipped(rel string) bool {
	for _, s := range c.p.skipped {
		if strings.HasPrefix(s, rel+": ") {
			return true
		}
	}
	return false
}

func (c *checker) decisionIndex() {
	hasRecords := false
	for _, rel := range c.p.md {
		hasRecords = hasRecords || isRecordFile(rel)
	}
	if !hasRecords {
		return
	}
	data, ok := c.p.data[decisionIndexPath]
	if !ok {
		if !c.wasSkipped(decisionIndexPath) {
			c.add(decisionIndexPath, 0, "index_missing", "no decision index for the records in %s", decisionsDir)
		}
		return
	}
	c.deadLinks(decisionIndexPath, data)
	lines := strings.Split(string(data), "\n")
	legend := legendText(lines)
	for _, r := range c.recs {
		row := c.recordRow(lines, r)
		st := r.fm["status"]
		switch {
		case row < 0:
			c.add(r.rel, 1, "index_missing", "not listed in %s", decisionIndexPath)
		case st.value != "" && !c.rowHasStatus(lines, row, statusKey(st.value)):
			c.add(r.rel, st.line, "index_missing", "%s lists it without its status %q", decisionIndexPath, statusKey(st.value))
		}
		if cat, ok := r.fm["category"]; ok && cat.value != "" &&
			!c.re(`(^|[^\w-])`+regexp.QuoteMeta(cat.value)+`([^\w-]|$)`).MatchString(legend) {
			c.add(r.rel, cat.line, "index_missing", "category %q is not in the legend of %s", cat.value, decisionIndexPath)
		}
	}
}

// statusKey is the word of a status an index row shows: the first word ("accepted" also for a
// partly superseded record, whose decision stands).
func statusKey(status string) string {
	f := strings.FieldsFunc(status, func(r rune) bool { return r == ' ' || r == ';' })
	if len(f) == 0 {
		return status
	}
	return f[0]
}

// recordRow is the index (in lines) of the record's row, -1 without one: the first table row whose
// first cell links the record or holds its ADR-NNNN (bold or code markup tolerated); without one,
// the first index item (a table row or a list item) that links the record or names its id
// anywhere (a prose line is never one). A superseded record's row may cite its successor in a later cell, so the first cell
// decides first.
func (c *checker) recordRow(lines []string, r adrRecord) int {
	for i, l := range lines {
		cell, ok := firstCell(l)
		if !ok {
			continue
		}
		if linkTargets(decisionIndexPath, []byte(cell))[r.rel] || strings.Trim(cell, "*` ") == "ADR-"+r.num {
			return i
		}
	}
	id := c.re(`\bADR-` + regexp.QuoteMeta(r.num) + `\b`)
	for i, l := range lines {
		if indexItem(l) && (linkTargets(decisionIndexPath, []byte(l))[r.rel] || id.MatchString(l)) {
			return i
		}
	}
	return -1
}

// indexItem: a line that is an index entry, a table row or a list item (`- `, `* ` or `<n>. `
// after trimming); prose is not.
func indexItem(line string) bool {
	l := strings.TrimSpace(line)
	return strings.HasPrefix(l, "|") || strings.HasPrefix(l, "- ") || strings.HasPrefix(l, "* ") || orderedItem.MatchString(l)
}

var orderedItem = regexp.MustCompile(`^\d+\. `)

// rowHasStatus: the row at lines[row] shows status (the first word of a record's status). The
// Status cell decides, found by its column index in the header row of the row's table; a table
// without a Status column falls back to the word anywhere in the row.
func (c *checker) rowHasStatus(lines []string, row int, status string) bool {
	if col := statusColumn(lines, row); col >= 0 {
		cells := tableCells(lines[row])
		return col < len(cells) && statusKey(strings.Trim(cells[col], "*`_ ")) == status
	}
	return c.re(`(^|[^\w-])` + regexp.QuoteMeta(status) + `([^\w-]|$)`).MatchString(lines[row])
}

// statusColumn is the index of the Status column of the table holding lines[row], -1 when the
// table has no header row (a header, then a delimiter row) or no Status column.
func statusColumn(lines []string, row int) int {
	for i := row - 1; i >= 1; i-- {
		if _, ok := firstCell(lines[i]); !ok {
			return -1
		}
		if !delimiterRow.MatchString(strings.TrimSpace(lines[i])) {
			continue
		}
		if _, ok := firstCell(lines[i-1]); !ok {
			return -1
		}
		for j, h := range tableCells(lines[i-1]) {
			if strings.EqualFold(strings.Trim(h, "*`_ "), "status") {
				return j
			}
		}
		return -1
	}
	return -1
}

// delimiterRow is the row under a table's header: cells of dashes with optional alignment colons.
var delimiterRow = regexp.MustCompile(`^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$`)

// tableCells are the trimmed cells of a table row (an escaped \| does not split).
func tableCells(line string) []string {
	l := strings.TrimSpace(line)
	l = strings.TrimPrefix(l, "|")
	l = strings.TrimSuffix(l, "|")
	var cells []string
	var b strings.Builder
	for i := 0; i < len(l); i++ {
		switch {
		case l[i] == '\\' && i+1 < len(l) && l[i+1] == '|':
			b.WriteByte('|')
			i++
		case l[i] == '|':
			cells = append(cells, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(l[i])
		}
	}
	return append(cells, strings.TrimSpace(b.String()))
}

// firstCell is the first cell of a Markdown table row, trimmed; ok is false for a line that is
// not a table row.
func firstCell(line string) (string, bool) {
	l := strings.TrimSpace(line)
	if !strings.HasPrefix(l, "|") {
		return "", false
	}
	cell, _, _ := strings.Cut(l[1:], "|")
	return strings.TrimSpace(cell), true
}

// legendText is every paragraph of the index that names a legend.
func legendText(lines []string) string {
	var b strings.Builder
	in := false
	for _, l := range lines {
		switch {
		case legendLine.MatchString(l):
			in = true
		case strings.TrimSpace(l) == "":
			in = false
		}
		if in {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// citations: every ADR-NNNN cited in docs/ exists (a record's own front matter is the
// supersedes check); every D<n> exists when the product log does. Code spans and fenced blocks
// cite nothing.
func (c *checker) citations() {
	product := map[string]bool{}
	logData, hasLog := c.p.data[productLogFile]
	if hasLog {
		for _, m := range productID.FindAllStringSubmatch(string(logData), -1) {
			product[m[1][1:]] = true
		}
	}
	fmEnd := map[string]int{}
	for _, r := range c.recs {
		fmEnd[r.rel] = r.fmEnd
	}
	for _, rel := range c.p.md {
		data, ok := c.p.data[rel]
		if !ok || isTemplateCopy(rel) {
			continue
		}
		var fence fenceState
		for i, line := range strings.Split(string(data), "\n") {
			if i < fmEnd[rel] {
				continue
			}
			if fence.Step(line) {
				continue // a fenced block cites nothing
			}
			for _, m := range adrCite.FindAllStringSubmatch(dropCodeSpans(line), -1) {
				if !c.numbers[m[1]] {
					c.add(rel, i+1, "cited_id_missing", "ADR-%s does not exist in %s", m[1], decisionsDir)
				}
			}
			if !hasLog {
				continue
			}
			for _, n := range productCites(line) {
				if !product[n] {
					c.add(rel, i+1, "cited_id_missing", "D%s is not an entry of %s", n, productLogFile)
				}
			}
		}
	}
}

// productCites are the numbers of the D<n> citations of one line outside a fenced block: code
// spans are dropped first; a D<n> counts when the start of the line, a space or tab, (, [ or ,
// comes before it and the end of the line, a space or tab, or one of .,;:)] comes after it with no letter or
// digit right after that punctuation (so a file name like D<n>.js, ID<n> and D<n>x are not citations).
func productCites(line string) []string {
	line = dropCodeSpans(strings.TrimRight(line, "\r"))
	var out []string
	for _, m := range productCite.FindAllStringSubmatchIndex(line, -1) {
		start, end := m[0], m[1]
		if start > 0 && !strings.ContainsRune(" \t([,", rune(line[start-1])) {
			continue
		}
		if end < len(line) {
			switch next := line[end]; {
			case next == ' ' || next == '\t':
			case strings.IndexByte(".,;:)]", next) >= 0:
				if r, _ := utf8.DecodeRuneInString(line[end+1:]); end+1 < len(line) && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
					continue
				}
			default:
				continue
			}
		}
		out = append(out, line[m[2]:m[3]])
	}
	return out
}

// dropCodeSpans replaces every code span (a backtick run, the text, a run of the same length)
// with NUL bytes, which are no citation boundary; an unclosed run stays as written.
func dropCodeSpans(line string) string {
	b := []byte(line)
	run := func(i int) int { // the length of the backtick run at i
		n := 0
		for i+n < len(b) && b[i+n] == '`' {
			n++
		}
		return n
	}
	for i := 0; i < len(b); {
		if b[i] != '`' {
			i++
			continue
		}
		n, end := run(i), -1
		for k := i + n; k < len(b); {
			if b[k] != '`' {
				k++
				continue
			}
			m := run(k)
			if m == n {
				end = k + m
				break
			}
			k += m
		}
		if end < 0 {
			i += n
			continue
		}
		for k := i; k < end; k++ {
			b[k] = 0
		}
		i = end
	}
	return string(b)
}

// fenceState is mdscan.Fence, the one fenced-code tracker.
type fenceState = mdscan.Fence
