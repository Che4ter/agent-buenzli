package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/docs"
	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/plugins"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/ruleids"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// The core setup items (core/stack.toml [[setup]]) and their detectors. Every detector only reads
// and fails open (INPUT-01): what it cannot read is logged and skipped, never reported as missing.
// Sizes (INPUT-03, unit bytes unless named): a workflow file, settings.json and buenzli.toml are
// read up to MaxFileBytes, a rule file's header up to HeaderBytes, at most MaxFiles workflow files
// and MaxFiles rule files are looked at.
const (
	MaxFileBytes = 1 << 20
	HeaderBytes  = 1 << 16
	MaxFiles     = 200
)

const (
	teamPluginID = "agent-buenzli@agent-buenzli"
	configName   = "buenzli.toml"
	rulesDir     = ".claude/rules"
)

// RegisterCore registers the detectors of the core items; the binary calls it once at start.
func RegisterCore() {
	Register("core.superpowers", detectSuperpowers)
	Register("core.rtk", detectRtk)
	Register("core.team_settings", detectTeamSettings)
	Register("core.rule_header", detectRuleHeader)
	Register("core.rules_ref", detectRulesRef)
	Register("core.hand_copy", detectHandCopy)
	Register("core.rules", detectRules)
	Register("core.ci_command", detectCICommand)
	Register("core.spec_gate", detectSpecGate)
	Register("core.config", detectConfig)
	Register("core.docs", detectDocs)
	Register("core.spec_format", detectSpecFormat)
}

// itemRoot is where a machine item reads project-local state: the Git root, else the start folder.
func itemRoot(p Probe) string {
	if p.Top != "" {
		return p.Top
	}
	return p.Start
}

// projectRoots are the roots the core project items look at: the Git root, then every detected
// stack root that is not the same folder (a Mix root below the Git root holds its own
// .claude/rules and buenzli.toml). Without Git and without a stack root there is no project, so
// no root: a start folder like $HOME must not be read as one (Claude Code keeps its user rules in
// $HOME/.claude/rules).
func projectRoots(p Probe) []string {
	var roots []string
	if p.Top != "" {
		roots = append(roots, p.Top)
	}
	names := make([]string, 0, len(p.StackRoots))
	for name := range p.StackRoots {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if r := p.StackRoots[name]; r != "" && !slices.Contains(roots, r) {
			roots = append(roots, r)
		}
	}
	return roots
}

// readCapped reads a regular file up to limit bytes; more than that is an error naming the cap.
var readCapped = fileio.Read

func skipFile(p Probe, path string, err error) {
	logItem(p.ItemID, "skipped", map[string]any{"file": path, "reason": err.Error(), "error": fmt.Sprintf("%T", err)})
}

// detectSuperpowers: the superpowers plugin is missing, judged only from this session's own state.
func detectSuperpowers(_ context.Context, p Probe) (Result, error) {
	st := plugins.Read(p.Harness, itemRoot(p), p.PluginRoot, []string{"superpowers"})
	if !st.Known {
		return Result{}, nil // state that is not this session's: never "missing"
	}
	return Result{Missing: len(st.Found) == 0}, nil
}

// detectRtk: no rtk on PATH.
func detectRtk(context.Context, Probe) (Result, error) {
	if _, err := exec.LookPath("rtk"); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return Result{Missing: true}, nil
		}
		return Result{}, err
	}
	return Result{}, nil
}

// readFile reads a root's buenzli.toml (capped, INPUT-03); a test counts the reads through it.
var readFile = func(path string) ([]byte, error) { return readCapped(path, MaxFileBytes) }

// configState is what buenzli.toml says, read leniently (the validation is fetch-rules'): one
// parse through fetchrules.ParseConfig, from which ref and stacks are read as they are, and the
// [docs] and [spec] answers and the [spec] globs are validated by fetchrules (the one reader).
type configState struct {
	exists bool
	ok     bool // parsed
	ref    string
	stacks []string
	// choices are the [docs] and [spec] answers; choicesErr is their refusal (an invalid value,
	// `format` without `choice`, an unknown top-level key), kept apart so the lenient readers of
	// the other items are not affected.
	choices    fetchrules.Choices
	choicesErr error
	// spec is the validated [spec] table (nil when absent), specErr its refusal.
	spec    *fetchrules.SpecTable
	specErr error
}

