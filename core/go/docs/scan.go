package docs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
)

// State is the detection result of one capability: Present in the playbook's
// format, Equivalent in another shape that meets the same threshold, Absent otherwise.
type State string

const (
	Present    State = "present"
	Equivalent State = "equivalent"
	Absent     State = "absent"
)

// Style is the project's docs style as the setup item tells it apart.
type Style string

const (
	// StyleNone: no docs/ folder, or fewer than 3 Markdown files under it.
	StyleNone Style = "none"
	// StyleOwn: an own structure; the full migration offer.
	StyleOwn Style = "own"
	// StyleClose: decision records with MADR front matter and at least 80% of the docs with a
	// status line in the format; the narrow offer.
	StyleClose Style = "close"
)

// decisionDirs are the decision log folders looked at, in this order.
var decisionDirs = []string{"docs/decisions", "docs/adr", "doc/adr", "docs/architecture/decisions", "adr"}

// recordName is a decision record's file name; group 1 is its id.
var recordName = regexp.MustCompile(`^(\d{3,4}|(?:ADR|DR)-?\d{3,4})-.+\.md$`)

// The cheap subset Quick reads: at most quickFiles files (quickRecords of them records), each only
// up to quickHead bytes (the status line and the front matter sit at the top).
const (
	quickFiles   = 64
	quickRecords = 32
	quickHead    = 4096
)

// minDocs is the Markdown file count under docs/ below which the style is StyleNone.
const minDocs = 3

var errNotFolder = errors.New("not a folder")

// probe is what one bounded pass over the project found; Scan and Quick both decide the style
// from it (styleOf), so the setup message and the inventory never disagree.
type probe struct {
	root      string
	md        []string // Markdown under docs/, slash paths relative to root, sorted
	other     []string // every other file under docs/
	recordDir string
	records   []string          // the decision records of recordDir
	extra     []string          // index files of a record folder outside docs/
	data      map[string][]byte // what was read: BOM stripped, CRLF made LF, valid UTF-8
	skipped   []string
	maxFiles  int
	// overflow counts the Markdown files past maxFiles: not listed by listDocs or listed but not
	// read. skipped holds one summary line for them, never one line per file.
	overflow int
	// otherOverflow counts the other files under docs/ past maxFiles: not listed in other, never
	// read either way, and not part of the cap line.
	otherOverflow int
	// spec decides which files are specs and plans: the [spec] globs, as docs check decides them.
	spec specView
	// readDir reads the next n entries of an open folder; nil = (*os.File).ReadDir (a test sees the
	// chunk sizes through it).
	readDir func(f *os.File, n int) ([]fs.DirEntry, error)
	// ignored are the paths below docs/ Git ignores (a folder ends in "/"), as `ls-files` names them.
	ignored map[string]bool
}

// ignoredTimeout bounds the one Git call of a scan.
const ignoredTimeout = 5 * time.Second

// ignoredDocs are the paths below docs/ that Git ignores: a node_modules folder there is not the
// project's text, and CI does not have it. Without Git, or when it fails, none.
func ignoredDocs(ctx context.Context, root string) map[string]bool {
	args := []string{"ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory", "--", "docs"}
	out, _, code, err := gitrun.Run(ctx, root, args, ignoredTimeout, true)
	if err != nil || code != 0 {
		return nil
	}
	ignored := map[string]bool{}
	for _, rel := range strings.Split(string(out), "\x00") {
		ignored[rel] = true
	}
	return ignored
}

// specView is what buenzli.toml's [spec] table says about the docs: the spec and plan globs (the
// defaults without them) and whether specs and plans carry status lines ([spec] choice =
// "playbook"). One decision for docs check, the inventory and the setup detector (M5: the
// inventory decided by folder name).
type specView struct {
	globs  speccheck.Globs
	status bool // [spec] choice = "playbook": specs and plans need a status line too
}

// specOrPlan: a spec or plan file by the [spec] globs, matched as spec-check matches them; the
// defaults are a Markdown file directly in a folder named specs or plans under docs/
// (docs/**/specs/*.md, docs/**/plans/*.md), so a spec split into a folder below specs/ is not one
// (a spec is one file).
func (v specView) specOrPlan(rel string) bool { return v.kind(rel) != "doc" }

