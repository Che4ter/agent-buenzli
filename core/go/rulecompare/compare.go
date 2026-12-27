// Package rulecompare is `buenzli rules compare`: it sorts every rule line of the hand-copied rule
// files of a project (setup.HandCopies, the selection of the core.hand_copy item) against the
// playbook at a ref. It only reads the project; the playbook comes from BUENZLI_CHECKOUT or the
// fetch cache of fetch-rules (fetchrules.Source).
package rulecompare

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/ruleids"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

// The verdicts of a Row.
const (
	Covered    = "covered"    // the playbook has the id with the same list item (ruleids.Line.Item)
	Edited     = "edited"     // the playbook has the id with another item text or body
	Foreign    = "foreign"    // the playbook has the id for a rule about something else (alike)
	Retired    = "retired"    // the playbook line of the id is retired; See names its successors
	Unknown    = "unknown"    // a registered prefix whose id the playbook at that ref does not have for this project ([spec] ui)
	Own        = "own"        // an unregistered prefix: the project's own rule
	Unreadable = "unreadable" // the whole file: not UTF-8, over the read cap or not readable
)

// Row is one rule item of a hand copy (No its head line, End its last line, body included, both
// 1-based: the item is exactly lines No..End; Local and Playbook the whole item,
// ruleids.Line.Item: head text, then each body line on its own line), or the one row of an
// unreadable file (No 0, End 0, ID "", Local the reason).
type Row struct {
	File         string   `json:"file"`
	No           int      `json:"no"`
	End          int      `json:"end"`
	ID           string   `json:"id"`
	Verdict      string   `json:"verdict"`
	Local        string   `json:"local"`
	Playbook     string   `json:"playbook"`
	PlaybookFile string   `json:"playbook_file"`
	See          []string `json:"see"`
}

// FileSummary counts the rows of one hand copy. OtherLines are the non-blank lines that are not
// rule lines; GeneratedName is set when the name is one a generator writes for the playbook files
// of the found stacks (fetchrules.OutputName); Rest is one of RestNone, RestPlaybook, RestOwn.
type FileSummary struct {
	File          string `json:"file"`
	GeneratedName bool   `json:"generated_name"`
	Covered       int    `json:"covered"`
	Edited        int    `json:"edited"`
	Foreign       int    `json:"foreign"`
	Retired       int    `json:"retired"`
	Unknown       int    `json:"unknown"`
	Own           int    `json:"own"`
	OtherLines    int    `json:"other_lines"`
	Rest          string `json:"rest"`
}

// The values of FileSummary.Rest: what a hand copy keeps once every covered and edited item is
// removed. RestNone: only front matter, Markdown headings and blank lines; RestPlaybook: also lines
// that are, whitespace collapsed, a line of the playbook's rule files (its source comment, its
// notes); RestOwn: any other line, the items of own, foreign, unknown and retired rows included, and an
// unreadable file.
const (
	RestNone     = "none"
	RestPlaybook = "playbook"
	RestOwn      = "own"
)

// Report is the whole comparison: the source (Repo the configured or default repository, what
// buenzli.toml may carry; Checkout "BUENZLI_CHECKOUT=<dir>" when that folder was read instead,
// else empty), the stacks fetched (core always, not listed), the rows in file and line order, one
// summary per file, and GeneratedIDs: the rule ids of the files under .claude/rules that carry a
// generated header (sorted, each once), the ids the generators already deliver.
type Report struct {
	Root         string        `json:"root"`
	Repo         string        `json:"repo"`
	Checkout     string        `json:"checkout"`
	Ref          string        `json:"ref"`
	SHA          string        `json:"sha"`
	Stacks       []string      `json:"stacks"`
	Rows         []Row         `json:"rows"`
	Files        []FileSummary `json:"files"`
	GeneratedIDs []string      `json:"generated_ids"`
}

