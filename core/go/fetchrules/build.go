package fetchrules

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/rulerequest"
)

// coreGlobs is, per core file, the union of the stack rows of the table in core/rules/README.md.
func coreGlobs(playbook string, stacks []string) (map[string][]string, error) {
	table, _, err := coreGlobsRow(playbook, stacks)
	return table, err
}

// specRules is the playbook file with a text for projects with a UI and one for those without.
const specRules = "core/rules/core-spec.md"

// coreNone is the table row of a project with no stack (`stacks = []`).
const coreNone = "None"

// coreGlobsRow is coreGlobs plus the set of core files the table has no glob for in the chosen
// row. With no stack the row is coreNone and a file whose cell has no glob is left out (skipped);
// with stacks, such a cell is an error as before.
func coreGlobsRow(playbook string, stacks []string) (map[string][]string, map[string]bool, error) {
	coreOnly := len(stacks) == 0
	if coreOnly {
		stacks = []string{coreNone}
	}
	files, rows, err := readGlobsTable(playbook)
	if err != nil {
		return nil, nil, err
	}
	skipped := map[string]bool{}
	table := map[string][]string{}
	for _, stack := range stacks {
		row := globsRow(rows, stack)
		if row == nil && coreOnly {
			return nil, nil, errf("core/rules/README.md has no core-only globs row (`%s`); set `core = false` in %s or add the row to the playbook", coreNone, projconfig.Name)
		}
		if row == nil {
			way := "raise `ref` in " + projconfig.Name + " to a release that has it"
			if slices.Contains(stacks, "elixir") {
				way = raiseMixTag
			}
			return nil, nil, errf("core/rules/README.md has no globs row for stack %q: %s; %s, set `core = false` in %s or add the row to the playbook", stack, noSuchStack, way, projconfig.Name)
		}
		for i, name := range files {
			if i+1 >= len(row) {
				break
			}
			globs := cellGlobs(row[i+1])
			if len(globs) == 0 && coreOnly {
				skipped[name] = true
				continue
			}
			if len(globs) == 0 {
				return nil, nil, errf("core/rules/README.md: no globs for %s in the %s row", name, stack)
			}
			for _, g := range globs {
				if !slices.Contains(table[name], g) {
					table[name] = append(table[name], g)
				}
			}
		}
	}
	return table, skipped, nil
}

// readGlobsTable reads the "Globs per stack" table of core/rules/README.md: the file names of its
// head row (backticks trimmed) and its body rows (each a list of stripped cells).
func readGlobsTable(playbook string) (files []string, rows [][]string, err error) {
	text, err := readText(filepath.Join(playbook, "core/rules/README.md"))
	if err != nil {
		return nil, nil, err
	}
	section := strings.SplitN(text, "## Globs per stack", 2)
	if len(section) < 2 {
		return nil, nil, errf("core/rules/README.md has no 'Globs per stack' table")
	}
	for line := range strings.Lines(strings.SplitN(section[1], "\n## ", 2)[0]) {
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		rows = append(rows, cells)
	}
	if len(rows) == 0 {
		return nil, nil, errf("core/rules/README.md: the table under 'Globs per stack' has no rows")
	}
	for _, c := range rows[0][1:] {
		files = append(files, strings.Trim(c, "`"))
	}
	if len(rows) >= 2 {
		return files, rows[2:], nil
	}
	return files, nil, nil
}

// globsRow is the row of rows whose first cell names stack (case folded); nil when none does.
func globsRow(rows [][]string, stack string) []string {
	for _, r := range rows {
		if strings.EqualFold(r[0], stack) {
			return r
		}
	}
	return nil
}

// cellGlobs is the backticked globs of a table cell.
func cellGlobs(cell string) []string {
	var globs []string
	for _, m := range globRe.FindAllStringSubmatch(cell, -1) {
		globs = append(globs, m[1])
	}
	return globs
}

var globRe = regexp.MustCompile("`([^`]+)`")

