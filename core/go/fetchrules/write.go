package fetchrules

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"math/big"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/internal/replace"
	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// Generated-header contract: core/process/rule-delivery.md, section 5. GENERATOR is a contract: it
// names the generator, not a path, and stays "core/scripts/fetch-rules".
const (
	generator = "core/scripts/fetch-rules"
	version   = 1
	outDir    = ".claude/rules"
)

// The generated header: the first HTML comment after the optional frontmatter. Python's \d also
// matches non-ASCII digits; the header grammar is ASCII (see the report).
var headerRe = regexp.MustCompile(`^<!-- GENERATED v(\d+) by ([^;\n]+);[^\n]*\n?`)

// frontmatterEnd returns the length of the leading frontmatter (the opening `---` line up to and
// including its first closing `---` line, which must end with a line break) and the text between;
// the block is found by mdscan.FrontMatter, the one front matter reader.
func frontmatterEnd(text string) (end int, inner string, ok bool) {
	_, body, ok := mdscan.FrontMatter(text)
	all := strings.Split(text, "\n")
	if !ok || body >= len(all) {
		return 0, "", false
	}
	start := len(all[0]) + 1
	for _, l := range all[:body] {
		end += len(l) + 1
	}
	return end, text[start : end-len(all[body-1])-1], true
}

// parseHeader returns the generator named by the header of text, or ok=false for a text without
// one. A version other than 1 is an Error.
func parseHeader(text string) (gen string, ok bool, err error) {
	rest := text
	if end, _, has := frontmatterEnd(text); has {
		rest = text[end:]
	}
	m := headerRe.FindStringSubmatch(rest)
	if m == nil {
		return "", false, nil
	}
	if v := strings.TrimLeft(m[1], "0"); v != "1" {
		if v == "" {
			v = "0"
		}
		return "", false, errf("unknown generated-header version v%s", v)
	}
	return m[2], true, nil
}

func header(sha, rel string) string {
	return fmt.Sprintf("<!-- GENERATED v%d by %s; do not edit. Edit the playbook, or override paths in %s. Sources, in order:\n  %s %s %s\n-->",
		version, generator, ConfigName, repoName, sha, rel)
}

// frontmatter is the output frontmatter: only `paths:`, each a JSON string.
func frontmatter(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("---\npaths:\n")
	for _, p := range paths {
		b.WriteString("  - " + jsonStr(p) + "\n")
	}
	b.WriteString("---\n")
	return b.String()
}

// splitFrontmatter returns the playbook file's `paths:` globs and its body without the
// frontmatter. Only the list items under the `paths:` key are globs; other keys are ignored.
func splitFrontmatter(text string) (paths []string, body string, err error) {
	end, inner, ok := frontmatterEnd(text)
	if !ok {
		return nil, text, nil
	}
	inPaths := false
	for _, line := range pycompat.SplitLines(inner) {
		stripped := pyStrip(line)
		if stripped == "" || strings.HasPrefix(strings.TrimLeftFunc(line, pycompat.IsPySpace), "#") {
			continue
		}
		if first, _ := utf8.DecodeRuneInString(line); !pycompat.IsPySpace(first) { // a top-level key
			value, isPaths := strings.CutPrefix(line, "paths:")
			inPaths = isPaths
			if isPaths && pyStrip(value) != "" && pyStrip(value) != "[]" {
				return nil, "", errf("frontmatter `paths:` must be a block list (or []) in the playbook rule")
			}
			continue
		}
		if item, isItem := strings.CutPrefix(strings.TrimLeftFunc(line, pycompat.IsPySpace), "-"); inPaths && isItem {
			paths = append(paths, unquote(pyStrip(item)))
		}
	}
	return paths, text[end:], nil
}

func unquote(value string) string {
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		var s string
		if err := json.Unmarshal([]byte(value), &s); err == nil {
			return s
		}
	}
	if len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'' {
		return value[1 : len(value)-1]
	}
	return value
}