// Options are the inputs of Compare; empty Repo or Ref fall back to buenzli.toml, then the default.
type Options struct {
	Root, Repo, Ref string
}

// entry is one rule line of the playbook.
type entry struct {
	line ruleids.Line
	file string // slash path in the playbook
}

// localFile is one hand copy as read.
type localFile struct {
	name   string
	text   string
	reason string // set when unreadable
}

// Compare builds the Report. Notes that do not stop the run (the file cap) go to stderr.
func Compare(ctx context.Context, opts Options, stderr io.Writer) (Report, error) {
	pc, err := fetchrules.ReadConfig(opts.Root)
	if err != nil {
		return Report{}, err
	}
	spec, err := pc.Spec()
	if err != nil {
		return Report{}, err
	}
	repo, ref := source(opts, pc)
	files, stacks, err := readHandCopies(opts.Root, stderr)
	if err != nil {
		return Report{}, err
	}
	dir, sha, err := fetchrules.Source(ctx, fetchrules.SourceRequest{Root: opts.Root, Repo: repo, Ref: ref, Stacks: stacks, Core: true}, stderr)
	if err != nil {
		return Report{}, err
	}
	for _, s := range stacks {
		if !isDir(filepath.Join(dir, "stacks", s)) {
			fmt.Fprintf(stderr, "rules compare: warning: the playbook at %s has no stacks/%s/; its rule lines are unknown\n", ref, s)
		}
	}
	index, names, pbLines, err := playbookIndex(dir, stacks, spec.HasUI())
	if err != nil {
		return Report{}, err
	}

	generated, err := generatedIDs(opts.Root)
	if err != nil {
		return Report{}, err
	}
	r := Report{Root: opts.Root, Repo: fetchrules.ResolveRepo(opts.Root, repo), Ref: ref, SHA: sha, Stacks: stacks,
		Rows: []Row{}, Files: []FileSummary{}, GeneratedIDs: generated}
	if checkout := os.Getenv("BUENZLI_CHECKOUT"); checkout != "" {
		r.Checkout = "BUENZLI_CHECKOUT=" + checkout // the playbook read; repo is not used
	}
	for _, lf := range files {
		rows, sum := judgeFile(lf, names[lf.name], index, pbLines)
		r.Rows = append(r.Rows, rows...)
		r.Files = append(r.Files, sum)
	}
	return r, nil
}

// readHandCopies reads the hand copies under root (at most setup.MaxFiles, a warning on stderr
// past that) and the sorted stacks, other than core, whose rule ids they name.
func readHandCopies(root string, stderr io.Writer) ([]localFile, []string, error) {
	scan := setup.HandCopies(root)
	if scan.DirErr != nil {
		return nil, nil, scan.DirErr
	}
	if scan.Truncated {
		fmt.Fprintf(stderr, "rules compare: warning: more than %d rule files in .claude/rules; only the first %d in name order are compared\n", setup.MaxFiles, setup.MaxFiles)
	}
	var files []localFile
	stackSet := map[string]bool{}
	for _, f := range scan.Files {
		lf := localFile{name: setup.RulePath(root, f.Path)}
		switch {
		case f.Err != nil:
			lf.reason = f.Err.Error()
		case !utf8.Valid(f.Data):
			lf.reason = "not valid UTF-8"
		default:
			lf.text = string(f.Data)
		}
		if f.Data != nil {
			for _, l := range ruleids.Parse(string(f.Data)) {
				if s := ruleids.StackOf(l.Prefix); s != "" && s != "core" {
					stackSet[s] = true
				}
			}
		}
		files = append(files, lf)
	}
	stacks := make([]string, 0, len(stackSet))
	for s := range stackSet {
		stacks = append(stacks, s)
	}
	slices.Sort(stacks)
	return files, stacks, nil
}

