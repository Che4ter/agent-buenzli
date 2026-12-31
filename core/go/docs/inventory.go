package docs

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
)

// Capability is one docs capability the scan looks for (with its State and counts). Name is one of decision_log,
// decision_index, status_lines, docs_index, product_log, specs, guard, architecture.
type Capability struct {
	Name   string `json:"name"`
	State  State  `json:"state"`
	Detail string `json:"detail"`
}

// Record is one decision record with its status and the status map applied (approach section 3).
// Mappable is false for a status the map does not know; MappedStatus is then "proposed".
type Record struct {
	Path         string `json:"path"`
	ID           string `json:"id"`
	Status       string `json:"status"`
	MappedStatus string `json:"mapped_status"`
	Mappable     bool   `json:"mappable"`
}

// DocEntry is one Markdown document with its current status, its proposed destination and its
// kind: "spec" or "plan" when the [spec] globs match it (the one predicate docs check uses), else
// "doc". The skills pick specs and plans by Kind, never by folder name.
type DocEntry struct {
	Path        string `json:"path"`
	Status      string `json:"status"`
	Destination string `json:"destination"`
	Kind        string `json:"kind"`
}

// Inventory is the result of Scan, the input of the docs-migrate skill (core/skills/docs-migrate/SKILL.md). Paths are
// slash paths relative to Root.
type Inventory struct {
	Root         string       `json:"root"`
	Style        Style        `json:"style"`
	Capabilities []Capability `json:"capabilities"`
	Docs         []DocEntry   `json:"docs"`
	Records      []Record     `json:"records"`
	OwnerList    []string     `json:"owner_list"`
	Skipped      []string     `json:"skipped"`
	NotTouched   []string     `json:"not_touched"`
	SpecFolders  []string     `json:"spec_folders"`

	// unread counts the Markdown files left unread past readCap, the file cap of the scan: the
	// CLI exits 2 when it is not zero (the counts cover only part of the docs).
	unread, readCap int
}

// Scan detects the project's docs at root: it reads at most maxFiles files (the decision records
// first) of at most maxBytes each and lists everything else in Skipped with a reason (over the
// size, beyond the count, not valid UTF-8, a symlink: never followed). It only reads. The error
// is an unreadable root or the context's; the partial inventory comes with the latter.
func Scan(ctx context.Context, root string, maxFiles, maxBytes int) (Inventory, error) {
	sv, cerr := readSpecView(root)
	p, err := collect(ctx, root, sv, readLimits{files: maxFiles, bytes: maxBytes, records: maxFiles})
	if p == nil {
		return Inventory{}, err
	}
	inv := Inventory{
		Root:         p.root,
		Style:        styleOf(p),
		Capabilities: []Capability{},
		Docs:         []DocEntry{},
		Records:      []Record{},
		OwnerList:    []string{},
		Skipped:      append([]string{}, p.skipped...),
		NotTouched:   []string{},
		SpecFolders:  []string{},
		unread:       p.overflow,
		readCap:      maxFiles,
	}
	if cerr != nil {
		inv.Skipped = append(inv.Skipped, cerr.Error()+" (the default [spec] globs are used)")
	}
	if err != nil {
		inv.Skipped = append(inv.Skipped, "the rest: "+err.Error())
		return inv, err
	}
	inv.records(p)
	inv.docs(p)
	inv.Capabilities = []Capability{
		decisionLog(p),
		decisionIndex(p),
		statusLines(p),
		docsIndex(p),
		productLog(p),
		inv.specs(p),
		guard(ctx, p, maxBytes),
		architecture(p),
	}
	for _, rel := range p.other {
		inv.NotTouched = append(inv.NotTouched, rel+": not Markdown")
	}
	if p.otherOverflow > 0 {
		inv.NotTouched = append(inv.NotTouched, "docs/: "+notMarkdown(p.otherOverflow))
	}
	for _, rel := range p.md {
		if slices.Contains(strings.Split(path.Dir(rel), "/"), "history") {
			inv.NotTouched = append(inv.NotTouched, rel+": history")
		}
	}
	if rel := productLogPath(p); rel != "" {
		inv.NotTouched = append(inv.NotTouched, rel+": product log entries kept as they are")
	}
	slices.Sort(inv.NotTouched)
	return inv, nil
}