// globs are the spec globs of the config: the [spec] table over the defaults.
func (c configState) globs() (speccheck.Globs, error) {
	if c.specErr != nil {
		return speccheck.DefaultGlobs(), c.specErr
	}
	return speccheck.GlobsOf(c.spec), nil
}

// configCache holds one read and parse of buenzli.toml per root for one run: evaluate makes one
// and every detector of the run shares it (they run at once, so each root is read under its own
// sync.Once).
type configCache struct {
	mu    sync.Mutex
	roots map[string]*configEntry
}

type configEntry struct {
	once sync.Once
	st   configState
	err  error
}

func newConfigCache() *configCache { return &configCache{roots: map[string]*configEntry{}} }

// readConfig is the config at root: from the run's cache when the probe carries one, else read now.
func readConfig(p Probe, root string) (configState, error) {
	if p.configs == nil {
		return loadConfig(root)
	}
	key := filepath.Clean(root)
	p.configs.mu.Lock()
	e, ok := p.configs.roots[key]
	if !ok {
		e = &configEntry{}
		p.configs.roots[key] = e
	}
	p.configs.mu.Unlock()
	e.once.Do(func() { e.st, e.err = loadConfig(root) })
	return e.st, e.err
}

// loadConfig reads and parses <root>/buenzli.toml once. An absent file is the zero state; a file
// that cannot be read or parsed exists but is not ok, with the error. fetchrules panics with what
// 0.4.0 let escape (invalid UTF-8): that is an error here too.
func loadConfig(root string) (st configState, err error) {
	data, err := readFile(filepath.Join(root, configName))
	if errors.Is(err, os.ErrNotExist) {
		return configState{}, nil
	}
	if err != nil {
		return configState{exists: true}, err
	}
	defer func() {
		if r := recover(); r != nil {
			st, err = configState{exists: true}, fmt.Errorf("%s: cannot be read (%T)", configName, r)
		}
	}()
	pc, err := fetchrules.ParseConfig(data, filepath.Join(root, configName))
	if err != nil {
		return configState{exists: true}, err
	}
	st = configState{exists: true, ok: true}
	raw := pc.Raw()
	st.ref, _ = raw["ref"].(string)
	if list, isList := raw["stacks"].([]any); isList {
		for _, v := range list {
			if s, isStr := v.(string); isStr {
				st.stacks = append(st.stacks, s)
			}
		}
	}
	st.choices, st.choicesErr = pc.Choices()
	st.spec, st.specErr = pc.Spec()
	return st, nil
}

// detectTeamSettings: a project that uses the plugin does not enable it for the team.
func detectTeamSettings(_ context.Context, p Probe) (Result, error) {
	if p.Top == "" {
		return Result{}, nil
	}
	if len(p.Stacks) == 0 {
		cfg, err := readConfig(p, p.Top)
		if !cfg.exists { // a config that exists but does not parse still counts
			return Result{}, err
		}
	}
	data, err := readCapped(filepath.Join(p.Top, ".claude", "settings.json"), MaxFileBytes)
	if errors.Is(err, os.ErrNotExist) {
		return Result{Missing: true, Root: p.Top}, nil
	}
	if err != nil {
		return Result{}, err
	}
	var settings struct {
		EnabledPlugins map[string]any `json:"enabledPlugins"`
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return Result{}, err
	}
	return Result{Missing: settings.EnabledPlugins[teamPluginID] != true, Root: p.Top}, nil
}

// unknownHeader stands for a header version that does not fit an int; it is in no known list.
const unknownHeader = -1

var headerRe = regexp.MustCompile(`^<!-- GENERATED v([0-9]+) by `)

// headerLine is the generator line at byte 0 of a rule file or right after its frontmatter
// (core/process/rule-delivery.md section 5); "" when the file has none.
func headerLine(text string) string {
	lines := strings.Split(text, "\n")
	i := 0
	if _, body, ok := mdscan.FrontMatter(text); ok {
		i = body
	} else if mdscan.IsDelimiter(lines[0]) {
		return "" // an opener without a closer: no header
	}
	if i < len(lines) && headerRe.MatchString(strings.TrimRight(lines[i], "\r")) {
		return strings.TrimRight(lines[i], "\r")
	}
	return ""
}