// judgeFile is the rows of one hand copy (one per rule line, or one Unreadable row) and its
// summary; generatedName reports whether its name is one a generator writes.
func judgeFile(lf localFile, generatedName bool, index map[string]entry, pbLines map[string]bool) ([]Row, FileSummary) {
	sum := FileSummary{File: lf.name, GeneratedName: generatedName}
	if lf.reason != "" {
		sum.Rest = RestOwn
		return []Row{{File: lf.name, Verdict: Unreadable, Local: lf.reason, See: []string{}}}, sum
	}
	lines := ruleids.Parse(lf.text)
	sum.OtherLines = nonBlank(lf.text)
	for _, l := range lines {
		sum.OtherLines -= 1 + len(l.Body)
	}
	var rows []Row
	for _, l := range lines {
		row := judge(l, index)
		row.File = lf.name
		rows = append(rows, row)
		switch row.Verdict {
		case Covered:
			sum.Covered++
		case Edited:
			sum.Edited++
		case Foreign:
			sum.Foreign++
		case Retired:
			sum.Retired++
		case Unknown:
			sum.Unknown++
		case Own:
			sum.Own++
		}
	}
	sum.Rest = rest(lf.text, rows, pbLines)
	return rows, sum
}

// rest judges the lines of text that stay once the covered and edited rows (their lines no..end)
// are removed; front matter at the start, Markdown headings and blank lines count as nothing.
func rest(text string, rows []Row, pbLines map[string]bool) string {
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(text, "\uFEFF"), "\r\n", "\n"), "\n")
	gone := make([]bool, len(lines)+1)
	for _, row := range rows {
		if row.Verdict != Covered && row.Verdict != Edited {
			continue
		}
		for n := row.No; n <= row.End && n <= len(lines); n++ {
			gone[n] = true
		}
	}
	start := 0
	if _, body, ok := mdscan.FrontMatter(strings.Join(lines, "\n")); ok {
		start = body
	}
	verdict := RestNone
	for i := start; i < len(lines); i++ {
		line := strings.Join(strings.Fields(lines[i]), " ")
		if gone[i+1] || line == "" || headingRE.MatchString(line) {
			continue
		}
		if !pbLines[line] {
			return RestOwn
		}
		verdict = RestPlaybook
	}
	return verdict
}

var headingRE = regexp.MustCompile(`^#{1,6}( |$)`)

// judge gives the verdict of one local rule line.
func judge(l ruleids.Line, index map[string]entry) Row {
	row := Row{No: l.No, End: l.End, ID: l.ID, Local: l.Item(), See: []string{}}
	if !ruleids.Registered(l.Prefix) {
		row.Verdict = Own
		return row
	}
	e, ok := index[l.ID]
	if !ok {
		row.Verdict = Unknown
		return row
	}
	row.Playbook, row.PlaybookFile = e.line.Item(), e.file
	switch {
	case e.line.Retired:
		row.Verdict = Retired
		row.See = append(row.See, e.line.See...)
	case e.line.Item() == l.Item(): // the whole list item, body lines included
		row.Verdict = Covered
	case !alike(l.Item(), e.line.Item()):
		row.Verdict = Foreign
	default:
		row.Verdict = Edited
	}
	return row
}

// source is the repo and ref to compare against: the options, else the root's buenzli.toml (repo,
// ref; an Elixir-form file has neither), else fetchrules.DefaultRepo at v<the binary's version>.
func source(opts Options, pc *fetchrules.ParsedConfig) (repo, ref string) {
	repo, ref = opts.Repo, opts.Ref
	raw := pc.Raw()
	if s, ok := raw["repo"].(string); ok && repo == "" {
		repo = s
	}
	if s, ok := raw["ref"].(string); ok && ref == "" {
		ref = s
	}
	if repo == "" {
		repo = fetchrules.DefaultRepo
	}
	if ref == "" {
		ref = "v" + version.String()
	}
	return repo, ref
}