// kind is "spec" or "plan" for a file the [spec] globs match (specs first), else "doc": the
// DocEntry kind the skills read.
func (v specView) kind(rel string) string {
	switch {
	case v.globs.IsSpec(rel):
		return "spec"
	case v.globs.IsPlan(rel):
		return "plan"
	}
	return "doc"
}

// readSpecView reads the [spec] answers of <root>/buenzli.toml (one parse); an error comes with
// the defaults (no buenzli.toml: the defaults, no error).
func readSpecView(root string) (specView, error) {
	def := specView{globs: speccheck.DefaultGlobs()}
	pc, err := projconfig.Read(root)
	if err != nil {
		return def, err
	}
	choices, err := pc.Choices()
	if err != nil {
		return def, err
	}
	st, err := pc.Spec()
	if err != nil {
		return def, err
	}
	return specView{globs: speccheck.GlobsOf(st), status: choices.Spec.Set && choices.Spec.Value == "playbook"}, nil
}

// readLimits bound what collect reads: at most files files, the records first (at most records of
// them). head > 0 reads only the first head bytes of a file and skips nothing for its size;
// head == 0 skips a file over bytes.
type readLimits struct {
	files, bytes, head, records int
}

// collect lists docs/ and the decision folders and reads at most lim.files files: the records
// first (at most lim.records), then the rest; the files past the cap are one summary line in
// skipped. A symlink is never followed. The only error is an unreadable root or the context's.
func collect(ctx context.Context, root string, sv specView, lim readLimits) (*probe, error) {
	maxFiles, maxBytes, head, recordShare := lim.files, lim.bytes, lim.head, lim.records
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(real); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("%s: %w", real, errNotFolder)
	}
	p := &probe{root: real, data: map[string][]byte{}, maxFiles: maxFiles, spec: sv}
	defer p.summariseOverflow()
	if err := p.listDocs(ctx); err != nil {
		return p, err
	}
	p.findRecords()

	var order []string
	seen := map[string]bool{}
	add := func(rel string) {
		if !seen[rel] {
			seen[rel] = true
			order = append(order, rel)
		}
	}
	for i, rel := range p.records {
		if i < recordShare {
			add(rel)
		}
	}
	for _, rel := range p.extra {
		add(rel)
	}
	for _, rel := range p.md {
		add(rel)
	}
	read := 0
	for _, rel := range order {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		if read >= maxFiles {
			p.overflow++
			continue
		}
		read++
		data, reason := readFile(p.root, rel, maxBytes, head)
		if reason != "" {
			p.skipped = append(p.skipped, rel+": "+reason)
			continue
		}
		p.data[rel] = data
	}
	return p, nil
}

// readDirChunk reads the next n entries of an open folder, through p.readDir when set.
func (p *probe) readDirChunk(f *os.File, n int) ([]fs.DirEntry, error) {
	if p.readDir != nil {
		return p.readDir(f, n)
	}
	return f.ReadDir(n)
}

// listDocs walks docs/ without following a symlink or reading what Git ignores. It keeps at most maxFiles Markdown files, the
// files of a decision folder (decisionDirs) first and then the first in path order, whatever order
// the folders are read in, and counts the rest in overflow. Other files are never read: it keeps
// at most maxFiles of them (the first in path order) for the inventory's not-touched list and
// counts the rest in otherOverflow. Each folder is read in chunks of maxFiles+1 entries, so a huge
// folder is never held at once.
func (p *probe) listDocs(ctx context.Context) error {
	docs := filepath.Join(p.root, "docs")
	info, err := os.Lstat(docs)
	if err != nil {
		return nil
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		p.skipped = append(p.skipped, "docs: "+symlinkReason(p.root, docs))
		return nil
	}
	if !info.IsDir() {
		return nil
	}
	p.ignored = ignoredDocs(ctx, p.root)
	from := len(p.skipped)
	l := &listing{}
	err = p.walkDocs(ctx, docs, l)
	slices.Sort(p.skipped[from:])
	p.md = l.md
	slices.Sort(p.md)
	p.other = l.other
	return err
}