// outFile is one generated file; tableEntry one glob-table row (insertion order is the file order).
type (
	outFile struct {
		rel, text string
	}
	tableEntry struct {
		name  string
		paths []string
	}
	output struct {
		name, rel string   // rel is the playbook file, "" for a file of the project's own
		corePaths []string // the globs table row of a core file; nil when it has none
	}
	// job is what one run works with. req is what the stack's own build tool said about the project;
	// a project that lists "elixir" has one, any other has none.
	job struct {
		root          string
		cfg           *projconfig.Config
		req           *rulerequest.Request
		playbook, sha string
	}
)

func readDirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, callFailed(dir, err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	slices.Sort(names)
	return names, nil
}

// OutputName is the .claude/rules name a generator writes for the playbook file rel (slash
// separated): `core/rules/core-<x>.md` keeps its name, `stacks/elixir/rules/<x>.md` and
// `stacks/elixir/modules/<x>.md` are `<x>.md` (the unprefixed Elixir names of mix
// buenzli.rules_sync), `stacks/<s>/rules/<x>.md` and `stacks/<s>/modules/<x>.md` are `<s>-<x>.md`.
// ok is false for any other path, a README and a core file without the `core-` prefix.
func OutputName(rel string) (name string, ok bool) {
	parts := strings.Split(rel, "/")
	base := parts[len(parts)-1]
	if !strings.HasSuffix(base, ".md") || base == "README.md" {
		return "", false
	}
	switch {
	case len(parts) == 3 && parts[0] == "core" && parts[1] == "rules":
		if !strings.HasPrefix(base, "core-") {
			return "", false
		}
		return base, true
	case len(parts) == 4 && parts[0] == "stacks" && parts[1] != "" && (parts[2] == "rules" || parts[2] == "modules"):
		if parts[1] == "elixir" {
			return base, true
		}
		return parts[1] + "-" + base, true
	}
	return "", false
}

// isElixir reports whether o is a file of the Elixir stack, or one of the project's own, which only
// that stack has.
func (o output) isElixir() bool { return o.rel == "" || strings.HasPrefix(o.rel, "stacks/elixir/") }

// layout is where the project's code lies, for the playbook's globs.
func (j job) layout() rulerequest.Layout {
	folder := ""
	if j.cfg.OTPApp != nil {
		folder = *j.cfg.OTPApp
	}
	if j.req != nil {
		return j.req.Layout(j.root, folder)
	}
	return rulerequest.OneApp(folder)
}

// built is the generated files and the glob-table rows in write order, the notes for stderr and the
// files of the project that have a part in the files.
type built struct {
	files          []outFile
	table          []tableEntry
	notes, sources []string
}

// build makes the files of the config.
func (j job) build() (built, error) {
	planned, notes, err := j.plan()
	if err != nil {
		return built{}, err
	}
	b, err := j.render(planned)
	b.notes = append(notes, b.notes...)
	return b, err
}

// plan returns the files of the config with their globs, in write order, and the notes for stderr.
func (j job) plan() ([]plannedFile, []string, error) {
	var outputs []output
	if j.cfg.Core {
		var err error
		if outputs, err = coreOutputs(j.cfg, j.playbook); err != nil {
			return nil, nil, err
		}
	}
	stackOuts, err := j.stackOutputs()
	if err != nil {
		return nil, nil, err
	}
	outputs = append(outputs, stackOuts...)
	outputs = append(outputs, j.ownOutputs(outputs)...)
	if err := checkOverridesMatch(j.cfg, outputs); err != nil {
		return nil, nil, err
	}
	if err := checkNames(outputs); err != nil {
		return nil, nil, err
	}
	return j.plannedFiles(outputs)
}

// checkNames refuses two outputs of one name, such as an Elixir rule file and a module.
func checkNames(outputs []output) error {
	seen := map[string]string{}
	for _, o := range outputs {
		if first, twice := seen[o.name]; twice {
			return errf("two rule files would be written to %s: %s and %s", o.name, first, o.rel)
		}
		seen[o.name] = o.rel
	}
	return nil
}