// HasGeneratedHeader reports whether text (the start of a rule file, at least its first
// HeaderBytes) carries a generated header at byte 0 or right after its frontmatter, any version.
func HasGeneratedHeader(text string) bool { return headerLine(text) != "" }

// generatedHeaders lists the header versions of the rule files under root/.claude/rules (at most
// MaxFiles files, the first HeaderBytes of each); an unreadable file is logged and skipped.
func generatedHeaders(p Probe, root string) []int {
	dir := filepath.Join(root, filepath.FromSlash(rulesDir))
	files, err := fileio.List(dir, ".md")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		skipFile(p, dir, err)
	}
	if len(files) > MaxFiles {
		skipFile(p, filepath.Join(root, rulesDir), fmt.Errorf("more than %d rule files, the rest is not read", MaxFiles))
		files = files[:MaxFiles]
	}
	var found []int
	for _, path := range files {
		data, err := fileio.Head(path, HeaderBytes)
		if err != nil {
			skipFile(p, path, err)
			continue
		}
		if m := headerRe.FindStringSubmatch(headerLine(string(data))); m != nil {
			n, err := strconv.Atoi(m[1])
			if err != nil {
				n = unknownHeader // a version too large for an int is no version this plugin reads
			}
			found = append(found, n)
		}
	}
	return found
}

// declined reports whether the finding of this item at root is declined (no store: never).
func declined(p Probe, root string) bool { return p.Declined != nil && p.Declined(p.ItemID, root) }

// firstUndeclined walks the roots in order and returns the first finding whose root is not
// declined; when every finding is declined, the first one (the handler marks it declined).
func firstUndeclined(p Probe, found []Result) (Result, bool) {
	for _, r := range found {
		if !declined(p, r.Root) {
			return r, true
		}
	}
	if len(found) > 0 {
		return found[0], true
	}
	return Result{}, false
}

