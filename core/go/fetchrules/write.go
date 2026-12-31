package fetchrules

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/internal/replace"
	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// Generated-header contract: core/process/rule-delivery.md, section 5. GENERATOR is a contract: it
// names the generator, not a path, and stays "core/scripts/fetch-rules".
const (
	generator     = "core/scripts/fetch-rules"
	headerVersion = 1
	outDir        = ".claude/rules"
)

// The generated header: the first HTML comment after the optional frontmatter. The header
// grammar is ASCII digits only.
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
		headerVersion, generator, projconfig.Name, repoName, sha, rel)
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
// frontmatter. Only the list items under the `paths:` key are globs; code is true for a top-level
// `code: true` (a code-layer file, which takes the `[code]` globs); other keys are ignored.
func splitFrontmatter(text string) (paths []string, code bool, body string, err error) {
	end, inner, ok := frontmatterEnd(text)
	if !ok {
		return nil, false, text, nil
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
			if v, isCode := strings.CutPrefix(line, "code:"); isCode {
				code = pyStrip(v) == "true"
			}
			if isPaths && pyStrip(value) != "" && pyStrip(value) != "[]" {
				return nil, false, "", errf("frontmatter `paths:` must be a block list (or []) in the playbook rule")
			}
			continue
		}
		if item, isItem := strings.CutPrefix(strings.TrimLeftFunc(line, pycompat.IsPySpace), "-"); inPaths && isItem {
			paths = append(paths, unquote(pyStrip(item)))
		}
	}
	return paths, code, text[end:], nil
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

// readText reads a file as UTF-8 with universal newlines; a bad byte is an error.
func readText(path string) (string, error) {
	data, err := fileio.Read(path, MaxReadBytes)
	if err != nil {
		return "", osCallFailed(path, "", err)
	}
	if !utf8.Valid(data) {
		return "", &pycompat.DecodeError{Data: data}
	}
	return pycompat.UniversalNewlines(string(data)), nil
}

// generatorOf is the generator named by the file's header; "" for a hand-written, unreadable or
// non-UTF-8 file.
func generatorOf(path string) (string, error) {
	if strings.ContainsRune(path, 0) {
		return "", &uncaughtError{Name: "ValueError", Text: "embedded null byte"}
	}
	data, err := fileio.Read(path, MaxReadBytes) // over the cap or not a regular file: unreadable
	if err != nil || !utf8.Valid(data) {
		return "", nil
	}
	gen, _, err := parseHeader(pycompat.UniversalNewlines(string(data)))
	if err != nil {
		return "", errf("%s: %s; this script knows v%d", path, err, headerVersion)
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
		return "", errf("%s: %s; this script knows v%d", path, err, headerVersion)
	}
	return gen, nil
}

// pyJoin joins base and rel: an absolute rel replaces base.
func pyJoin(base, rel string) string {
	if fileio.IsRooted(rel) {
		return rel
	}
	return filepath.Join(base, rel)
}