// listing is what listDocs keeps: md in keep order (decision folders first, then by path), other
// by path; each at most maxFiles long.
type listing struct{ md, other []string }

func (p *probe) walkDocs(ctx context.Context, dir string, l *listing) error {
	f, err := os.Open(dir)
	if err != nil {
		p.skipped = append(p.skipped, p.rel(dir)+": unreadable, not read")
		return nil
	}
	defer f.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, rerr := p.readDirChunk(f, max(p.maxFiles, 0)+1)
		for _, d := range entries {
			full := filepath.Join(dir, d.Name())
			rel := p.rel(full)
			switch {
			case p.ignored[rel] || p.ignored[rel+"/"]:
			case d.Type()&fs.ModeSymlink != 0:
				p.skipped = append(p.skipped, rel+": "+symlinkReason(p.root, full))
			case d.IsDir():
				if err := p.walkDocs(ctx, full, l); err != nil {
					return err
				}
			case !d.Type().IsRegular():
				p.skipped = append(p.skipped, rel+": not a regular file, not read")
			case strings.EqualFold(path.Ext(rel), ".md"):
				l.md = keepFirst(l.md, rel, p.maxFiles, mdBefore, &p.overflow)
			default:
				l.other = keepFirst(l.other, rel, p.maxFiles, strings.Compare, &p.otherOverflow)
			}
		}
		if rerr == io.EOF || (rerr == nil && len(entries) == 0) {
			return nil
		}
		if rerr != nil {
			p.skipped = append(p.skipped, p.rel(dir)+": unreadable, not read")
			return nil
		}
	}
}

// mdBefore is the keep order of Markdown files: a file of a decision folder before any other (the
// records' priority), then path order.
func mdBefore(a, b string) int {
	ra, rb := inDecisionDir(a), inDecisionDir(b)
	switch {
	case ra && !rb:
		return -1
	case rb && !ra:
		return 1
	}
	return strings.Compare(a, b)
}

// inDecisionLog is true for a file in or under a decision log folder (decisionDirs).
func inDecisionLog(rel string) bool {
	for _, d := range decisionDirs {
		if strings.HasPrefix(rel, d+"/") {
			return true
		}
	}
	return false
}

func inDecisionDir(rel string) bool { return slices.Contains(decisionDirs, path.Dir(rel)) }

// keepFirst adds rel to kept (ordered by cmp) while it holds fewer than limit paths; past that,
// the last path in that order (rel or the one it displaces) is counted in *over instead.
func keepFirst(kept []string, rel string, limit int, cmp func(a, b string) int, over *int) []string {
	i, _ := slices.BinarySearchFunc(kept, rel, cmp)
	if len(kept) < limit {
		return slices.Insert(kept, i, rel)
	}
	*over++
	if i < len(kept) {
		return slices.Insert(kept[:len(kept)-1], i, rel)
	}
	return kept
}

// summariseOverflow adds the one skipped line for the files past the cap.
func (p *probe) summariseOverflow() {
	if p.overflow > 0 {
		p.skipped = append(p.skipped, fmt.Sprintf("%s beyond the cap of %d, not read", moreFiles(p.overflow), p.maxFiles))
	}
}

// moreFiles is the count of the count lines: "1 more file", "<n> more files".
func moreFiles(n int) string {
	if n == 1 {
		return "1 more file"
	}
	return fmt.Sprintf("%d more files", n)
}

// notMarkdown is the count of files that are not Markdown, past the cap.
func notMarkdown(n int) string {
	if n == 1 {
		return "1 more file that is not Markdown"
	}
	return fmt.Sprintf("%d more files that are not Markdown", n)
}

