package setup

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/ruleids"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// unknownHeader stands for a header version that does not fit an int; it is in no known list.
const unknownHeader = -1

// headerLine is the generator line at byte 0 of a rule file or right after its frontmatter
// (core/process/rule-delivery.md section 5, read by mdscan.GeneratedHeader); "" when the file has none.
func headerLine(text string) string {
	line, _ := mdscan.GeneratedHeader(text)
	return line
}

// HasGeneratedHeader reports whether text (the start of a rule file, at least its first
// HeaderBytes) carries a generated header at byte 0 or right after its frontmatter, any version.
func HasGeneratedHeader(text string) bool { return headerLine(text) != "" }

// generatedFile is a rule file with a generated header.
type generatedFile struct {
	name    string // below .claude/rules
	version int    // of the header
}

// generatedFiles lists the rule files with a generated header under root/.claude/rules (at most
// MaxFiles files, the first HeaderBytes of each); an unreadable file is logged and skipped.
func generatedFiles(p Probe, root string) []generatedFile {
	dir := filepath.Join(root, filepath.FromSlash(rulesDir))
	files, err := fileio.List(dir, ".md")
	if err != nil && !fileio.IsNotExist(err, dir) {
		skipFile(p, dir, err)
	}
	if len(files) > MaxFiles {
		skipFile(p, filepath.Join(root, rulesDir), fmt.Errorf("more than %d rule files, the rest is not read", MaxFiles))
		files = files[:MaxFiles]
	}
	var found []generatedFile
	for _, path := range files {
		data, err := fileio.Head(path, HeaderBytes)
		if err != nil {
			skipFile(p, path, err)
			continue
		}
		if line, version := mdscan.GeneratedHeader(string(data)); line != "" {
			n, err := strconv.Atoi(version)
			if err != nil {
				n = unknownHeader // a version too large for an int is no version this plugin reads
			}
			found = append(found, generatedFile{filepath.Base(path), n})
		}
	}
	return found
}

// detectRuleHeader: a generated rule file whose header version this plugin does not read, in any
// root; a root whose finding is declined does not hide the next root's.
func detectRuleHeader(_ context.Context, p Probe) (Result, error) {
	roots := projectRoots(p)
	var found []Result
	for _, root := range roots {
		for _, f := range generatedFiles(p, root) {
			if !versions.ReadsHeader(f.version) {
				found = append(found, Result{Missing: true, Root: root})
				break
			}
		}
	}
	if res, ok := firstUndeclined(p, found); ok {
		return res, nil
	}
	if len(roots) == 0 {
		return Result{}, nil
	}
	return Result{Root: roots[0]}, nil
}

// handCopyShown is how many file names the hand_copy message lists before "and N more".
const handCopyShown = 5

// detectHandCopy: a rule file under .claude/rules without a generated header holds a playbook rule
// line (`- **ID** ...` with a registered prefix), in any root; a root whose finding is declined does
// not hide the next root's. The var files names the hand copies. A managed root (managedRoot) is
// not offered: it has answered, and what is left there header-less is deliberate.
func detectHandCopy(_ context.Context, p Probe) (Result, error) {
	roots := projectRoots(p)
	var found []Result
	for _, root := range roots {
		if managedRoot(p, root) {
			continue
		}
		if names := handCopies(p, root); len(names) > 0 {
			found = append(found, Result{Missing: true, Root: root, Vars: map[string]string{"files": fileList(names)}})
		}
	}
	if res, ok := firstUndeclined(p, found); ok {
		return res, nil
	}
	if len(roots) == 0 {
		return Result{}, nil
	}
	return Result{Root: roots[0]}, nil
}

// managedRoot reports whether root has a buenzli.toml and at least one rule file under
// .claude/rules with a generated header (any version): the state the rules-migrate skill leaves.
func managedRoot(p Probe, root string) bool {
	if info, err := os.Lstat(filepath.Join(root, configName)); err != nil || !info.Mode().IsRegular() {
		return false
	}
	return len(generatedFiles(p, root)) > 0
}