// statusMap is approach section 3; MADR statuses map to themselves.
var statusMap = map[string]string{
	"accepted":      "accepted",
	"proposed":      "proposed",
	"rejected":      "rejected",
	"deprecated":    "deprecated",
	"decided":       "accepted",
	"by-design":     "accepted (+ category)",
	"accepted-risk": "accepted (+ accepted-risk: true)",
	"deferred":      "proposed (+ Revisit if)",
	"withdrawn":     "rejected",
}

// MapStatus applies the status map to an own status word; ok is false for a word it does not
// know (the record goes to the owner list and stays "proposed").
func MapStatus(status string) (mapped string, ok bool) {
	n := strings.ToLower(strings.TrimSpace(status))
	if n == "" {
		return "proposed", false
	}
	if strings.Contains(n, "supersed") || strings.Contains(n, "partly") || strings.Contains(n, "partial") {
		return mapSupersession(strings.TrimSpace(status))
	}
	words := strings.FieldsFunc(n, func(r rune) bool { return !unicode.IsLetter(r) && r != '-' })
	candidates := []string{strings.Join(strings.Fields(strings.ReplaceAll(n, "_", " ")), "-")}
	if len(words) >= 2 {
		candidates = append(candidates, words[0]+"-"+words[1])
	}
	if len(words) >= 1 {
		candidates = append(candidates, words[0])
	}
	for _, c := range candidates {
		if m, ok := statusMap[c]; ok {
			return m, true
		}
	}
	return "proposed", false
}

var (
	supersededForm = regexp.MustCompile(`(?i)^superseded by (?:ADR|DR)-?(\d{3,4})$`)
	partlyHead     = regexp.MustCompile(`(?i)^accepted(; partly superseded by .*)$`)
	partlyForm     = regexp.MustCompile(`(?i)^; partly superseded by (?:ADR|DR)-?(\d{3,4}) (\([^()]+\))`)
)

// mapSupersession maps a status that mentions supersession or a partial state: only the two
// grammar forms of approach section 3 map (prefix lowercased, the referenced id translated to
// its new ADR-NNNN); anything else would change the decision's meaning and goes to the owner.
func mapSupersession(status string) (string, bool) {
	if m := supersededForm.FindStringSubmatch(status); m != nil {
		return "superseded by " + newRecordID(m[1]), true
	}
	if m := partlyHead.FindStringSubmatch(status); m != nil {
		rest, out := m[1], "accepted"
		for rest != "" {
			pm := partlyForm.FindStringSubmatch(rest)
			if pm == nil {
				return "proposed", false
			}
			out += "; partly superseded by " + newRecordID(pm[1]) + " " + pm[2]
			rest = rest[len(pm[0]):]
		}
		return out, true
	}
	return "proposed", false
}

// newRecordID is the MADR id of a record number: 4 digits, the value unchanged.
func newRecordID(digits string) string {
	n, _ := strconv.Atoi(digits)
	return fmt.Sprintf("ADR-%04d", n)
}

func (inv *Inventory) records(p *probe) {
	known := map[string]bool{}
	for _, rel := range p.records {
		_, id := recordDestination(rel)
		known[id] = true
	}
	for _, rel := range p.records {
		id := recordName.FindStringSubmatch(path.Base(rel))[1]
		r := Record{Path: rel, ID: id}
		data, read := p.data[rel]
		if read {
			r.Status, _ = recordStatus(data)
		}
		r.MappedStatus, r.Mappable = MapStatus(r.Status)
		switch {
		case !read:
			inv.OwnerList = append(inv.OwnerList, rel+": not read (see skipped); status unknown")
		case r.Status == "":
			inv.OwnerList = append(inv.OwnerList, rel+": no status; stays proposed until the owner decides")
		case r.Mappable && !targetsKnown(r.MappedStatus, known):
			r.MappedStatus, r.Mappable = "proposed", false
			inv.OwnerList = append(inv.OwnerList, fmt.Sprintf("%s: status %q names a record that is not in the log; stays proposed until the owner decides", rel, r.Status))
		case !r.Mappable:
			inv.OwnerList = append(inv.OwnerList, fmt.Sprintf("%s: status %q has no mapping; stays proposed until the owner decides", rel, r.Status))
		}
		inv.Records = append(inv.Records, r)
	}
}