// detectRuleHeader: a generated rule file whose header version this plugin does not read, in any
// root; a root whose finding is declined does not hide the next root's.
func detectRuleHeader(_ context.Context, p Probe) (Result, error) {
	roots := projectRoots(p)
	var found []Result
	for _, root := range roots {
		for _, n := range generatedHeaders(p, root) {
			if !slices.Contains(versions.Headers, n) {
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
	return len(generatedHeaders(p, root)) > 0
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
func HandCopies(root string) HandCopyScan {
	var scan HandCopyScan
	dir := filepath.Join(root, filepath.FromSlash(rulesDir))
	files, subErrs, err := ruleTree(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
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
		data, err := readCapped(path, MaxFileBytes)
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
	return escapeBraces(text)
}

// updateCommand is how the harness updates the plugin: the builder derives the text (options update_claude, update_codex) from the fixes of core.rule_header.
func updateCommand(p Probe) (string, error) {
	text, _ := p.Options["update_"+p.Harness].(string)
	if text == "" {
		return "", fmt.Errorf("core.rules_ref has no update_%s option", p.Harness)
	}
	return text, nil
}

// detectRulesRef: the ref of buenzli.toml is a version tag outside the supported range. A ref
// that is not a version (a sha, a branch) is unknown and silent.
func detectRulesRef(_ context.Context, p Probe) (Result, error) {
	var firstErr error
	var found []Result
	for _, root := range projectRoots(p) {
		res, err := rulesRefAt(p, root)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if res.Missing {
			found = append(found, res)
		}
	}
	if res, ok := firstUndeclined(p, found); ok {
		return res, nil
	}
	return Result{}, firstErr
}

func rulesRefAt(p Probe, root string) (Result, error) {
	cfg, err := readConfig(p, root)
	if err != nil {
		return Result{}, err
	}
	if !cfg.ok || cfg.ref == "" {
		return Result{}, nil
	}
	v, err := versions.Parse(cfg.ref)
	if err != nil {
		return Result{}, nil
	}
	switch versions.Check(v) {
	case versions.ProjectOlder:
		return Result{Missing: true, Root: root, Vars: map[string]string{
			"problem": fmt.Sprintf("buenzli.toml pins %s; this plugin supports %s.", cfg.ref, versions.RangeText()),
			"fix":     "Bump ref in buenzli.toml to the newest release tag (not a -rc one) and run {buenzli} fetch-rules --root {root}.",
		}}, nil
	case versions.ProjectNewer:
		update, err := updateCommand(p)
		if err != nil {
			return Result{}, err
		}
		return Result{Missing: true, Root: root, Vars: map[string]string{
			"problem": fmt.Sprintf("buenzli.toml pins %s, which is newer than this plugin supports (%s).", cfg.ref, versions.RangeText()),
			"fix":     update,
		}}, nil
	}
	return Result{Root: root}, nil
}

// nonElixirConfig is the gate of core.rules and core.ci: a parsed buenzli.toml whose stacks do not
// list elixir (the Mix package delivers an Elixir project's rules and CI line).
func nonElixirConfig(p Probe, root string) (bool, error) {
	cfg, err := readConfig(p, root)
	if err != nil || !cfg.ok {
		return false, err
	}
	return !slices.Contains(cfg.stacks, "elixir"), nil
}

// detectRules: a buenzli.toml project (not Elixir) without generated rule files or glob table.
// It looks at the Git root only (a non-Elixir project has its config there; an Elixir project is
// the Mix package's).
func detectRules(_ context.Context, p Probe) (Result, error) {
	root := p.Top
	if root == "" {
		return Result{}, nil
	}
	gate, err := nonElixirConfig(p, root)
	if err != nil || !gate {
		return Result{}, err
	}
	if len(generatedHeaders(p, root)) == 0 {
		return Result{Missing: true, Root: root}, nil
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rulesDir), "glob-table.json")); errors.Is(err, os.ErrNotExist) {
		return Result{Missing: true, Root: root}, nil
	} else if err != nil {
		return Result{}, err
	}
	return Result{Root: root}, nil
}

var (
	envAssign = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
)

// wrappers are words that may stand before the command word without being it (YAML list dash and
// `key:` words, env assignments and these runners).
var wrappers = map[string]bool{"-": true, "exec": true, "sudo": true, "time": true, "env": true, "command": true,
	"then": true, "do": true, "if": true, "!": true}

// notRunning are command words whose arguments are not run: a line that only prints or searches
// text holding the command does not have the command.
var notRunning = map[string]bool{"echo": true, "printf": true, "cat": true, "grep": true, "egrep": true,
	"fgrep": true, "rg": true, "sed": true, "awk": true, "head": true, "tail": true, "less": true, "man": true,
	"which": true, "type": true, "test": true, "[": true}

// commandPresent is the one matcher of "this file runs that command" (the CI items and the spec
// gate). A line whose first non-space character is # is skipped. Every other line is cut into
// command segments at &&, ||, ; and |; in one segment the words (quotes, brackets, parentheses and
// commas trimmed) must hold tokens as whole words in order, so `--check` is not `--checksum`
// and `spec-check` is not `spec-checker`; other words may stand between them (flags). The segment's
// command word, the first word that is not a YAML `-` or `key:`, an env assignment or one of
// wrappers, must not be one of notRunning (`echo spec-check`). Mix aliases and YAML put the
// command inside a list or after `run:`, so no stricter command-position rule is used.
func commandPresent(text string, tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	text = strings.NewReplacer("\\\r\n", " ", "\\\n", " ").Replace(text) // a continued line is one line
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
			continue
		}
		for _, seg := range splitSegments(unquoteScalar(line)) {
			if segmentHas(seg, tokens) {
				return true
			}
		}
	}
	return false
}

// yamlScalar is a line `key: "value"`, `- 'value'` or `- key: "value"` whose whole value is quoted.
var yamlScalar = regexp.MustCompile(`^(\s*(?:-\s+)*(?:[A-Za-z0-9_.-]+:\s+)?)(?:"([^"]*)"|'([^']*)')\s*$`)

// unquoteScalar drops the quotes of a YAML value that is the whole value of a key or list item,
// so `run: "echo a && buenzli fetch-rules --check"` is cut at && like the unquoted form; a quote
// inside a command line (`echo "a | b"`) stays.
func unquoteScalar(line string) string {
	m := yamlScalar.FindStringSubmatch(line)
	if m == nil || strings.TrimSpace(m[1]) == "" {
		return line
	}
	return m[1] + m[2] + m[3]
}

// splitSegments cuts a line at &&, ||, ; and | outside single and double quotes (a backslash
// escapes the next character outside single quotes).
func splitSegments(line string) []string {
	var segs []string
	start, quote := 0, byte(0)
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"':
			quote = c
		case c == ';' || c == '|' || (c == '&' && i+1 < len(line) && line[i+1] == '&'):
			segs = append(segs, line[start:i])
			if (c == '|' || c == '&') && i+1 < len(line) && line[i+1] == c {
				i++
			}
			start = i + 1
		}
	}
	return append(segs, line[start:])
}