// coreOutputs is the core rule files to write, with their globs.
func coreOutputs(cfg *projconfig.Config, playbook string) ([]output, error) {
	globs, skipped, err := coreGlobsRow(playbook, cfg.Stacks)
	if err != nil {
		return nil, err
	}
	names, err := readDirNames(filepath.Join(playbook, "core/rules"))
	if err != nil {
		return nil, err
	}
	var outputs []output
	for _, fname := range names {
		if !strings.HasPrefix(fname, "core-") || !strings.HasSuffix(fname, ".md") || skipped[fname] {
			continue
		}
		if strings.ContainsFunc(fname, unicode.IsSpace) {
			return nil, errf("core/rules/%s: whitespace in a file name cannot go in the generated header", fname)
		}
		name, _ := OutputName("core/rules/" + fname)
		outputs = append(outputs, output{name, "core/rules/" + fname, globs[fname]})
	}
	return outputs, nil
}

// stackOutputs is the rule and module files of the listed stacks, in stack order, rules before
// modules.
func (j job) stackOutputs() ([]output, error) {
	var outputs []output
	for _, stack := range j.cfg.Stacks {
		for _, sub := range []string{"rules", "modules"} {
			names, err := stackFileNames(j.cfg, j.playbook, stack, sub)
			if err != nil {
				return nil, err
			}
			for _, name := range names {
				if name == "README" {
					continue
				}
				if strings.ContainsFunc(name, unicode.IsSpace) {
					return nil, errf("stacks/%s/%s/%s.md: whitespace in a file name cannot go in the generated header", stack, sub, name)
				}
				rel := "stacks/" + stack + "/" + sub + "/" + name + ".md"
				if err := inside(j.playbook, rel); err != nil {
					return nil, err
				}
				if fi, err := os.Stat(filepath.Join(j.playbook, rel)); err != nil || !fi.Mode().IsRegular() {
					return nil, errf("%s does not exist at %s", rel, j.sha[:min(12, len(j.sha))])
				}
				out, _ := OutputName(rel)
				outputs = append(outputs, output{out, rel, nil})
			}
		}
	}
	return outputs, nil
}

// ownOutputs is the files that the project makes of other packages' texts: an override with
// `upstream` and `paths` of a name that is not in outputs.
func (j job) ownOutputs(outputs []output) []output {
	if j.req == nil {
		return nil
	}
	var own []output
	for _, name := range j.cfg.OverrideNames {
		o := j.cfg.Overrides[name]
		if o.Upstream != nil && o.HasPaths && !slices.ContainsFunc(outputs, func(out output) bool { return out.name == name }) {
			own = append(own, output{name: name})
		}
	}
	return own
}

// stackFileNames is the file names (without .md) of a stack's sub folder: the configured modules
// for "modules", the sorted .md files of the folder for "rules" (none when the folder is missing).
func stackFileNames(cfg *projconfig.Config, playbook, stack, sub string) ([]string, error) {
	if sub == "modules" {
		return cfg.Modules[stack], nil
	}
	dir := filepath.Join(playbook, "stacks", stack, sub)
	all, err := readDirNames(dir)
	if err != nil {
		if fileio.IsDir(dir) {
			return nil, err
		}
		return nil, nil
	}
	var names []string
	for _, f := range all {
		if strings.HasSuffix(f, ".md") {
			names = append(names, f[:len(f)-3])
		}
	}
	slices.Sort(names)
	return names, nil
}

// checkOverridesMatch refuses a core file without globs and without an override that gives it
// paths or skips it, and an override that names no generated file.
func checkOverridesMatch(cfg *projconfig.Config, outputs []output) error {
	for _, o := range outputs {
		ov := cfg.Overrides[o.name]
		if strings.HasPrefix(o.rel, "core/rules/") && o.corePaths == nil && !ov.HasPaths && !ov.Skip {
			return errf("%s has no column in the 'Globs per stack' table of core/rules/README.md; add the column to the playbook or set [overrides.\"%s\"] paths in %s", o.rel, o.name, projconfig.Name)
		}
	}
	var unknown []string
	for _, name := range cfg.OverrideNames {
		if !slices.ContainsFunc(outputs, func(o output) bool { return o.name == name }) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		hint := ""
		if slices.ContainsFunc(unknown, func(name string) bool { return cfg.Overrides[name].Upstream != nil }) {
			hint = "; a file of the project's own needs `upstream` and `paths`"
		}
		return errf("[overrides] names no generated file: %s%s", strings.Join(unknown, ", "), hint)
	}
	return nil
}