// recordDestination is the MADR path of a record: docs/decisions/NNNN-<rest>; the number never
// changes, only an ADR or DR prefix goes (core/skills/docs-migrate/SKILL.md, Never lines).
func recordDestination(rel string) (dest, newID string) {
	name := path.Base(rel)
	id := recordName.FindStringSubmatch(name)[1]
	n, _ := strconv.Atoi(strings.TrimLeft(id, "ADR-"))
	return fmt.Sprintf("docs/decisions/%04d", n) + name[len(id):], fmt.Sprintf("ADR-%04d", n)
}

var newIDRef = regexp.MustCompile(`ADR-\d{4}`)

// targetsKnown: every record a mapped supersession status names is in the log.
func targetsKnown(mapped string, known map[string]bool) bool {
	for _, id := range newIDRef.FindAllString(mapped, -1) {
		if !known[id] {
			return false
		}
	}
	return true
}

func (inv *Inventory) docs(p *probe) {
	all := append(append([]string{}, p.md...), p.records...)
	slices.Sort(all)
	all = slices.Compact(all)
	for _, rel := range all {
		e := DocEntry{Path: rel, Destination: rel, Kind: p.spec.kind(rel)}
		data, read := p.data[rel]
		switch {
		case p.isRecord(rel):
			e.Destination, _ = recordDestination(rel)
			e.Status, _ = recordStatus(data)
			if !read {
				e.Status = "unread"
			} else if e.Status == "" {
				e.Status = "none"
			}
		case !read:
			e.Status = "unread"
		default:
			e.Status = docStatus(data)
		}
		inv.Docs = append(inv.Docs, e)
	}
}

// docStatus is "current" or "history" for a status line in the format, "own: <word>" for one in
// another shape, "none" without one.
func docStatus(data []byte) string {
	if s, ok := speccheck.SpecStatus(data); ok {
		return s
	}
	if w, ok := ownStatus(data); ok {
		return "own: " + w
	}
	return "none"
}

func decisionLog(p *probe) Capability {
	c := Capability{Name: "decision_log", State: Absent}
	if len(p.records) == 0 {
		c.Detail = "no decision folder (" + strings.Join(decisionDirs, ", ") + ") with records"
		return c
	}
	withStatus, madr, madrName := 0, 0, 0
	for _, rel := range p.records {
		if s, isMadr := recordStatus(p.data[rel]); s != "" {
			withStatus++
			if isMadr {
				madr++
			}
		}
		if madrName4.MatchString(path.Base(rel)) {
			madrName++
		}
	}
	n := len(p.records)
	c.Detail = fmt.Sprintf("%s: %d records, %d with a status, %d with MADR front matter", p.recordDir, n, withStatus, madr)
	switch {
	case n >= 3 && p.recordDir == "docs/decisions" && madr == n && madrName == n:
		c.State = Present
	case n >= 3 && withStatus == n:
		c.State = Equivalent
	}
	return c
}

var madrName4 = regexp.MustCompile(`^\d{4}-`)

// linkTargets are the relative link targets of a Markdown file, resolved against its folder.
func linkTargets(rel string, data []byte) map[string]bool {
	out := map[string]bool{}
	for _, l := range mdscan.Links(mdscan.DropComments(string(data))) {
		if t, ok := resolveLink(rel, l.Target); ok {
			out[t] = true
		}
	}
	return out
}