func segmentHas(seg string, tokens []string) bool {
	var words []string
	for _, w := range strings.Fields(seg) {
		if w = strings.Trim(w, "\"'()[]{},"); w != "" {
			words = append(words, w)
		}
	}
	i := 0
	for i < len(words) && (wrappers[words[i]] || envAssign.MatchString(words[i]) || strings.HasSuffix(words[i], ":")) {
		i++
	}
	if i < len(words) && notRunning[filepath.Base(words[i])] {
		return false
	}
	next := 0
	for _, w := range words {
		if w == tokens[next] {
			if next++; next == len(tokens) {
				return true
			}
		}
	}
	return false
}

// hasCommand: commandPresent for a whitespace-separated pattern
// (`buenzli fetch-rules --root . --check` has `fetch-rules --check`).
func hasCommand(text, pattern string) bool { return commandPresent(text, strings.Fields(pattern)) }

// CICommand is the shared logic of the CI items (core.ci_command), for stack detectors that gate it.
func CICommand(ctx context.Context, p Probe) (Result, error) { return detectCICommand(ctx, p) }

// detectCICommand: workflows exist at the Git root (the item root without Git) and none of them,
// nor options.extra_files (relative to the item root), has options.pattern on a non-comment line.
// Options: pattern (required), extra_files, config_gate (true: only for the non-Elixir
// buenzli.toml projects, as core.rules), stack (the item root is that stack's root, as found by
// its detector, instead of the Git root). A file over MaxFileBytes or beyond MaxFiles is logged
// and not read; with no match and something unread the answer is "not missing", never a guess.
func detectCICommand(_ context.Context, p Probe) (Result, error) {
	pattern, _ := p.Options["pattern"].(string)
	if pattern == "" {
		return Result{}, errors.New("core.ci_command needs options.pattern")
	}
	root := p.Top
	if name, _ := p.Options["stack"].(string); name != "" {
		if root = p.StackRoots[name]; root == "" {
			return Result{}, nil
		}
	}
	if root == "" {
		return Result{}, nil // no Git and no stack root: not a project
	}
	if gated, _ := p.Options["config_gate"].(bool); gated {
		gate, err := nonElixirConfig(p, root)
		if err != nil || !gate {
			return Result{}, err
		}
	}
	base := root
	if p.Top != "" {
		base = p.Top
	}
	workflows := filepath.Join(base, ".github", "workflows")
	files, err := fileio.List(workflows, ".yml", ".yaml")
	unread := false
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		skipFile(p, workflows, err)
		unread = true
	}
	if len(files) == 0 && !unread {
		return Result{}, nil
	}
	if len(files) > MaxFiles {
		skipFile(p, filepath.Join(base, ".github", "workflows"), fmt.Errorf("more than %d workflow files, the rest is not read", MaxFiles))
		files, unread = files[:MaxFiles], true
	}
	if extra, ok := p.Options["extra_files"].([]any); ok {
		for _, e := range extra {
			if rel, isStr := e.(string); isStr && rel != "" {
				files = append(files, filepath.Join(root, filepath.FromSlash(rel)))
			}
		}
	}
	for _, path := range files {
		data, err := readCapped(path, MaxFileBytes)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			skipFile(p, path, err)
			unread = true
			continue
		}
		if hasCommand(string(data), pattern) {
			return Result{Root: root}, nil
		}
	}
	return Result{Missing: !unread, Root: root}, nil
}