// findRecords picks the decision folder with the most record files (the first on a tie).
func (p *probe) findRecords() {
	for _, dir := range decisionDirs {
		var recs, extra []string
		if strings.HasPrefix(dir, "docs/") {
			for _, rel := range p.md {
				if path.Dir(rel) == dir && recordName.MatchString(path.Base(rel)) {
					recs = append(recs, rel)
				}
			}
		} else {
			full := filepath.Join(p.root, filepath.FromSlash(dir))
			info, err := os.Lstat(full)
			if err != nil {
				continue
			}
			if info.Mode()&fs.ModeSymlink != 0 {
				p.skipped = append(p.skipped, dir+": "+symlinkReason(p.root, full))
				continue
			}
			if !info.IsDir() {
				continue
			}
			entries, err := os.ReadDir(full)
			if err != nil {
				p.skipped = append(p.skipped, dir+": unreadable, not read")
				continue
			}
			for _, e := range entries {
				if !e.Type().IsRegular() {
					continue
				}
				switch name := e.Name(); {
				case recordName.MatchString(name):
					recs = append(recs, dir+"/"+name)
				case name == "README.md" || name == "INDEX.md" || name == "index.md":
					extra = append(extra, dir+"/"+name)
				}
			}
		}
		if len(recs) > len(p.records) {
			p.recordDir, p.records, p.extra = dir, recs, extra
		}
	}
}

func (p *probe) rel(full string) string {
	r, err := filepath.Rel(p.root, full)
	if err != nil {
		return filepath.ToSlash(full)
	}
	return filepath.ToSlash(r)
}

// symlinkReason says why a symlink is skipped; it is never followed, inside the root or not.
func symlinkReason(root, full string) string {
	target, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "symlink, not followed"
	}
	if r, err := filepath.Rel(root, target); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "symlink to outside the root, not followed"
	}
	return "symlink, not followed"
}

// readFile reads one file (never through a symlink) and returns its text, BOM stripped and CRLF
// made LF, or the reason it was skipped.
func readFile(root, rel string, maxBytes, head int) ([]byte, string) {
	full := filepath.Join(root, filepath.FromSlash(rel))
	li, err := os.Lstat(full)
	if err != nil {
		return nil, "unreadable, not read"
	}
	if li.Mode()&fs.ModeSymlink != 0 {
		return nil, symlinkReason(root, full)
	}
	if head == 0 && li.Size() > int64(maxBytes) {
		return nil, fmt.Sprintf("over %d bytes, not read", maxBytes)
	}
	if !li.Mode().IsRegular() {
		return nil, "not a regular file, not read"
	}
	f, err := fileio.Open(full) // never blocks, should the path become a FIFO after the Lstat
	if err != nil {
		return nil, "unreadable, not read"
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !os.SameFile(li, fi) {
		return nil, "changed while read, not read"
	}
	limit := maxBytes
	if head > 0 {
		limit = head
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, "unreadable, not read"
	}
	if len(data) > limit {
		if head == 0 {
			return nil, fmt.Sprintf("over %d bytes, not read", maxBytes)
		}
		data = trimPartialRune(data[:limit])
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) {
		return nil, "not valid UTF-8, not read"
	}
	return bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), ""
}

// trimPartialRune drops a rune cut at the end of a head read.
func trimPartialRune(data []byte) []byte {
	i := len(data) - 1
	for i > 0 && len(data)-i < utf8.UTFMax && !utf8.RuneStart(data[i]) {
		i--
	}
	if i >= 0 && !utf8.FullRune(data[i:]) {
		return data[:i]
	}
	return data
}

func (p *probe) isRecord(rel string) bool {
	return slices.Contains(p.records, rel)
}

// statusEligible: a doc that should carry a status line (approach section 2), the exemptions of
// docs check: under docs/, not a decision record, not the record template's copy
// (isTemplateCopy), not under a history folder, not a spec or plan by the [spec] globs unless
// the project chose the playbook spec format.
func (p *probe) statusEligible(rel string) bool {
	if p.isRecord(rel) || isRecordFile(rel) || isTemplateCopy(rel) || underHistory(rel) {
		return false
	}
	return p.spec.status || !p.spec.specOrPlan(rel)
}

// statusCounts counts the read eligible docs, those with a status line in the format and those
// with any status line (format or own shape), and lists the read eligible docs without one.
func (p *probe) statusCounts() (eligible, inFormat, anyShape int, missing []string) {
	for _, rel := range p.md {
		data, ok := p.data[rel]
		if !ok || !p.statusEligible(rel) {
			continue
		}
		eligible++
		if _, ok := speccheck.SpecStatus(data); ok {
			inFormat++
			anyShape++
			continue
		}
		if _, ok := ownStatus(data); ok {
			anyShape++
			continue
		}
		missing = append(missing, rel)
	}
	return eligible, inFormat, anyShape, missing
}