// linkScheme is the scheme of a link that names no file: https:, mailto:, tel:.
var linkScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// resolveLink is the path a link of the file rel points at, without its query (`a.md?plain=1`); ok
// is false for a URL, an absolute path and a link to an anchor of rel itself.
func resolveLink(rel, target string) (string, bool) {
	target, _, _ = strings.Cut(target, "?")
	if target == "" || linkScheme.MatchString(target) || strings.HasPrefix(target, "/") {
		return "", false
	}
	return path.Clean(path.Join(path.Dir(rel), target)), true
}

func decisionIndex(p *probe) Capability {
	c := Capability{Name: "decision_index", State: Absent}
	if len(p.records) == 0 {
		c.Detail = "no decision log"
		return c
	}
	for _, name := range []string{"README.md", "INDEX.md", "index.md"} {
		rel := p.recordDir + "/" + name
		data, ok := p.data[rel]
		if !ok {
			continue
		}
		links := linkTargets(rel, data)
		linked := 0
		for _, r := range p.records {
			if links[r] {
				linked++
			}
		}
		c.Detail = fmt.Sprintf("%s links %d of %d records", rel, linked, len(p.records))
		if linked*10 >= len(p.records)*9 {
			c.State = Equivalent
			if rel == "docs/decisions/README.md" {
				c.State = Present
			}
		}
		return c
	}
	c.Detail = "no README.md, INDEX.md or index.md in " + p.recordDir
	return c
}

func statusLines(p *probe) Capability {
	c := Capability{Name: "status_lines", State: Absent}
	eligible, inFormat, anyShape, missing := p.statusCounts()
	c.Detail = fmt.Sprintf("%d of %d docs in the format, %d with a status line of any shape", inFormat, eligible, anyShape)
	if len(missing) > 0 {
		c.Detail += "; without a status line: " + strings.Join(missing, ", ")
	}
	switch {
	case eligible == 0:
	case inFormat*10 >= eligible*8:
		c.State = Present
	case anyShape*10 >= eligible*8:
		c.State = Equivalent
	}
	return c
}

func inSegment(rel, seg string) bool {
	return slices.Contains(strings.Split(path.Dir(rel), "/"), seg)
}

func docsIndex(p *probe) Capability {
	c := Capability{Name: "docs_index", State: Absent, Detail: "no docs/README.md or docs/index.md"}
	for _, rel := range []string{"docs/README.md", "docs/index.md"} {
		data, ok := p.data[rel]
		if !ok {
			continue
		}
		links := linkTargets(rel, data)
		current, linked := 0, 0
		for _, doc := range p.md {
			d, read := p.data[doc]
			if doc == rel || !read || !p.statusEligible(doc) || inSegment(doc, "specs") || inSegment(doc, "plans") || p.spec.specOrPlan(doc) {
				continue
			}
			if s := docStatus(d); s == "history" || s == "own: historical" {
				continue
			}
			current++
			if links[doc] {
				linked++
			}
		}
		c.Detail = fmt.Sprintf("%s links %d of %d current docs", rel, linked, current)
		if linked*10 >= current*8 {
			c.State = Equivalent
			if rel == "docs/README.md" {
				c.State = Present
			}
		}
		return c
	}
	return c
}

var productID = regexp.MustCompile(`(?m)^(?:#{1,6}\s+|\s*[-*]\s+\*\*)(D\d+)\b`)

func productIDs(data []byte) int {
	ids := map[string]bool{}
	for _, m := range productID.FindAllSubmatch(data, -1) {
		ids[string(m[1])] = true
	}
	return len(ids)
}

// productLogPath is the file with the most D<n> ids (at least 5), docs/product/decisions.md first.
func productLogPath(p *probe) string {
	best, bestN := "", 4
	for _, rel := range p.md {
		if n := productIDs(p.data[rel]); n > bestN || (n >= 5 && rel == "docs/product/decisions.md") {
			best, bestN = rel, n
			if rel == "docs/product/decisions.md" {
				return rel
			}
		}
	}
	return best
}