// playbookIndex reads the rule lines of every rule file a generator would write from the fetched
// playbook (core/rules/core-*.md, stacks/<s>/rules/*.md and stacks/<s>/modules/*.md, no README):
// id -> line (the first one in path order wins), the set of output names, and the set of their
// non-blank lines, whitespace collapsed (rest reads it). ui selects the text of a source with ui and
// no-ui blocks, as the generators do (fetchrules.SelectUI).
func playbookIndex(dir string, stacks []string, ui bool) (map[string]entry, map[string]bool, map[string]bool, error) {
	folders := []string{"core/rules"}
	for _, s := range stacks {
		folders = append(folders, "stacks/"+s+"/rules", "stacks/"+s+"/modules")
	}
	index := map[string]entry{}
	names := map[string]bool{}
	lines := map[string]bool{}
	for _, folder := range folders {
		folderPath := filepath.Join(dir, filepath.FromSlash(folder))
		paths, err := fileio.List(folderPath, ".md")
		if err != nil {
			if folder != "core/rules" && fileio.IsNotExist(err, folderPath) {
				continue // a stack without modules, or a stack the playbook at this ref lacks
			}
			return nil, nil, nil, err
		}
		if len(paths) > setup.MaxFiles {
			return nil, nil, nil, fmt.Errorf("%s: more than %d rule files", folder, setup.MaxFiles)
		}
		for _, path := range paths {
			rel := folder + "/" + filepath.Base(path)
			name, ok := fetchrules.OutputName(rel)
			if !ok {
				continue
			}
			data, err := fileio.Read(path, setup.MaxFileBytes)
			if err != nil {
				return nil, nil, nil, err
			}
			if !utf8.Valid(data) {
				return nil, nil, nil, fmt.Errorf("%s: not valid UTF-8", rel)
			}
			text, _, err := fetchrules.SelectUI(string(data), ui)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("%s: %v", rel, err)
			}
			names[name] = true
			for _, line := range strings.Split(text, "\n") {
				if l := strings.Join(strings.Fields(line), " "); l != "" {
					lines[l] = true
				}
			}
			for _, l := range ruleids.Parse(text) {
				if _, seen := index[l.ID]; !seen {
					index[l.ID] = entry{line: l, file: rel}
				}
			}
		}
	}
	return index, names, lines, nil
}

// generatedIDs reads the rule ids of the regular .md files directly under root/.claude/rules whose
// start carries a generated header (setup.HasGeneratedHeader); at most setup.MaxFiles files, each
// up to setup.MaxFileBytes after its first setup.HeaderBytes showed the header (rule INPUT-03). A missing folder is no id; an unreadable folder or file is
// an error (the skill's check must not pass on a partial read).
func generatedIDs(root string) ([]string, error) {
	ids := []string{}
	rulesPath := filepath.Join(root, ".claude", "rules")
	paths, err := fileio.List(rulesPath, ".md")
	if fileio.IsNotExist(err, rulesPath) {
		return ids, nil
	}
	if err != nil {
		return nil, err
	}
	if len(paths) > setup.MaxFiles {
		return nil, fmt.Errorf(".claude/rules: more than %d rule files", setup.MaxFiles)
	}
	seen := map[string]bool{}
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		head, err := fileio.Head(path, setup.HeaderBytes)
		if err != nil {
			return nil, err
		}
		if !setup.HasGeneratedHeader(string(head)) {
			continue // a hand copy or an own file: the rows cover it
		}
		data, err := fileio.Read(path, setup.MaxFileBytes)
		if err != nil {
			return nil, err
		}
		for _, l := range ruleids.Parse(string(data)) {
			if !seen[l.ID] {
				seen[l.ID] = true
				ids = append(ids, l.ID)
			}
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// nonBlank counts the non-blank lines of text (CRLF and a BOM read as ruleids.Parse reads them).
func nonBlank(text string) int {
	n := 0
	for _, l := range strings.Split(strings.TrimPrefix(text, "\xef\xbb\xbf"), "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return n
}