// specGateTimeout bounds the Git calls of core.spec_gate (the shared deadline bounds them all).
var specGateTimeout = 4 * time.Second // a variable for tests

// detectSpecGate: a Git project with at least one tracked file matching the spec globs whose
// pre-commit hook (`git rev-parse --git-path hooks`, which honours core.hooksPath and linked
// worktrees) does not run the spec check. The item root is the Git toplevel: a gate is per
// repository. The globs ([spec] of buenzli.toml, else the defaults) are read from the root the
// gate runs on: the Elixir root when there is one, else the toplevel. The hook file is read up to
// HeaderBytes; an unreadable hook or spec list is an error (skipped), never "missing".
func detectSpecGate(ctx context.Context, p Probe) (Result, error) {
	top := p.Top
	if top == "" {
		return Result{}, nil
	}
	sh := newShell(runtimeGOOS, p.Harness)
	gateRoot, command := top, "buenzli spec-check --staged || exit 1"
	if slices.Contains(p.Stacks, "elixir") {
		command = "mix buenzli.spec_check --staged || exit 1"
		if r := p.StackRoots["elixir"]; r != "" && filepath.Clean(r) != filepath.Clean(top) {
			rel, err := filepath.Rel(top, r)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return Result{}, fmt.Errorf("the Elixir root %s is not below the Git root", r)
			}
			gateRoot = r
			command = "(cd " + escapeBraces(sh.quote(filepath.ToSlash(rel))) + " && mix buenzli.spec_check --staged) || exit 1"
		}
	}
	gateCfg, err := readConfig(p, gateRoot)
	if err != nil {
		return Result{}, err
	}
	g, err := gateCfg.globs()
	if err != nil {
		return Result{}, err
	}
	prefix := "."
	if gateRoot != top {
		rel, _ := filepath.Rel(top, gateRoot)
		prefix = filepath.ToSlash(rel)
	}
	found, err := anySpecTracked(ctx, top, g, prefix)
	if err != nil || !found {
		return Result{}, err
	}
	out, _, code, err := project.RunGit(ctx, top, []string{"rev-parse", "--git-path", "hooks"}, specGateTimeout, false)
	if err != nil {
		return Result{}, err
	}
	dir := strings.TrimSpace(string(out))
	if code != 0 || dir == "" {
		return Result{}, fmt.Errorf("git rev-parse --git-path hooks failed (exit %d)", code)
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(top, filepath.FromSlash(dir))
	}
	hook := filepath.Join(dir, "pre-commit")
	data, err := readCapped(hook, HeaderBytes)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return Result{}, err
	case commandPresent(string(data), []string{"spec-check", "--staged"}) ||
		commandPresent(string(data), []string{"buenzli.spec_check", "--staged"}):
		return Result{Root: top}, nil
	}
	return Result{Missing: true, Root: top, Vars: map[string]string{"command": command, "hook": escapeBraces(sh.quote(hook))}}, nil
}

// anySpecTracked lists `git ls-files -z` (run at the toplevel through project.RunGit: the
// linked-worktree GIT_DIR handling, literal pathspecs, the time bound and the process-tree kill)
// and reports whether any path matches the spec globs. On a timeout the paths that arrived are
// still scanned: a match answers true, otherwise the timeout is the error.
func anySpecTracked(ctx context.Context, top string, g speccheck.Globs, prefix string) (bool, error) {
	out, _, code, err := project.RunGit(ctx, top, []string{"ls-files", "-z"}, specGateTimeout, true)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return false, err
	}
	if err == nil && code != 0 {
		return false, fmt.Errorf("git ls-files failed (exit %d)", code)
	}
	paths := strings.Split(string(out), "\x00")
	if err != nil {
		paths = paths[:len(paths)-1] // a timeout cut the output: the last path may be partial
	}
	for _, rel := range paths {
		if rel != "" && g.IsSpecAt(rel, prefix) {
			return true, nil // a match in what arrived is an answer even when git then timed out
		}
	}
	return false, err
}