// codeUse tracks, per [code] stack, how far its globs got: the marked files it applies to, those
// without an override that sets paths, and those that took at least one new glob.
type codeUse struct{ marked, open, reached int }

// codeStacks is the stacks whose [code] globs a marked output takes, in cfg.Stacks order: for a
// stack file only its own stack, for a core file every stack with a [code] entry.
func codeStacks(cfg *projconfig.Config, o output) (stacks []string) {
	for _, s := range cfg.Stacks {
		if _, ok := cfg.Code[s]; !ok {
			continue
		}
		if strings.HasPrefix(o.rel, "stacks/") && !strings.HasPrefix(o.rel, "stacks/"+s+"/") {
			continue
		}
		stacks = append(stacks, s)
	}
	return stacks
}

// noteSkippedCode counts a skipped marked file as marked and not open, so the refusal names the
// skip and not the ref. A file that cannot be read or parsed is not counted (it is skipped anyway).
func noteSkippedCode(cfg *projconfig.Config, playbook string, o output, use map[string]*codeUse) {
	src, err := readText(filepath.Join(playbook, o.rel))
	if err != nil {
		return
	}
	if _, code, _, err := splitFrontmatter(src); err != nil || !code {
		return
	}
	for _, s := range codeStacks(cfg, o) {
		if use[s] == nil {
			use[s] = &codeUse{}
		}
		use[s].marked++
	}
}

// checkCodeReached refuses a [code] stack none of whose globs reached a file, one message per cause.
func checkCodeReached(cfg *projconfig.Config, use map[string]*codeUse) error {
	for _, s := range cfg.CodeNames {
		u := use[s]
		switch {
		case u == nil || u.marked == 0:
			return errf("no generated file takes [code] %s (the ref predates [code]); raise ref or remove the line", s)
		case u.open == 0:
			return errf("[code] %s reaches no file: every code-layer file has [overrides] paths or skip", s)
		case u.reached == 0:
			return errf("[code] %s adds nothing: every glob is already in the defaults", s)
		}
	}
	return nil
}

// plannedFile is one planned file: its output, the globs it has in this project, and what the playbook
// says for it (all empty for a file of the project's own).
type plannedFile struct {
	output
	paths    []string
	playbook []string // the playbook's globs as they stand there
	body     string   // the playbook file without its frontmatter
}

// plannedFiles reads each output's source and returns the files to write with their globs, and the
// notes. An output that an override skips is left out, and so is one that has no place in an
// umbrella. The body is the one for the project's `[spec] ui` (SelectUI).
func (j job) plannedFiles(outputs []output) (files []plannedFile, notes []string, err error) {
	use := map[string]*codeUse{}
	layout := j.layout()
	for _, o := range outputs {
		ov := j.cfg.Overrides[o.name]
		if ov.Skip {
			noteSkippedCode(j.cfg, j.playbook, o, use)
			continue
		}
		f := plannedFile{output: o}
		var code bool
		if o.rel != "" {
			src, err := readText(filepath.Join(j.playbook, o.rel))
			if err != nil {
				return nil, nil, err
			}
			src, marked, err := SelectUI(src, j.cfg.Spec.HasUI())
			if err != nil {
				return nil, nil, errf("%s: %v", o.rel, err)
			}
			if o.rel == specRules && !marked && !j.cfg.Spec.HasUI() {
				notes = append(notes, fmt.Sprintf("note: [spec] ui = false: %s at this ref predates the text for a project without a UI, written as it is; raise ref (Elixir: the :buenzli_elixir version)", o.name))
			}
			if f.playbook, code, f.body, err = splitFrontmatter(src); err != nil {
				return nil, nil, err
			}
		}
		if o.corePaths != nil {
			f.playbook = o.corePaths
		}
		if len(f.playbook) == 0 && ov.AddPaths != nil {
			return nil, nil, errf("[overrides.\"%s\"] add_paths: the file has no globs, it loads everywhere; `paths` would limit it", o.name)
		}
		var more []string
		if f.paths, more, err = j.globsOf(o, layout.Fit(f.playbook), code, use); err != nil {
			return nil, nil, err
		}
		notes = append(notes, more...)
		if len(f.paths) == 0 && len(f.playbook) > 0 && !ov.HasPaths { // without globs it would load everywhere
			notes = append(notes, fmt.Sprintf("note: %s is not written: no app of the umbrella has a folder it is for", o.name))
			continue
		}
		files = append(files, f)
	}
	return files, notes, checkCodeReached(j.cfg, use)
}

