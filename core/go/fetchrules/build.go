package fetchrules

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// coreGlobs is, per core file, the union of the stack rows of the table in core/rules/README.md.
func coreGlobs(playbook string, stacks []string, otpApp *string) (map[string][]string, error) {
	table, _, err := coreGlobsRow(playbook, stacks, otpApp)
	return table, err
}

// coreNone is the table row of a project with no stack (`stacks = []`).
const coreNone = "None"

// coreGlobsRow is coreGlobs plus the set of core files the table has no glob for in the chosen
// row. With no stack the row is coreNone and a file whose cell has no glob is left out (skipped);
// with stacks, such a cell is an error as before.
func coreGlobsRow(playbook string, stacks []string, otpApp *string) (map[string][]string, map[string]bool, error) {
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
			return nil, nil, errf("core/rules/README.md has no core-only globs row (`%s`); set `core = false` in %s or add the row to the playbook", coreNone, ConfigName)
		}
		if row == nil {
			return nil, nil, errf("core/rules/README.md has no globs row for stack %s; set `core = false` in %s or add the row to the playbook", pyReprStr(stack), ConfigName)
		}
		for i, name := range files {
			if i+1 >= len(row) {
				break
			}
			globs := cellGlobs(row[i+1], otpApp)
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
	for _, line := range pycompat.SplitLines(strings.SplitN(section[1], "\n## ", 2)[0]) {
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(pyStrip(line), "|"), "|")
		for i := range cells {
			cells[i] = pyStrip(cells[i])
		}
		rows = append(rows, cells)
	}
	if len(rows) == 0 {
		return nil, nil, &uncaughtError{Name: "IndexError", Text: "list index out of range"}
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

// cellGlobs is the backticked globs of a table cell, my_app replaced by otpApp when it is set.
func cellGlobs(cell string, otpApp *string) []string {
	var globs []string
	for _, m := range globRe.FindAllStringSubmatch(cell, -1) {
		g := m[1]
		if otpApp != nil && *otpApp != "" {
			g = strings.ReplaceAll(g, "my_app", *otpApp)
		}
		globs = append(globs, g)
	}
	return globs
}

var globRe = regexp.MustCompile("`([^`]+)`")

// outFile is one generated file; tableEntry one glob-table row (insertion order is the file order).
type (
	outFile struct {
		rel, text string
		appScoped bool // a core file whose table globs name the placeholder app (my_app)
	}
	tableEntry struct {
		name  string
		paths []string
	}
	output struct {
		name, rel string
		corePaths []string // the globs table row of a core file; nil when it has none
	}
)

func readDirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, osCallFailed(dir, "", err)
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

// build returns the generated files and the glob-table rows in write order.
func build(root string, cfg *Config, playbook, sha string) ([]outFile, []tableEntry, error) {
	var outputs []output
	var appScoped map[string]bool
	if cfg.Core {
		var err error
		if outputs, appScoped, err = coreOutputs(cfg, playbook); err != nil {
			return nil, nil, err
		}
	}
	stackOuts, err := stackOutputs(cfg, playbook, sha)
	if err != nil {
		return nil, nil, err
	}
	outputs = append(outputs, stackOuts...)
	if err := checkOverridesMatch(cfg, outputs); err != nil {
		return nil, nil, err
	}
	return render(root, cfg, playbook, sha, outputs, appScoped)
}

// coreOutputs is the core rule files to write, with their globs, and the set of those whose raw
// globs name the placeholder app (my_app).
func coreOutputs(cfg *Config, playbook string) ([]output, map[string]bool, error) {
	globs, skipped, err := coreGlobsRow(playbook, cfg.Stacks, cfg.OTPApp)
	if err != nil {
		return nil, nil, err
	}
	raw, err := coreGlobs(playbook, cfg.Stacks, nil)
	if err != nil {
		return nil, nil, err
	}
	appScoped := map[string]bool{}
	for name, gs := range raw {
		for _, g := range gs {
			if strings.Contains(g, "my_app") {
				appScoped[name] = true
			}
		}
	}
	names, err := readDirNames(filepath.Join(playbook, "core/rules"))
	if err != nil {
		return nil, nil, err
	}
	var outputs []output
	for _, fname := range names {
		if !strings.HasPrefix(fname, "core-") || !strings.HasSuffix(fname, ".md") || skipped[fname] {
			continue
		}
		if hasSpace(fname) {
			return nil, nil, errf("core/rules/%s: whitespace in a file name cannot go in the generated header", fname)
		}
		name, _ := OutputName("core/rules/" + fname)
		outputs = append(outputs, output{name, "core/rules/" + fname, globs[fname]})
	}
	return outputs, appScoped, nil
}

// stackOutputs is the rule and module files of the listed stacks (not elixir: its files are
// [[elixir.files]], written by the mix task), in stack order, rules before modules.
func stackOutputs(cfg *Config, playbook, sha string) ([]output, error) {
	var outputs []output
	for _, stack := range cfg.Stacks {
		if stack == "elixir" {
			continue
		}
		for _, sub := range []string{"rules", "modules"} {
			names, err := stackFileNames(cfg, playbook, stack, sub)
			if err != nil {
				return nil, err
			}
			for _, name := range names {
				if name == "README" {
					continue
				}
				if hasSpace(name) {
					return nil, errf("stacks/%s/%s/%s.md: whitespace in a file name cannot go in the generated header", stack, sub, name)
				}
				rel := "stacks/" + stack + "/" + sub + "/" + name + ".md"
				if err := inside(playbook, rel); err != nil {
					return nil, err
				}
				if fi, err := os.Stat(filepath.Join(playbook, rel)); err != nil || !fi.Mode().IsRegular() {
					return nil, errf("%s does not exist at %s", rel, sha[:min(12, len(sha))])
				}
				out, _ := OutputName(rel)
				outputs = append(outputs, output{out, rel, nil})
			}
		}
	}
	return outputs, nil
}

// stackFileNames is the file names (without .md) of a stack's sub folder: the configured modules
// for "modules", the sorted .md files of the folder for "rules" (none when the folder is missing).
func stackFileNames(cfg *Config, playbook, stack, sub string) ([]string, error) {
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
func checkOverridesMatch(cfg *Config, outputs []output) error {
	for _, o := range outputs {
		ov := cfg.Overrides[o.name]
		if strings.HasPrefix(o.rel, "core/rules/") && o.corePaths == nil && !ov.HasPaths && !Truthy(ov.Skip) {
			return errf("%s has no column in the 'Globs per stack' table of core/rules/README.md; add the column to the playbook or set [overrides.\"%s\"] paths in %s", o.rel, o.name, ConfigName)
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
		return errf("[overrides] names no generated file: %s", strings.Join(unknown, ", "))
	}
	return nil
}

// render reads each output's source and returns the files to write (frontmatter, header, body)
// and the glob-table rows, skipping the outputs an override skips.
func render(root string, cfg *Config, playbook, sha string, outputs []output, appScoped map[string]bool) ([]outFile, []tableEntry, error) {
	var files []outFile
	var table []tableEntry
	for _, o := range outputs {
		ov := cfg.Overrides[o.name]
		if Truthy(ov.Skip) {
			continue
		}
		src, err := readText(filepath.Join(playbook, o.rel))
		if err != nil {
			return nil, nil, err
		}
		srcPaths, body, err := splitFrontmatter(src)
		if err != nil {
			return nil, nil, err
		}
		paths := srcPaths // the output frontmatter holds only `paths:`, written as JSON strings
		if o.corePaths != nil {
			paths = o.corePaths
		}
		if ov.HasPaths {
			paths = ov.Paths
		}
		text := frontmatter(paths) + header(sha, o.rel) + "\n\n" + body
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		if err := inside(filepath.Join(root, outDir), o.name); err != nil {
			return nil, nil, err
		}
		files = append(files, outFile{rel: outDir + "/" + o.name, text: text, appScoped: appScoped[o.name]})
		if len(paths) > 0 {
			table = append(table, tableEntry{o.name, paths})
		}
	}
	return files, table, nil
}