// escapeBraces makes a path-derived var value print literally: expandText renders {{ and }} in a
// var value as { and }, so a path holding a brace needs them doubled where the value is produced.
func escapeBraces(s string) string {
	return strings.NewReplacer("{", "{{", "}", "}}").Replace(s)
}

// detectConfig: the Git root has no buenzli.toml (core/process/rule-delivery.md section 5: one config for every project; the
// Git root holds the core rules and the docs and spec answers). Without Git there is no project
// root (a start folder like $HOME is not a project), so the item is silent. Where the Git root is
// the Elixir stack root, the Elixir items (elixir.package, then elixir.config) own the config,
// so this item stays silent there and one config offer is printed, not two. A Mix root below the
// Git root keeps its own config; the Git root still gets this offer.
func detectConfig(_ context.Context, p Probe) (Result, error) {
	root := p.Top
	if root == "" {
		return Result{}, nil
	}
	if r := p.StackRoots["elixir"]; r != "" && filepath.Clean(r) == filepath.Clean(root) {
		return Result{Root: root}, nil
	}
	if _, err := os.Lstat(filepath.Join(root, configName)); errors.Is(err, os.ErrNotExist) {
		return Result{Missing: true, Root: root}, nil
	} else if err != nil {
		return Result{}, err
	}
	return Result{Root: root}, nil
}

// offerRoot is the root of the docs and spec offers: the Git root, with a buenzli.toml that pins
// 0.5 or newer (its ref, else a registered stack reader; core/process/rule-delivery.md section 5: a 0.4 reader refuses the
// answer keys). ok is false when there is nothing to offer (no Git, no config, an older or unknown
// pin). An unparsable config, a reader error and an invalid [docs] or [spec] answer are errors:
// the item is skipped with one log line (fail open).
func offerRoot(p Probe) (root string, cfg configState, ok bool, err error) {
	root = p.Top
	if root == "" {
		return "", cfg, false, nil
	}
	cfg, err = readConfig(p, root)
	if err != nil || !cfg.exists {
		return "", cfg, false, err
	}
	pin, err := pinnedVersion(root, cfg)
	if err != nil {
		return "", cfg, false, err
	}
	if !pinAllowsOffers(pin) {
		return "", cfg, false, nil
	}
	if cfg.choicesErr != nil {
		return "", cfg, false, cfg.choicesErr
	}
	return root, cfg, true, nil
}

// docsChanges and specChanges name what each format version changed (the bump line, asked once
// per version); a version without an entry is not offered as a bump.
var (
	docsChanges = map[int]string{
		1: "decision record numbers are unique and never reused, records carry MADR front matter (status through the written status map, partial supersession, amendments), every other doc a status line, and the docs and decision indexes are generated",
	}
	specChanges = map[int]string{
		1: "one status line per spec (> **Status (date):** current — <state>, or history — shipped in <sha> | superseded by <path>) and a flow table or a not-applicable line",
	}
)

// bumpText is the offer for a recorded answer older than the current format: what changed since.
func bumpText(kind string, have, current int, changes map[int]string) string {
	var parts []string
	for v := have + 1; v <= current; v++ {
		if c, ok := changes[v]; ok {
			parts = append(parts, fmt.Sprintf("version %d: %s", v, c))
		}
	}
	recorded := fmt.Sprintf("for %s format version %d", kind, have)
	if have == 0 {
		recorded = "without a format version"
	}
	return fmt.Sprintf("buenzli.toml records the %s answer %s; the %s format changed since (%s).",
		kind, recorded, kind, strings.Join(parts, "; "))
}

// docsOffers is the docs offer per style (docs.Quick, the cheap subset of the inventory).
var docsOffers = map[docs.Style]string{
	docs.StyleNone:  "This project has no docs in the agent-buenzli docs format yet (fewer than 3 Markdown files under docs/). The docs-migrate skill can start them: the docs index, the decision index and status lines on what exists (docs format version %d).",
	docs.StyleOwn:   "This project keeps its docs in its own structure (decision records without MADR front matter, or status lines in another shape). The docs-migrate skill can migrate them to the agent-buenzli docs format version %d in a branch; record numbers, decision text and bodies stay as written.",
	docs.StyleClose: "This project's docs are close to the agent-buenzli docs format (MADR front matter, status lines in the format). The docs-migrate skill can apply the changes of docs format version %d in a branch.",
}