// render makes the files of planned; its notes are those about the texts.
func (j job) render(planned []plannedFile) (built, error) {
	texts, err := j.newTexts()
	if err != nil {
		return built{}, err
	}
	unused, sources := texts.takeOverlays(planned)
	var files []outFile
	var table []tableEntry
	for _, f := range planned {
		text, err := texts.of(f)
		if err != nil {
			return built{}, err
		}
		if err := inside(filepath.Join(j.root, outDir), f.name); err != nil {
			return built{}, err
		}
		files = append(files, outFile{rel: outDir + "/" + f.name, text: text})
		if len(f.paths) > 0 {
			table = append(table, tableEntry{f.name, f.paths})
		}
	}
	return built{files, table, append(unused, texts.unknown()...), sources}, texts.checkEdits()
}

// globsOf returns the globs of o and what to tell about them. An override's `paths` stand in place of
// playbook, the globs that o has in this project; else a code-layer file (code) takes the [code]
// globs after them, and then come the override's `add_paths`.
func (j job) globsOf(o output, playbook []string, code bool, use map[string]*codeUse) (paths, notes []string, err error) {
	ov := j.cfg.Overrides[o.name]
	var applies []string
	if code {
		applies = codeStacks(j.cfg, o)
	}
	for _, s := range applies {
		if use[s] == nil {
			use[s] = &codeUse{}
		}
		use[s].marked++
		if !ov.HasPaths {
			use[s].open++
		}
	}
	if ov.HasPaths {
		if len(applies) > 0 {
			notes = append(notes, fmt.Sprintf("note: [overrides.\"%s\"] paths replaces the globs; [code] %s is not added to it", o.name, strings.Join(applies, ", ")))
		}
		paths, more := j.expand(o.name, ov.Paths)
		if len(paths) == 0 && len(ov.Paths) > 0 { // without globs it would load everywhere
			return nil, nil, errf("[overrides.\"%s\"] paths: %s stands for no file of the project, so the rule file would have no globs. Add a glob, or remove the entry until the first such file exists", o.name, strings.Join(ov.Paths, ", "))
		}
		return paths, append(notes, more...), nil
	}
	paths = slices.Clone(playbook)
	for _, s := range applies {
		before := len(paths)
		paths = addNew(paths, j.cfg.Code[s])
		if len(paths) > before {
			use[s].reached++
		}
	}
	if ov.AddPaths == nil {
		return paths, nil, nil
	}
	added, notes := j.expand(o.name, ov.AddPaths)
	return addNew(paths, added), notes, nil
}

// addNew appends to paths those of more that it does not hold yet.
func addNew(paths, more []string) []string {
	for _, g := range more {
		if !slices.Contains(paths, g) {
			paths = append(paths, g)
		}
	}
	return paths
}

// expand returns globs, written in the override of name, with the files of a shorthand in its
// place, and what to tell about a shorthand that stands for no file.
func (j job) expand(name string, globs []string) (out, notes []string) {
	for _, g := range globs {
		if j.req == nil || !strings.HasPrefix(g, ":") {
			out = append(out, g)
			continue
		}
		files := j.req.Lists[g]
		if len(files) == 0 {
			notes = append(notes, fmt.Sprintf("note: %s: %q stands for no file of the project yet; only the globs apply", name, g))
		}
		out = append(out, files...)
	}
	return out, notes
}