// plan is every file the run writes: the rule files and glob-table.json last.
func plan(ctx context.Context, r WriteRequest, cfg *projconfig.Config, mode *[2]string, stderr io.Writer) ([]outFile, error) {
	root := r.Root
	playbook, sha, err := locate(ctx, r.RepoBase, cfg, mode, stderr)
	if err != nil {
		return nil, err
	}
	files, table, notes, err := build(root, cfg, playbook, sha)
	if err != nil {
		return nil, err
	}
	for _, n := range notes {
		fmt.Fprintln(stderr, n)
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
	if !fileio.IsDir(d) {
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

// difference is one file that is not what the configuration produces: missing, changed or extra.
type difference struct{ rel, what string }

// differences compares the files with the disk, sorted by path, the stale files last.
func differences(root string, files []outFile, stale []string) ([]difference, error) {
	sorted := append([]outFile(nil), files...)
	slices.SortStableFunc(sorted, func(a, b outFile) int { return cmp.Compare(a.rel, b.rel) })
	var found []difference
	for _, f := range sorted {
		path := filepath.Join(root, f.rel)
		data, err := fileio.Read(path, MaxReadBytes)
		var big *fileio.TooLargeError
		switch {
		case fileio.IsNotExist(err, path):
			found = append(found, difference{f.rel, "missing"})
			continue
		case errors.As(err, &big) || errors.Is(err, fileio.ErrNotRegular):
			found = append(found, difference{f.rel, "changed"}) // never what fetch-rules writes
			continue
		case err != nil:
			return nil, osCallFailed(path, "", err)
		case !utf8.Valid(data):
			found = append(found, difference{f.rel, "changed"})
			continue
		}
		if !same(f.rel, pycompat.UniversalNewlines(string(data)), f.text) {
			found = append(found, difference{f.rel, "changed"})
		}
	}
	for _, rel := range stale {
		found = append(found, difference{rel, "extra"})
	}
	return found, nil
}

// check compares the files with the disk: 0 up to date, 1 drift.
func check(root string, files []outFile, stale []string, regenerate string, stdout io.Writer) (int, error) {
	found, err := differences(root, files, stale)
	if err != nil {
		return 0, err
	}
	if len(found) > 0 {
		problems := make([]string, len(found))
		for i, d := range found {
			problems[i] = "rules: " + d.rel + " is " + d.what
		}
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
		return osCallFailed(d, "", err)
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
			return osCallFailed(tmp, "", err)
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
		_ = os.Remove(tmp) // best-effort removal of our own temp file; the write error is the one returned
		return osCallFailed(path, "", err)
	}
	return nil
}

// UmbrellaReader reads the mix.exs at the given path and reports whether it holds apps_path: as
// code; the read, its cap and the decode are the reader's.
type UmbrellaReader func(mixExs string) (bool, error)

// warnUmbrella: in an Elixir umbrella the core globs name lib/ of one app, so each delivered core
// file needs `paths` (a core file whose globs name no app, such as the spec rules on docs/, does not).
// umbrellaReader is Options.UmbrellaReader: nil, a run that needs it is an internal error, never a
// silent skip.
func warnUmbrella(umbrellaReader UmbrellaReader, root string, cfg *projconfig.Config, files []outFile, stderr io.Writer) error {
	if cfg.Elixir == nil || !cfg.Core {
		return nil
	}
	if umbrellaReader == nil {
		return errf("internal error: umbrella reader not wired (fetchrules.Options.UmbrellaReader is nil)")
	}
	mixExs := filepath.Join(root, "mix.exs")
	umbrella, err := umbrellaReader(mixExs)
	if err != nil {
		if !fileio.IsNotExist(err, mixExs) {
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
	slices.Sort(missing)
	if len(missing) > 0 {
		fmt.Fprintf(stderr, "fetch-rules: warning: mix.exs has apps_path (an umbrella) and %s sets no [overrides.\"<file>\"] paths for %s; their globs name lib/ and test/ of one app (https://github.com/Che4ter/agent-buenzli/blob/main/core/rules/README.md#elixir-umbrellas)\n",
			projconfig.Name, strings.Join(missing, ", "))
	}
	return nil
}

// prepare plans the files and the stale ones, and refuses, before the first write, everything that
// must not be written or compared.
func (o Options) prepare(ctx context.Context, r WriteRequest, cfg *projconfig.Config, mode *[2]string, stderr io.Writer) ([]outFile, []string, error) {
	root := r.Root
	files, err := plan(ctx, r, cfg, mode, stderr)
	if err != nil {
		return nil, nil, err
	}
	var handWritten []string
	for _, f := range files { // a file another generator wrote is never overwritten, nor compared
		if !strings.HasSuffix(f.rel, ".md") {
			continue
		}
		gen, err := generatorOf(filepath.Join(root, f.rel))
		if err != nil {
			return nil, nil, err
		}
		if gen != "" && gen != generator {
			return nil, nil, errf("%s was generated by %s; this script will not overwrite or check it (remove it or skip it)", f.rel, gen)
		}
		if gen == "" { // no header: hand-written, unless a non-UTF-8 file whose header reads from a lossy copy
			if fi, err := os.Lstat(filepath.Join(root, f.rel)); err == nil && fi.Mode().IsRegular() {
				lossy, err := lossyHeaderOf(filepath.Join(root, f.rel))
				if err != nil {
					return nil, nil, err
				}
				switch {
				case lossy == generator: // its own file with a damaged body: drift, regenerated
				case lossy != "":
					return nil, nil, errf("%s was generated by %s; this script will not overwrite or check it (remove it or skip it)", f.rel, lossy)
				case olderGenerator(filepath.Join(root, f.rel)):
					return nil, nil, errf("%s carries the header of an older generator without a version (<!-- GENERATED by ...): it is that generator's output, not a hand copy. Remove that generator (its task, config and hook), delete the files it wrote, then run fetch-rules again", f.rel)
				default:
					handWritten = append(handWritten, f.rel)
				}
			}
		}
	}
	if len(handWritten) > 0 {
		more := ""
		if len(handWritten) > 1 {
			more = " (the same holds for " + strings.Join(handWritten[1:], ", ") + ")"
		}
		return nil, nil, errf("%s has no GENERATED header (a hand-written file); fetch-rules will not overwrite or check it: run the rules-migrate skill if it holds rule ids of the playbook (a new name does not change them), else rename it%s", handWritten[0], more)
	}
	stale, err := extras(root, files)
	if err != nil {
		return nil, nil, err
	}
	if err := warnUmbrella(o.UmbrellaReader, root, cfg, files, stderr); err != nil {
		return nil, nil, err
	}
	warnDeadGlobs(ctx, root, cfg, stderr)
	for _, f := range files { // refuse before the first write, and under --check too (no write may fail later)
		if err := inside(root, f.rel); err != nil {
			return nil, nil, err
		}
		if fi, err := os.Lstat(filepath.Join(root, f.rel)); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return nil, nil, errf("%s is a symlink; remove it (the script never writes through or checks one)", f.rel)
		}
	}
	return files, stale, nil
}

// writeAll writes the planned files and removes the stale ones.
func writeAll(root string, files []outFile, stale []string, stderr io.Writer) error {
	for _, f := range files {
		if err := writeFile(filepath.Join(root, f.rel), f.text); err != nil {
			return err
		}
	}
	for _, rel := range stale {
		if err := os.Remove(filepath.Join(root, rel)); err != nil {
			return osCallFailed(filepath.Join(root, rel), "", err)
		}
		fmt.Fprintf(stderr, "fetch-rules: deleted %s (generated by this script, no longer configured)\n", rel)
	}
	return nil
}

func relsOf(files []outFile) []string {
	rels := make([]string, len(files))
	for i, f := range files {
		rels[i] = f.rel
	}
	return rels
}

// generate is the rest of a plain or Elixir-mode run after the option checks: prepare, then
// compare (--check) or write and prune. Returns the exit code.
func (o Options) generate(ctx context.Context, root string, cfg *projconfig.Config, opts options, stdout, stderr io.Writer) (int, error) {
	var mode *[2]string
	if opts.checkout != "" {
		mode = &[2]string{opts.checkout, strings.ToLower(opts.sha)}
	}
	files, stale, err := o.prepare(ctx, WriteRequest{Root: root, RepoBase: root}, cfg, mode, stderr)
	if err != nil {
		return 0, err
	}
	if opts.check {
		regenerate := "buenzli fetch-rules"
		if mode != nil {
			regenerate = "mix buenzli.rules_sync"
		}
		return check(root, files, stale, regenerate, stdout)
	}
	if err := writeAll(root, files, stale, stderr); err != nil {
		return 0, err
	}
	fmt.Fprintf(stdout, "rules: wrote %d files\n", len(files))
	warnIgnored(ctx, root, relsOf(files), stderr)
	return 0, nil
}

// warnIgnored tells on stderr when git ignores some of the written files (rels, relative to root);
// outside Git or on any git failure it says nothing. The written files are not touched.
func warnIgnored(ctx context.Context, root string, rels []string, stderr io.Writer) {
	ignored := IgnoredPaths(ctx, root, rels)
	if len(ignored) == 0 {
		return
	}
	fmt.Fprintf(stderr, "fetch-rules: warning: git ignores %d generated file(s) (%s); colleagues will not get them: %s\n", len(ignored), ignored[0], UnignoreAdvice)
}