// readText is open(path, encoding="utf-8").read(): universal newlines, a bad byte is an exception.
func readText(path string) (string, error) {
	data, err := fileio.Read(path, MaxReadBytes)
	if err != nil {
		return "", osFail(path, "", err)
	}
	if !utf8.Valid(data) {
		return "", &pyError{"UnicodeDecodeError", "'utf-8' codec can't decode " + (&pyDecodeError{data: data}).detail()}
	}
	return pycompat.UniversalNewlines(string(data)), nil
}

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
	skipped := map[string]bool{}
	text, err := readText(filepath.Join(playbook, "core/rules/README.md"))
	if err != nil {
		return nil, nil, err
	}
	section := strings.SplitN(text, "## Globs per stack", 2)
	if len(section) < 2 {
		return nil, nil, errf("core/rules/README.md has no 'Globs per stack' table")
	}
	var rows [][]string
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
		return nil, nil, &pyError{"IndexError", "list index out of range"}
	}
	head := rows[0]
	if len(rows) >= 2 {
		rows = rows[2:]
	} else {
		rows = nil
	}
	var files []string
	for _, c := range head[1:] {
		files = append(files, strings.Trim(c, "`"))
	}
	table := map[string][]string{}
	for _, stack := range stacks {
		var row []string
		for _, r := range rows {
			if strings.EqualFold(r[0], stack) {
				row = r
				break
			}
		}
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
			var globs []string
			for _, m := range globRe.FindAllStringSubmatch(row[i+1], -1) {
				g := m[1]
				if otpApp != nil && *otpApp != "" {
					g = strings.ReplaceAll(g, "my_app", *otpApp)
				}
				globs = append(globs, g)
			}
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
		return nil, osFail(dir, "", err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	sort.Strings(names)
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
	appScoped := map[string]bool{}
	if cfg.Core {
		globs, skipped, err := coreGlobsRow(playbook, cfg.Stacks, cfg.OtpApp)
		if err != nil {
			return nil, nil, err
		}
		raw, err := coreGlobs(playbook, cfg.Stacks, nil)
		if err != nil {
			return nil, nil, err
		}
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
		for _, fname := range names {
			if strings.HasPrefix(fname, "core-") && strings.HasSuffix(fname, ".md") {
				if skipped[fname] {
					continue
				}
				if hasSpace(fname) {
					return nil, nil, errf("core/rules/%s: whitespace in a file name cannot go in the generated header", fname)
				}
				name, _ := OutputName("core/rules/" + fname)
				outputs = append(outputs, output{name, "core/rules/" + fname, globs[fname]})
			}
		}
	}
	for _, stack := range cfg.Stacks {
		if stack == "elixir" { // its files are [[elixir.files]], written by the mix task
			continue
		}
		sdir := filepath.Join(playbook, "stacks", stack)
		for _, sub := range []string{"rules", "modules"} {
			var names []string
			if sub == "modules" {
				names = cfg.Modules[stack]
			} else if all, err := readDirNames(filepath.Join(sdir, sub)); err == nil {
				for _, f := range all {
					if strings.HasSuffix(f, ".md") {
						names = append(names, f[:len(f)-3])
					}
				}
				sort.Strings(names)
			} else if pycompat.IsDir(filepath.Join(sdir, sub)) {
				return nil, nil, err
			}
			for _, name := range names {
				if name == "README" {
					continue
				}
				if hasSpace(name) {
					return nil, nil, errf("stacks/%s/%s/%s.md: whitespace in a file name cannot go in the generated header", stack, sub, name)
				}
				rel := "stacks/" + stack + "/" + sub + "/" + name + ".md"
				if err := inside(playbook, rel); err != nil {
					return nil, nil, err
				}
				if fi, err := os.Stat(filepath.Join(playbook, rel)); err != nil || !fi.Mode().IsRegular() {
					return nil, nil, errf("%s does not exist at %s", rel, sha[:min(12, len(sha))])
				}
				out, _ := OutputName(rel)
				outputs = append(outputs, output{out, rel, nil})
			}
		}
	}

	for _, o := range outputs {
		ov := cfg.Overrides[o.name]
		if strings.HasPrefix(o.rel, "core/rules/") && o.corePaths == nil && !ov.HasPaths && !Truthy(ov.Skip) {
			return nil, nil, errf("%s has no column in the 'Globs per stack' table of core/rules/README.md; add the column to the playbook or set [overrides.\"%s\"] paths in %s", o.rel, o.name, ConfigName)
		}
	}

	var unknown []string
	for _, name := range cfg.OverrideNames {
		found := false
		for _, o := range outputs {
			if o.name == name {
				found = true
			}
		}
		if !found {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, nil, errf("[overrides] names no generated file: %s", strings.Join(unknown, ", "))
	}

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

// -- glob-table.json -------------------------------------------------------------

// jsonObject is a decoded JSON object that keeps its key order (a Python dict).
type jsonObject struct {
	keys []string
	vals map[string]any
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '[' {
			list := []any{}
			for dec.More() {
				v, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := dec.Token()
			return list, err
		}
		obj := &jsonObject{vals: map[string]any{}}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key := kt.(string)
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			if _, dup := obj.vals[key]; !dup {
				obj.keys = append(obj.keys, key)
			}
			obj.vals[key] = v
		}
		_, err := dec.Token()
		return obj, err
	}
	return tok, nil
}

// parseJSON is json.loads: one value, nothing after it but white space.
func parseJSON(data []byte) (any, bool) {
	if !utf8.Valid(data) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return v, true
}

func numberText(n json.Number) string {
	s := n.String()
	if !strings.ContainsAny(s, ".eE") {
		if i, ok := new(big.Int).SetString(s, 10); ok {
			return i.String()
		}
		return s
	}
	f, _ := strconv.ParseFloat(s, 64)
	switch {
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	return pyFloat(f)
}

// dumps is json.dumps(v, indent=2, ensure_ascii=False) of a decoded value.
func dumps(b *strings.Builder, v any, indent string) {
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(t))
	case string:
		b.WriteString(jsonStr(t))
	case json.Number:
		b.WriteString(numberText(t))
	case []string:
		list := make([]any, len(t))
		for i, s := range t {
			list[i] = s
		}
		dumps(b, list, indent)
	case []any:
		if len(t) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, x := range t {
			b.WriteString(indent + "  ")
			dumps(b, x, indent+"  ")
			if i < len(t)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent + "]")
	case *jsonObject:
		if len(t.keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, k := range t.keys {
			b.WriteString(indent + "  " + jsonStr(k) + ": ")
			dumps(b, t.vals[k], indent+"  ")
			if i < len(t.keys)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent + "}")
	}
}

// tableJSON is json.dumps(table, indent=2, ensure_ascii=False) + "\n": two-space indent, insertion
// order, the same bytes 0.4.0 wrote.
func tableJSON(entries []tableEntry, foreign *jsonObject) string {
	obj := &jsonObject{vals: map[string]any{}}
	for _, e := range entries {
		obj.keys = append(obj.keys, e.name)
		obj.vals[e.name] = e.paths
	}
	if foreign != nil {
		for _, k := range foreign.keys {
			obj.keys = append(obj.keys, k)
			obj.vals[k] = foreign.vals[k]
		}
	}
	var b strings.Builder
	dumps(&b, obj, "")
	return b.String() + "\n"
}

// jsonEqual is Python's == on two decoded JSON values (objects without regard to key order).
func jsonEqual(a, b any) bool {
	switch x := a.(type) {
	case *jsonObject:
		y, ok := b.(*jsonObject)
		if !ok || len(x.keys) != len(y.keys) {
			return false
		}
		for k, v := range x.vals {
			w, has := y.vals[k]
			if !has || !jsonEqual(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !jsonEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		if numberText(x) == numberText(y) {
			return true
		}
		fx, errX := strconv.ParseFloat(x.String(), 64)
		fy, errY := strconv.ParseFloat(y.String(), 64)
		return errX == nil && errY == nil && fx == fy
	}
	return a == b
}

// generatorOf is the generator named by the file's header; "" for a hand-written, unreadable or
// non-UTF-8 file.
func generatorOf(path string) (string, error) {
	if strings.ContainsRune(path, 0) {
		return "", &pyError{"ValueError", "embedded null byte"}
	}
	data, err := fileio.Read(path, MaxReadBytes) // over the cap or not a regular file: unreadable
	if err != nil || !utf8.Valid(data) {
		return "", nil
	}
	gen, _, err := parseHeader(pycompat.UniversalNewlines(string(data)))
	if err != nil {
		return "", errf("%s: %s; this script knows v%d", path, err, version)
	}
	return gen, nil
}

// olderGenerator reports whether the file at path starts with an older generator's unversioned
// header (mdscan.OlderGeneratorHeader); false when it cannot be read.
func olderGenerator(path string) bool {
	data, err := fileio.Head(path, MaxReadBytes)
	return err == nil && mdscan.OlderGeneratorHeader(pycompat.UniversalNewlines(strings.ToValidUTF8(string(data), "\ufffd")))
}

// lossyHeaderOf is the generator named by the header of a non-UTF-8 file, read from a lossy copy;
// "" when the file is readable and valid UTF-8, unreadable or has no header. An unknown version is
// an error, as in generatorOf.
func lossyHeaderOf(path string) (string, error) {
	data, err := fileio.Read(path, MaxReadBytes)
	if err != nil || utf8.Valid(data) {
		return "", nil
	}
	gen, _, err := parseHeader(pycompat.UniversalNewlines(strings.ToValidUTF8(string(data), "\ufffd")))
	if err != nil {
		return "", errf("%s: %s; this script knows v%d", path, err, version)
	}
	return gen, nil
}

// foreignEntries are the entries of the existing glob table for files another generator wrote, sorted.
func foreignEntries(root string, own map[string]bool) (*jsonObject, error) {
	data, err := fileio.Read(filepath.Join(root, outDir, "glob-table.json"), MaxReadBytes)
	if err != nil {
		return nil, nil
	}
	old, ok := parseJSON(data)
	if !ok {
		return nil, nil
	}
	obj, isObj := old.(*jsonObject)
	if !isObj {
		return nil, nil
	}
	keys := append([]string(nil), obj.keys...)
	sort.Strings(keys)
	out := &jsonObject{vals: map[string]any{}}
	for _, k := range keys {
		if own[k] {
			continue
		}
		if _, isList := obj.vals[k].([]any); !isList {
			continue
		}
		gen, err := generatorOf(pyJoin(filepath.Join(root, outDir), k))
		if err != nil {
			return nil, err
		}
		if gen != "" && gen != generator {
			out.keys = append(out.keys, k)
			out.vals[k] = obj.vals[k]
		}
	}
	return out, nil
}

// pyJoin is os.path.join(base, rel): an absolute rel replaces base.
func pyJoin(base, rel string) string {
	if isAbs(rel) {
		return rel
	}
	return filepath.Join(base, rel)
}

// plan is every file the run writes: the rule files and glob-table.json last.
func plan(root string, cfg *Config, mode *[2]string, stderr io.Writer) ([]outFile, error) {
	playbook, sha, err := locate(root, cfg, mode, stderr)
	if err != nil {
		return nil, err
	}
	files, table, err := build(root, cfg, playbook, sha)
	if err != nil {
		return nil, err
	}
	own := map[string]bool{}
	for _, f := range files {
		own[filepath.Base(f.rel)] = true
	}
	foreign, err := foreignEntries(root, own)
	if err != nil {
		return nil, err
	}
	return append(files, outFile{rel: outDir + "/glob-table.json", text: tableJSON(table, foreign)}), nil
}

// extras are the own generated files the configuration no longer produces. Every .md file is
// inspected, so a header of an unknown version anywhere in the folder fails the run.
func extras(root string, files []outFile) ([]string, error) {
	d := filepath.Join(root, outDir)
	if !pycompat.IsDir(d) {
		return nil, nil
	}
	names, err := readDirNames(d)
	if err != nil {
		return nil, err
	}
	planned := map[string]bool{}
	for _, f := range files {
		planned[f.rel] = true
	}
	var stale []string
	for _, n := range names {
		if !strings.HasSuffix(n, ".md") {
			continue
		}
		gen, err := generatorOf(filepath.Join(d, n))
		if err != nil {
			return nil, err
		}
		if gen == generator && !planned[outDir+"/"+n] {
			stale = append(stale, outDir+"/"+n)
		}
	}
	return stale, nil
}

func same(rel, found, expected string) bool {
	if found == expected {
		return true
	}
	if strings.HasSuffix(rel, "glob-table.json") { // two generators write it in different key orders
		a, okA := parseJSON([]byte(found))
		b, okB := parseJSON([]byte(expected))
		return okA && okB && jsonEqual(a, b)
	}
	return false
}

// check compares the files with the disk: 0 up to date, 1 drift.
func check(root string, files []outFile, stale []string, regenerate string, stdout io.Writer) (int, error) {
	sorted := append([]outFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].rel < sorted[j].rel })
	var problems []string
	for _, f := range sorted {
		path := filepath.Join(root, f.rel)
		data, err := fileio.Read(path, MaxReadBytes)
		var big *fileio.TooLargeError
		switch {
		case errors.Is(err, fs.ErrNotExist):
			problems = append(problems, "rules: "+f.rel+" is missing")
			continue
		case errors.As(err, &big) || errors.Is(err, fileio.ErrNotRegular):
			problems = append(problems, "rules: "+f.rel+" is changed") // never what fetch-rules writes
			continue
		case err != nil:
			return 0, osFail(path, "", err)
		case !utf8.Valid(data):
			problems = append(problems, "rules: "+f.rel+" is changed")
			continue
		}
		if !same(f.rel, pycompat.UniversalNewlines(string(data)), f.text) {
			problems = append(problems, "rules: "+f.rel+" is changed")
		}
	}
	for _, rel := range stale {
		problems = append(problems, "rules: "+rel+" is extra")
	}
	if len(problems) > 0 {
		fmt.Fprintf(stdout, "%s\nRun `%s` to regenerate.\n", strings.Join(problems, "\n"), regenerate)
		return 1, nil
	}
	fmt.Fprintln(stdout, "rules: generated files are up to date")
	return 0, nil
}

// writeFile writes through a temp file in the same folder, so a link at path is replaced, never
// followed. The temp file is created with 0666 and the umask applies, like any written file.
func writeFile(path, text string) error {
	d := filepath.Dir(path)
	if err := os.MkdirAll(d, 0o777); err != nil {
		return osFail(d, "", err)
	}
	var f *os.File
	var tmp string
	for {
		tmp = filepath.Join(d, ".fetch-rules-"+strconv.FormatUint(rand.Uint64(), 36)+".tmp")
		var err error
		f, err = os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return osFail(tmp, "", err)
		}
	}
	_, err := f.WriteString(text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = replace.File(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return osFail(path, "", err)
	}
	return nil
}

// IsUmbrella reads the mix.exs at the given path and reports whether it holds apps_path: as code;
// the read, its cap and the decode are the reader's. The binary sets it to the Elixir stack's one
// mix.exs reader (core/go/cmd/buenzli wires stacks/elixir/hooks/mixscan.UmbrellaFile), so the core
// imports no stack; unset, a run that needs it is an internal error, never a silent skip.
var IsUmbrella func(mixExs string) (bool, error)

// warnUmbrella: in an Elixir umbrella the core globs name lib/ of one app, so each delivered core
// file needs `paths` (a core file whose globs name no app, such as the spec rules on docs/, does not).
func warnUmbrella(root string, cfg *Config, files []outFile, stderr io.Writer) error {
	if cfg.Elixir == nil || !cfg.Core {
		return nil
	}
	if IsUmbrella == nil {
		return errf("internal error: umbrella reader not wired (fetchrules.IsUmbrella is nil)")
	}
	umbrella, err := IsUmbrella(filepath.Join(root, "mix.exs"))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stderr, "fetch-rules: warning: %v; the umbrella check is skipped\n", err)
		}
		return nil
	}
	if !umbrella {
		return nil
	}
	var missing []string
	for _, f := range files {
		n := filepath.Base(f.rel)
		if strings.HasPrefix(n, "core-") && f.appScoped && !cfg.Overrides[n].HasPaths {
			missing = append(missing, n)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		fmt.Fprintf(stderr, "fetch-rules: warning: mix.exs has apps_path (an umbrella) and %s sets no [overrides.\"<file>\"] paths for %s; their globs name lib/ and test/ of one app (core/rules/README.md, Elixir umbrellas)\n",
			ConfigName, strings.Join(missing, ", "))
	}
	return nil
}