// HandCopy is one hand-copied rule file found by HandCopies: its path and its bytes, or the error
// that kept it from being read (Data nil).
type HandCopy struct {
	Path string
	Data []byte
	Err  error
}

// HandCopyScan is what HandCopies found under one root: the hand copies in name order, the error
// of a rules folder that could not be listed (a missing folder is none), and whether more than
// MaxFiles .md files were there (the rest is not looked at).
type HandCopyScan struct {
	Files     []HandCopy
	DirErr    error
	Truncated bool
}

// HandCopies finds the hand-copied rule files under root/.claude/rules and its subfolders (Claude
// Code reads that folder recursively), the one selection rule of the core.hand_copy item, the
// Elixir items' hand-copy silence and `buenzli rules compare`: at most MaxFiles .md files are
// looked at (in path order; Truncated tells), a symlink or other non-regular entry (a linked
// subfolder too) is not read or walked, a subfolder that cannot be listed is reported like an
// unreadable file,
// a file whose first HeaderBytes hold a generated header (any version, or an older generator's
// unversioned one: mdscan.OlderGeneratorHeader) is not a hand copy, and the
// rest is read up to MaxFileBytes; a file holding a rule line with a registered prefix
// (ruleids.Parse, any encoding) is a hand copy. A file that cannot be read (over the cap, a
// permission error) is listed with its Err unless its first HeaderBytes hold a generated header
// (then it is no hand copy and not listed). A .claude/rules folder that is itself a symlink is
// followed, as generatedHeaders and the other rule-folder readers do; only the entries in it are
// checked for links.
func HandCopies(root string) HandCopyScan { return scanHandCopies(root, fileio.Read) }