func productLog(p *probe) Capability {
	rel := productLogPath(p)
	if rel == "" {
		return Capability{Name: "product_log", State: Absent, Detail: "no file with 5 or more D<n> ids"}
	}
	c := Capability{Name: "product_log", State: Equivalent, Detail: fmt.Sprintf("%s: %d ids", rel, productIDs(p.data[rel]))}
	if rel == "docs/product/decisions.md" {
		c.State = Present
	}
	return c
}

var datedName = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)

// specs lists the spec folders: the folders of the files the [spec] specs globs match (the
// default docs/**/specs/*.md: a folder named specs under docs/; M5: the folder name decided even
// under a project's own globs). A Markdown file the globs do not match, in a subfolder of a spec
// folder, is a spec split into a folder: it goes to the owner list (core/docs-approach/README.md
// section 2: a spec is one file). A folder is a spec folder when a file the globs match sits in it,
// or when a spec named spec.md there would match. The limit that remains: a folder whose only
// specs are split into subfolders, under a glob that spec.md does not match (such as
// docs/design/*-spec.md), is not seen, and its parts stay plain docs.
func (inv *Inventory) specs(p *probe) Capability {
	type folder struct{ files, dated int }
	folders := map[string]*folder{}
	split := map[string]bool{}
	add := func(dir string) *folder {
		f := folders[dir]
		if f == nil {
			f = &folder{}
			folders[dir] = f
		}
		return f
	}
	for _, rel := range p.md {
		if p.spec.globs.IsSpec(rel) {
			f := add(path.Dir(rel))
			f.files++
			if datedName.MatchString(path.Base(rel)) {
				f.dated++
			}
		}
	}
	for _, rel := range p.md {
		if p.spec.globs.IsSpec(rel) {
			continue
		}
		if inDecisionLog(rel) || slices.Contains(strings.Split(path.Dir(rel), "/"), "history") {
			continue
		}
		for dir := path.Dir(path.Dir(rel)); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if f := folders[dir]; (f != nil && f.files > 0) || p.spec.globs.IsSpec(dir+"/spec.md") {
				add(dir)
				next, _, _ := strings.Cut(strings.TrimPrefix(rel, dir+"/"), "/")
				split[dir+"/"+next] = true
				break
			}
		}
	}
	for dir := range split {
		inv.OwnerList = append(inv.OwnerList, dir+": a spec split into a folder; not migrated (a spec is one file)")
	}
	slices.Sort(inv.OwnerList)
	c := Capability{Name: "specs", State: Absent, Detail: "no specs folder under docs/"}
	var details []string
	for dir, f := range folders {
		inv.SpecFolders = append(inv.SpecFolders, dir)
		details = append(details, fmt.Sprintf("%s: %d specs, %d dated", dir, f.files, f.dated))
		if f.dated == 0 {
			continue
		}
		if dir == "docs/specs" || dir == "docs/superpowers/specs" {
			c.State = Present
		} else if c.State == Absent {
			c.State = Equivalent
		}
	}
	slices.Sort(inv.SpecFolders)
	if len(details) > 0 {
		slices.Sort(details)
		c.Detail = strings.Join(details, "; ")
	}
	return c
}

// The guard test search: test folders, up to guardDepth levels down, at most guardFiles candidate
// files whose name names docs, decisions or ADRs.
var guardDirs = []string{"test", "tests", "scripts/test", "spec", "src/test"}

const (
	guardDepth = 3
	guardFiles = 20
)

var (
	guardName    = regexp.MustCompile(`(?i)doc|adr|decision`)
	guardContent = regexp.MustCompile(`(?i)status|adr|decisions`)
)