// generate is the rest of a plain or Elixir-mode run after the option checks: plan, refuse, then
// compare (--check) or write and prune. Returns the exit code.
func generate(root string, cfg *Config, opts options, stdout, stderr io.Writer) (int, error) {
	var mode *[2]string
	if opts.checkout != "" {
		mode = &[2]string{opts.checkout, strings.ToLower(opts.sha)}
	}
	files, err := plan(root, cfg, mode, stderr)
	if err != nil {
		return 0, err
	}
	for _, f := range files { // a file another generator wrote is never overwritten, nor compared
		if !strings.HasSuffix(f.rel, ".md") {
			continue
		}
		gen, err := generatorOf(filepath.Join(root, f.rel))
		if err != nil {
			return 0, err
		}
		if gen != "" && gen != generator {
			return 0, errf("%s was generated by %s; this script will not overwrite or check it (remove it or skip it)", f.rel, gen)
		}
		if gen == "" { // no header: hand-written, unless a non-UTF-8 file whose header reads from a lossy copy
			if fi, err := os.Lstat(filepath.Join(root, f.rel)); err == nil && fi.Mode().IsRegular() {
				lossy, err := lossyHeaderOf(filepath.Join(root, f.rel))
				if err != nil {
					return 0, err
				}
				switch {
				case lossy == generator: // its own file with a damaged body: drift, regenerated
				case lossy != "":
					return 0, errf("%s was generated by %s; this script will not overwrite or check it (remove it or skip it)", f.rel, lossy)
				case olderGenerator(filepath.Join(root, f.rel)):
					return 0, errf("%s carries the header of an older generator without a version (<!-- GENERATED by ...): it is that generator's output, not a hand copy. Remove that generator (its task, config and hook), delete the files it wrote, then run fetch-rules again", f.rel)
				default:
					return 0, errf("%s has no GENERATED header (a hand-written file); fetch-rules will not overwrite or check it: rename it, or run the rules-migrate skill", f.rel)
				}
			}
		}
	}
	stale, err := extras(root, files)
	if err != nil {
		return 0, err
	}
	if err := warnUmbrella(root, cfg, files, stderr); err != nil {
		return 0, err
	}
	for _, f := range files { // refuse before the first write, and under --check too (no write may fail later)
		if err := inside(root, f.rel); err != nil {
			return 0, err
		}
		if fi, err := os.Lstat(filepath.Join(root, f.rel)); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return 0, errf("%s is a symlink; remove it (the script never writes through or checks one)", f.rel)
		}
	}
	if opts.check {
		regenerate := generator
		if mode != nil {
			regenerate = "mix buenzli.rules_sync"
		}
		return check(root, files, stale, regenerate, stdout)
	}
	for _, f := range files {
		if err := writeFile(filepath.Join(root, f.rel), f.text); err != nil {
			return 0, err
		}
	}
	for _, rel := range stale {
		if err := os.Remove(filepath.Join(root, rel)); err != nil {
			return 0, osFail(filepath.Join(root, rel), "", err)
		}
		fmt.Fprintf(stderr, "fetch-rules: deleted %s (generated by this script, no longer configured)\n", rel)
	}
	fmt.Fprintf(stdout, "rules: wrote %d files\n", len(files))
	return 0, nil
}