// scanHandCopies is HandCopies reading each candidate file through read (fileio.Read's contract: a
// regular file up to limit bytes, more is an error naming the cap).
func scanHandCopies(root string, read func(path string, limit int64) ([]byte, error)) HandCopyScan {
	var scan HandCopyScan
	dir := filepath.Join(root, filepath.FromSlash(rulesDir))
	files, subErrs, err := ruleTree(dir)
	if err != nil && !fileio.IsNotExist(err, dir) {
		scan.DirErr = err
	}
	scan.Files = subErrs // listed before the files; callers sort by name where order shows
	if len(files) > MaxFiles {
		scan.Truncated = true
		files = files[:MaxFiles]
	}
	for _, path := range files {
		info, err := os.Lstat(path)
		if err != nil {
			scan.Files = append(scan.Files, HandCopy{Path: path, Err: err})
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		data, err := read(path, MaxFileBytes)
		if err != nil {
			if head, herr := fileio.Head(path, HeaderBytes); herr == nil && (headerLine(string(head)) != "" || mdscan.OlderGeneratorHeader(string(head))) {
				continue
			}
			scan.Files = append(scan.Files, HandCopy{Path: path, Err: err})
			continue
		}
		if head := string(data[:min(len(data), HeaderBytes)]); headerLine(head) != "" || mdscan.OlderGeneratorHeader(head) {
			continue // a generator's output, of any version or an older unversioned one: no hand copy
		}
		if slices.ContainsFunc(ruleids.Parse(string(data)), func(l ruleids.Line) bool { return ruleids.Registered(l.Prefix) }) {
			scan.Files = append(scan.Files, HandCopy{Path: path, Data: data})
		}
	}
	return scan
}

// ruleTree lists the .md files under dir and its subfolders, sorted by path. dir itself may be a
// link (followed, like the other rule-folder readers); links inside it are listed when their name
// ends in .md (HandCopies does not read them) and never walked. A subfolder that cannot be listed
// is returned as a HandCopy with its Err.
func ruleTree(dir string) ([]string, []HandCopy, error) {
	var files []string
	var errs []HandCopy
	var walk func(string, bool) error
	walk = func(folder string, top bool) error {
		entries, err := os.ReadDir(folder)
		if err != nil {
			if top {
				return err
			}
			errs = append(errs, HandCopy{Path: folder, Err: err})
			return nil
		}
		for _, e := range entries {
			path := filepath.Join(folder, e.Name())
			switch {
			// Only a plain folder is walked: a symlink is ModeSymlink, and a Windows junction
			// may report ModeDir together with ModeIrregular, which IsDir would accept.
			case e.Type() == fs.ModeDir:
				if err := walk(path, false); err != nil {
					return err
				}
			case strings.HasSuffix(e.Name(), ".md"):
				files = append(files, path)
			}
		}
		return nil
	}
	err := walk(dir, true)
	slices.Sort(files)
	return files, errs, err
}

// RulePath is the path of a file under root/.claude/rules as HandCopies' callers name it: relative
// to that folder, with forward slashes (playbook/ecto.md).
func RulePath(root, path string) string {
	rel, err := filepath.Rel(filepath.Join(root, filepath.FromSlash(rulesDir)), path)
	if err != nil {
		return filepath.Base(path)
	}
	return filepath.ToSlash(rel)
}

// handCopies are the names of the readable hand copies under root (HandCopies), sorted; a folder
// error, the cap and every unreadable file are logged and skipped.
func handCopies(p Probe, root string) []string {
	scan := HandCopies(root)
	dir := filepath.Join(root, filepath.FromSlash(rulesDir))
	if scan.DirErr != nil {
		skipFile(p, dir, scan.DirErr)
	}
	if scan.Truncated {
		skipFile(p, dir, fmt.Errorf("more than %d rule files, the rest is not read", MaxFiles))
	}
	var names []string
	for _, f := range scan.Files {
		if f.Err != nil {
			skipFile(p, f.Path, f.Err)
			continue
		}
		names = append(names, RulePath(root, f.Path))
	}
	return names
}

// fileList joins names with ", ", at most handCopyShown of them, then " and N more"; braces stay
// literal in the rendered text.
func fileList(names []string) string {
	shown := names[:min(len(names), handCopyShown)]
	text := strings.Join(shown, ", ")
	if rest := len(names) - len(shown); rest > 0 {
		text += fmt.Sprintf(" and %d more", rest)
	}
	return Literal(text)
}

// updateCommand is how the harness updates the plugin: the builder derives the text (options update_claude, update_codex) from the fixes of core.rule_header.
func updateCommand(p Probe) (string, error) {
	text := p.Options.String("update_"+string(p.Harness), "")
	if text == "" {
		return "", fmt.Errorf("core.rules_ref has no update_%s option", p.Harness)
	}
	return text, nil
}

// refAt is an item's answer for the `ref` of the buenzli.toml at one root, and whether all it waits
// for is the merge of a refresh branch.
type refAt func(ctx context.Context, p Probe, root string) (res Result, waits bool, err error)

// detectRulesRef: the ref of buenzli.toml is a version tag outside the supported range. Where
// `buenzli refresh` can move it, that is the fix.
func detectRulesRef(ctx context.Context, p Probe) (Result, error) {
	return detectRef(ctx, p, rulesRefAt)
}

// detectRulesRefresh: the ref of buenzli.toml is inside the supported range and `buenzli refresh`
// is offered for it (Probe.Refresh).
func detectRulesRefresh(ctx context.Context, p Probe) (Result, error) {
	return detectRef(ctx, p, rulesRefreshAt)
}

// detectRef is the first finding of at that is not declined, over the project's roots. A root that
// needs something comes before one whose refresh branch waits.
func detectRef(ctx context.Context, p Probe, at refAt) (Result, error) {
	var firstErr error
	var found, waiting []Result
	for _, root := range projectRoots(p) {
		res, waits, err := at(ctx, p, root)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		switch {
		case waits:
			waiting = append(waiting, res)
		case res.Missing:
			found = append(found, res)
		}
	}
	if res, ok := firstUndeclined(p, append(found, waiting...)); ok {
		return res, nil
	}
	return Result{}, firstErr
}

// readRef is the config at root and where its `ref` lies against the supported range; ok is false
// without a `ref` and for one that is not a version (a sha, a branch): unknown, so silent.
func readRef(p Probe, root string) (cfg configState, check versions.Verdict, ok bool, err error) {
	cfg, err = readConfig(p, root)
	if err != nil || !cfg.ok || cfg.Ref == "" {
		return cfg, 0, false, err
	}
	v, err := versions.Parse(cfg.Ref)
	if err != nil {
		return cfg, 0, false, nil
	}
	return cfg, versions.Check(v), true, nil
}

// rulesRefreshAt is the refAt of core.rules_refresh.
func rulesRefreshAt(ctx context.Context, p Probe, root string) (Result, bool, error) {
	cfg, check, ok, err := readRef(p, root)
	if err != nil || !ok || check != versions.InRange {
		return Result{}, false, err
	}
	refresh, ok := p.Refresh(ctx, root, cfg.Ref)
	if !ok {
		return Result{Root: root}, false, nil
	}
	return Result{Missing: true, Root: root, DeclineFor: refresh.Minor, Vars: map[string]string{
		"problem": fmt.Sprintf("buenzli.toml pins %s; this plugin is %s.", cfg.Ref, refresh.To),
		"fix":     refresh.Fix,
	}}, refresh.Waiting, nil
}

// rulesRefAt is the refAt of core.rules_ref.
func rulesRefAt(ctx context.Context, p Probe, root string) (Result, bool, error) {
	cfg, check, ok, err := readRef(p, root)
	if err != nil || !ok {
		return Result{}, false, err
	}
	if check == versions.InRange {
		return Result{Root: root}, false, nil
	}
	refresh, refreshes := p.Refresh(ctx, root, cfg.Ref)
	// Where the config lists elixir, or will have to (no `stacks` and Elixir code at its root),
	// fetch-rules refuses `ref`: there is nothing to bump or to update the plugin for.
	listed := cfg.Lists("elixir")
	elixir := listed || !cfg.HasStacks && elixirAt(p, root)
	problem := fmt.Sprintf("buenzli.toml pins %s; this plugin supports %s.", cfg.Ref, versions.RangeText())
	if check == versions.ProjectNewer {
		problem = fmt.Sprintf("buenzli.toml pins %s, which is newer than this plugin supports (%s).", cfg.Ref, versions.RangeText())
	}
	var fix string
	switch {
	case refreshes:
		fix = refresh.Fix
	case elixir && !listed && !project.SameDir(root)(p.Top):
		// core.stacks speaks only of the Git root, so the whole way to a valid file is said here.
		fix = missingStacks(cfg, []string{"elixir"})["fix"]
	case elixir:
		fix = "Remove " + repoAndRef(cfg) + " from buenzli.toml, keeping every other line: mix.lock pins the playbook where `stacks` lists elixir."
		if listed {
			fix += " Then run mix buenzli.rules_sync in {root}."
		}
	case check == versions.ProjectNewer:
		if fix, err = updateCommand(p); err != nil {
			return Result{}, false, err
		}
	case !cfg.HasStacks && !(project.SameDir(root)(p.Top) && (cfg.HasRepo || len(stacksAt(p, root)) > 0)):
		// core.stacks is silent here and the bumped file would still be refused without `stacks`,
		// so the whole way to a valid file is said here.
		fix = bumpWithStacks(cfg, stacksAt(p, root))
	default:
		fix = "Bump ref in buenzli.toml to the newest release tag (not a -rc one)"
		if cfg.rulesProject() {
			fix += " and run {buenzli} fetch-rules --root {root}"
		}
		fix += "."
	}
	return Result{Missing: true, Root: root, Vars: map[string]string{"problem": problem, "fix": fix}}, refresh.Waiting, nil
}

// bumpWithStacks is the fix for an old `ref` in a file without `stacks` and without Elixir code:
// `stacks` lists the stacks found at its root, none meaning the core rules.
func bumpWithStacks(cfg configState, stacks []string) string {
	add := "add `stacks = [" + quotedList(stacks) + "]`"
	if len(stacks) == 0 {
		add += " (the core rules)"
	}
	edits := append([]string{"set `ref` to the newest release tag (not a -rc one)", add}, elixirOnly(cfg)...)
	if !cfg.HasRepo {
		edits = append(edits, "add `repo = \""+fetchrules.DefaultRepo+"\"`")
	}
	return stacksFix(edits, "{buenzli} fetch-rules --root {root}")
}

// repoAndRef names the keys of `repo` and `ref` that the config holds, for a sentence that
// removes them.
func repoAndRef(cfg configState) string {
	switch {
	case cfg.HasRepo && cfg.HasRef:
		return "`repo` and `ref`"
	case cfg.HasRepo:
		return "`repo`"
	}
	return "`ref`"
}

// rulesProject reports whether fetch-rules delivers the rules of this config: it parsed and writes
// `stacks` as a list of strings (empty means the core rules) and does not list elixir (the Mix
// package delivers an Elixir project's rules and CI line). Without `stacks` the file only records
// answers or other tables, and fetch-rules refuses it; an empty list with `core = false` asks for no rules.
func (c configState) rulesProject() bool {
	return c.HasStacks && !c.StacksRefused && !c.Lists("elixir") && !(c.NoStacks() && c.CoreOff)
}

// nonElixirConfig is the gate of core.rules and core.ci: the config at root is a rulesProject.
func nonElixirConfig(p Probe, root string) (bool, error) {
	cfg, err := readConfig(p, root)
	if err != nil {
		return false, err
	}
	return cfg.rulesProject(), nil
}

// rulesMissingText and rulesMissingFix are the texts of core.rules when the generated files are
// missing; the item's message and fix are the detector's vars, so the ignored variant can differ.
const (
	rulesMissingText = "buenzli.toml configures the rules of this project but the generated rule files in .claude/rules (or glob-table.json) are missing."
	// Which names fetch-rules writes only the playbook at the ref tells, so the item cannot name the
	// hand-written files in its way; fetch-rules names them all.
	rulesMissingFix = "Run {buenzli} fetch-rules --root {root}. If it refuses hand-written files, it wrote nothing: show the user which files, do what its message says for each after a yes, then run it again. Then propose the commit of the generated .claude/rules files."
	rulesIgnoredFix = "Ask the user; on a yes " + fetchrules.UnignoreAdvice + ", then propose the commit."
)

// ignoredRules returns those of the generated files and the glob table under root that git ignores
// (paths relative to root); the git call is bounded (fetchrules.IgnoredPaths) and fails open: no
// answer is none.
func ignoredRules(ctx context.Context, root string, files []generatedFile) []string {
	rels := []string{rulesDir + "/glob-table.json"}
	for _, f := range files {
		rels = append(rels, rulesDir+"/"+f.name)
	}
	return fetchrules.IgnoredPaths(ctx, root, rels)
}

// detectRules: a rulesProject without generated rule files or glob table, or
// whose generated files git ignores (colleagues would not get them). It looks at the Git root only
// (a non-Elixir project has its config there; an Elixir project is the Mix package's). The vars
// problem and fix carry the text of the verdict.
func detectRules(ctx context.Context, p Probe) (Result, error) {
	root := p.Top
	if root == "" {
		return Result{}, nil
	}
	gate, err := nonElixirConfig(p, root)
	if err != nil || !gate {
		return Result{}, err
	}
	missing := Result{Missing: true, Root: root, Vars: map[string]string{"problem": rulesMissingText, "fix": rulesMissingFix}}
	files := generatedFiles(p, root)
	if len(files) == 0 {
		return missing, nil
	}
	table := filepath.Join(root, filepath.FromSlash(rulesDir), "glob-table.json")
	if _, err := os.Stat(table); fileio.IsNotExist(err, table) {
		return missing, nil
	} else if err != nil {
		return Result{}, err
	}
	if ignored := ignoredRules(ctx, root, files); len(ignored) > 0 {
		return Result{Missing: true, Root: root, Vars: map[string]string{
			"problem": fmt.Sprintf("The generated rules are git-ignored (%s), so colleagues do not get them.", Literal(ignored[0])),
			"fix":     rulesIgnoredFix,
		}}, nil
	}
	return Result{Root: root}, nil
}