func guard(ctx context.Context, p *probe, maxBytes int) Capability {
	c := Capability{Name: "guard", State: Absent, Detail: "no test reading docs/ found in " + strings.Join(guardDirs, ", ")}
	looked := 0
	for _, dir := range guardDirs {
		full := filepath.Join(p.root, filepath.FromSlash(dir))
		if info, err := os.Lstat(full); err != nil || !info.IsDir() {
			continue
		}
		found := ""
		// The callback never returns an error, so WalkDir returns nil.
		_ = filepath.WalkDir(full, func(f string, d os.DirEntry, err error) error {
			if err != nil || ctx.Err() != nil || looked >= guardFiles || found != "" {
				return filepath.SkipAll
			}
			rel := p.rel(f)
			if d.IsDir() {
				if strings.Count(strings.TrimPrefix(rel, dir), "/") >= guardDepth {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || !guardName.MatchString(d.Name()) {
				return nil
			}
			looked++
			data, reason := readFile(p.root, rel, maxBytes, 0)
			if reason == "" && strings.Contains(string(data), "docs") && guardContent.Match(data) {
				found = rel
			}
			return nil
		})
		if found != "" {
			c.State, c.Detail = Present, found
			return c
		}
	}
	return c
}

var archTopics = []struct {
	name string
	re   *regexp.Regexp
}{
	{"constraints", regexp.MustCompile(`(?i)constraint`)},
	{"quality goals", regexp.MustCompile(`(?i)quality`)},
	{"risks", regexp.MustCompile(`(?i)risk`)},
	{"glossary", regexp.MustCompile(`(?i)glossary`)},
	{"overview", regexp.MustCompile(`(?i)overview|strategy`)},
	{"decisions", regexp.MustCompile(`(?i)decision`)},
}

var heading = regexp.MustCompile(`(?m)^#{1,6}\s+.*$`)

func architecture(p *probe) Capability {
	var text []string
	for _, rel := range append(append([]string{}, p.md...), p.other...) {
		if !strings.HasPrefix(rel, "docs/architecture/") {
			continue
		}
		text = append(text, strings.TrimPrefix(rel, "docs/architecture/"))
		for _, h := range heading.FindAll(p.data[rel], -1) {
			text = append(text, string(h))
		}
	}
	if len(text) == 0 {
		return Capability{Name: "architecture", State: Absent, Detail: "no docs/architecture/"}
	}
	all := strings.Join(text, "\n")
	var found []string
	for _, t := range archTopics {
		if t.re.MatchString(all) {
			found = append(found, t.name)
		}
	}
	c := Capability{Name: "architecture", State: Absent, Detail: "docs/architecture/: " + strings.Join(found, ", ")}
	if len(found) == 0 {
		c.Detail = "docs/architecture/: none of the arc42 topics"
	}
	if len(found) >= 3 {
		c.State = Present
	}
	return c
}

// Render writes the inventory as text: the counts per capability, the mapping, the owner list,
// what was skipped and what will not be touched.
func Render(w io.Writer, inv Inventory) {
	fmt.Fprintf(w, "docs inventory of %s (docs format %d)\n", inv.Root, DocsFormat)
	fmt.Fprintf(w, "style: %s\n\ncapabilities:\n", inv.Style)
	for _, c := range inv.Capabilities {
		fmt.Fprintf(w, "  %-15s %-10s %s\n", c.Name, c.State, c.Detail)
	}
	fmt.Fprintf(w, "\ndocs (%d): path [status] -> destination\n", len(inv.Docs))
	for _, d := range inv.Docs {
		fmt.Fprintf(w, "  %s [%s] -> %s\n", d.Path, d.Status, d.Destination)
	}
	fmt.Fprintf(w, "\nrecords (%d): id -> new id: status -> mapped status\n", len(inv.Records))
	for _, r := range inv.Records {
		_, newID := recordDestination(r.Path)
		status := r.Status
		if status == "" {
			status = "(none)"
		}
		mark := ""
		if !r.Mappable {
			mark = "  (owner)"
		}
		fmt.Fprintf(w, "  %s -> %s: %s -> %s%s\n", r.ID, newID, status, r.MappedStatus, mark)
	}
	section(w, "owner list", inv.OwnerList)
	section(w, "skipped", inv.Skipped)
	section(w, "not touched", inv.NotTouched)
	section(w, "spec folders", inv.SpecFolders)
}

func section(w io.Writer, title string, items []string) {
	fmt.Fprintf(w, "\n%s (%d):\n", title, len(items))
	for _, s := range items {
		fmt.Fprintf(w, "  %s\n", s)
	}
}