// detectDocs: the Git-root config pins 0.5 or newer and records no [docs] answer for the current
// docs format. The offer text (var offer) depends on the recorded format and docs.Quick's style.
func detectDocs(ctx context.Context, p Probe) (Result, error) {
	root, cfg, ok, err := offerRoot(p)
	if !ok {
		return Result{}, err
	}
	c := cfg.choices.Docs
	if c.Set && c.Format >= docs.DocsFormat {
		return Result{Root: root}, nil
	}
	vars := map[string]string{"format": strconv.Itoa(docs.DocsFormat)}
	if c.Set {
		vars["offer"] = bumpText("docs", c.Format, docs.DocsFormat, docsChanges)
	} else {
		style, err := docs.Quick(ctx, root)
		if err != nil {
			return Result{}, err
		}
		text, known := docsOffers[style]
		if !known {
			return Result{}, fmt.Errorf("unknown docs style %q", style)
		}
		vars["offer"] = fmt.Sprintf(text, docs.DocsFormat)
	}
	return Result{Missing: true, Root: root, Vars: vars}, nil
}

// specFormatTimeout bounds the Git listing of core.spec_format (the shared deadline bounds it too).
var specFormatTimeout = 4 * time.Second

// detectSpecFormat: the Git-root config pins 0.5 or newer, records no [spec] answer for the
// current spec format, and at least one spec under the [spec] globs is not history (its status
// line says current, it has another or no status line). Shipped and history specs never count.
func detectSpecFormat(ctx context.Context, p Probe) (Result, error) {
	root, cfg, ok, err := offerRoot(p)
	if !ok {
		return Result{}, err
	}
	c := cfg.choices.Spec
	if c.Set && c.Format >= docs.SpecFormat {
		return Result{Root: root}, nil
	}
	g, err := cfg.globs()
	if err != nil {
		return Result{}, err
	}
	open, err := openSpec(ctx, p, root, g)
	if err != nil || !open {
		return Result{Root: root}, err
	}
	vars := map[string]string{"format": strconv.Itoa(docs.SpecFormat)}
	if c.Set {
		vars["offer"] = bumpText("spec", c.Format, docs.SpecFormat, specChanges)
	} else {
		vars["offer"] = fmt.Sprintf("This project has specs that are not history, and buenzli.toml records no answer for the agent-buenzli spec format version %d (the status line and the flow table of core-spec.md). The spec-upgrade skill can upgrade the open specs in a branch; shipped and history specs are left as they are.", docs.SpecFormat)
	}
	return Result{Missing: true, Root: root, Vars: vars}, nil
}

// openSpec reports whether a spec under the globs (the files Git lists at root: tracked, and
// untracked ones that are not ignored) is not history. At most MaxFiles specs are read, each only
// its first HeaderBytes (the status line is the first non-blank line); a symlink or other
// non-regular file is not read. With no open spec found and something unread the answer is
// "none", never a guess.
func openSpec(ctx context.Context, p Probe, root string, g speccheck.Globs) (bool, error) {
	out, _, code, err := project.RunGit(ctx, root, []string{"ls-files", "-z", "--cached", "--others", "--exclude-standard"}, specFormatTimeout, true)
	if err != nil {
		return false, err
	}
	if code != 0 {
		return false, fmt.Errorf("git ls-files failed (exit %d)", code)
	}
	var specs []string
	for _, rel := range strings.Split(string(out), "\x00") {
		if rel != "" && g.IsSpec(rel) && !slices.Contains(specs, rel) {
			specs = append(specs, rel)
		}
	}
	slices.Sort(specs)
	if len(specs) > MaxFiles {
		skipFile(p, root, fmt.Errorf("more than %d specs, the rest is not read", MaxFiles))
		specs = specs[:MaxFiles]
	}
	for _, rel := range specs {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		path := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue // removed since the listing, a symlink or not a file: not read
		}
		data, err := fileio.Head(path, HeaderBytes)
		if err != nil {
			skipFile(p, path, err)
			continue
		}
		if state, ok := speccheck.SpecStatus(data); !ok || state != "history" {
			return true, nil
		}
	}
	return false, nil
}