// styleOf decides the style from a probe; the one rule for Scan and Quick.
func styleOf(p *probe) Style {
	if len(p.md) < minDocs {
		return StyleNone
	}
	recs, madr := 0, 0
	for _, rel := range p.records {
		data, ok := p.data[rel]
		if !ok {
			continue
		}
		recs++
		if _, isMadr := recordStatus(data); isMadr {
			madr++
		}
	}
	eligible, inFormat, _, _ := p.statusCounts()
	if recs > 0 && madr == recs && eligible > 0 && inFormat*10 >= eligible*8 {
		return StyleClose
	}
	return StyleOwn
}

// Quick is the setup detector's cheap subset of Scan: it lists docs/ and the decision folders and
// reads at most 64 files, each only up to its first 4 KiB. It returns the same Style as Scan for
// a docs tree within that bound.
func Quick(ctx context.Context, root string) (Style, error) {
	sv, _ := readSpecView(root) // an unreadable buenzli.toml: the defaults (the setup item for it reports it)
	p, err := collect(ctx, root, sv, readLimits{files: quickFiles, head: quickHead, records: quickRecords})
	if err != nil {
		return StyleNone, err
	}
	return styleOf(p), nil
}

// ownLine is a status line in any shape: a blockquote whose first bold text names a state (or is
// "Status (<date>):"), with a date on the line.
var (
	ownLine = regexp.MustCompile(`^>\s*\*\*([^*]+)\*\*(.*)$`)
	isoDate = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
)

// ownStatus reads the first non-blank line as a status line of any shape; word is the state,
// lower case ("current", "historical", ...).
func ownStatus(data []byte) (word string, ok bool) {
	line := firstLine(data)
	m := ownLine.FindStringSubmatch(line)
	if m == nil || !isoDate.MatchString(line) {
		return "", false
	}
	bold := strings.TrimSpace(m[1])
	if strings.HasPrefix(bold, "Status") {
		f := strings.Fields(m[2])
		if len(f) == 0 {
			return "", false
		}
		return strings.ToLower(strings.Trim(f[0], ".,;:")), true
	}
	return strings.ToLower(strings.TrimRight(bold, ":")), true
}

func firstLine(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) != "" {
			return line
		}
	}
	return ""
}

// frontMatter is a record's front matter as the inventory reads it: the fields of
// frontMatterFields, the reader docs check uses, without their line numbers.
func frontMatter(data []byte) (map[string]string, bool) {
	fields, _, ok := frontMatterFields(string(data))
	if !ok {
		return nil, false
	}
	fm := make(map[string]string, len(fields))
	for k, e := range fields {
		fm[k] = e.value
	}
	return fm, true
}

var (
	bulletStatus  = regexp.MustCompile(`^\s*[-*]\s+\*\*Status:?\*\*:?\s*(.+)$`)
	boldStatus    = regexp.MustCompile(`^\*\*Status:?\*\*:?\s*(.+)$`)
	plainStatus   = regexp.MustCompile(`^Status:\s*(.+)$`)
	headingStatus = regexp.MustCompile(`^#{1,6}\s+Status\s*:?\s*$`)
)

// recordStatus reads a decision record's status: MADR front matter `status:` (madr true), a
// `**Status:**` bullet or line, a `Status:` line, or the line under a `## Status` heading.
func recordStatus(data []byte) (status string, madr bool) {
	if fm, ok := frontMatter(data); ok && fm["status"] != "" {
		return fm["status"], true
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		for _, re := range []*regexp.Regexp{bulletStatus, boldStatus, plainStatus} {
			if m := re.FindStringSubmatch(line); m != nil {
				return cleanStatus(m[1]), false
			}
		}
		if headingStatus.MatchString(line) {
			for _, next := range lines[i+1:] {
				if strings.TrimSpace(next) == "" {
					continue
				}
				if strings.HasPrefix(next, "#") {
					break
				}
				return cleanStatus(next), false
			}
		}
	}
	return "", false
}

func cleanStatus(s string) string {
	return strings.TrimRight(strings.Trim(strings.TrimSpace(s), "*_` "), ".")
}
