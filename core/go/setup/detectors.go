package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/plugins"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
)

// The core setup items (core/stack.toml [[setup]]) and their detectors. Every detector only reads
// and fails open (rule INPUT-01): what it cannot read is logged and skipped, never reported as missing.
// Sizes (rule INPUT-03, unit bytes unless named): a workflow file, settings.json and buenzli.toml are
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

// coreDetectors are the detectors of the core items, by `detect` name: built in, never wired
// (Options.Detectors is for the stacks, which core does not import).
var coreDetectors = map[string]Detector{
	"core.superpowers":   detectSuperpowers,
	"core.rtk":           detectRtk,
	"core.team_settings": detectTeamSettings,
	"core.rule_header":   detectRuleHeader,
	"core.rules_ref":     detectRulesRef,
	"core.rules_refresh": detectRulesRefresh,
	"core.hand_copy":     detectHandCopy,
	"core.rules":         detectRules,
	"core.ci_command":    detectCICommand,
	"core.spec_gate":     detectSpecGate,
	"core.config":        detectConfig,
	"core.stacks":        detectStacks,
	"core.docs":          detectDocs,
	"core.spec_format":   detectSpecFormat,
	"core.agent_file":    detectAgentFile,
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
		if r := p.StackRoots[name]; r != "" && !slices.ContainsFunc(roots, project.SameDir(r)) {
			roots = append(roots, r)
		}
	}
	return roots
}

func skipFile(p Probe, path string, err error) {
	logItem(p.log, p.ItemID, "skipped", map[string]any{"file": path, "reason": err.Error(), "error": string(errkind.Of(err))})
}

// detectSuperpowers: the superpowers plugin is missing, judged only from this session's own state.
func detectSuperpowers(ctx context.Context, p Probe) (Result, error) {
	st := plugins.Read(ctx, p.Harness, itemRoot(p), p.PluginRoot, []string{"superpowers"})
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

// readConfigFile reads a root's buenzli.toml (capped, rule INPUT-03).
func readConfigFile(path string) ([]byte, error) { return fileio.Read(path, MaxFileBytes) }

// configState is what buenzli.toml says, read leniently (the validation is fetch-rules'): one
// parse through fetchrules.ParseConfig, from which ref and stacks are read as they are, and the
// [docs] and [spec] answers and the [spec] globs are validated by fetchrules (the one reader).
type configState struct {
	exists bool
	ok     bool // parsed
	ref    string
	stacks []string
	// stacksSet is whether `stacks` is written at all: absent and empty are two different configs.
	stacksSet bool
	// stacksErr refuses a `stacks` that is present and not a list of strings; stacks then holds
	// the strings there are, for the lenient readers.
	stacksErr error
	// hasRepo and hasRef are whether `repo` and `ref` are written at all, hasOTPApp the same for
	// `otp_app`; coreOff is `core = false`; hasElixirTable is a written `elixir` key,
	// hasElixirFiles a written [[elixir.files]] entry.
	// They decide what advice makes the file valid.
	hasRepo, hasRef, hasOTPApp, coreOff, hasElixirTable, hasElixirFiles bool
	// choices are the [docs] and [spec] answers; choicesErr is their refusal (an invalid value,
	// `format` without `choice`, an unknown top-level key), kept apart so the lenient readers of
	// the other items are not affected.
	choices    fetchrules.Choices
	choicesErr error
	// spec is the validated [spec] table (nil when absent), specErr its refusal.
	spec    *fetchrules.SpecTable
	specErr error
	// parsed is the parsed text, nil when there is none.
	parsed *fetchrules.ParsedConfig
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
	read  func(path string) ([]byte, error)
}

type configEntry struct {
	once sync.Once
	st   configState
	err  error
}

// newConfigCache is an empty cache that reads through read (nil = readConfigFile).
func newConfigCache(read func(string) ([]byte, error)) *configCache {
	if read == nil {
		read = readConfigFile
	}
	return &configCache{roots: map[string]*configEntry{}, read: read}
}

// readConfig is the config at root: from the run's cache when the probe carries one, else read now.
func readConfig(p Probe, root string) (configState, error) {
	if p.configs == nil {
		return loadConfig(readConfigFile, root)
	}
	key := filepath.Clean(root)
	p.configs.mu.Lock()
	e, ok := p.configs.roots[key]
	if !ok {
		e = &configEntry{}
		p.configs.roots[key] = e
	}
	p.configs.mu.Unlock()
	e.once.Do(func() { e.st, e.err = loadConfig(p.configs.read, root) })
	return e.st, e.err
}

// loadConfig reads and parses <root>/buenzli.toml once. An absent file is the zero state; a file
// that cannot be read or parsed exists but is not ok, with the error. read reads the file.
func loadConfig(read func(string) ([]byte, error), root string) (configState, error) {
	path := filepath.Join(root, configName)
	data, err := read(path)
	if fileio.IsNotExist(err, path) {
		return configState{}, nil
	}
	if err != nil {
		return configState{exists: true}, err
	}
	pc, err := fetchrules.ParseConfig(data, filepath.Join(root, configName))
	if fetchrules.IsReadFailure(err) { // a text that is not UTF-8
		return configState{exists: true}, errkind.New(errkind.Of(err), fmt.Sprintf("%s: cannot be read (%s)", configName, errkind.Of(err)))
	}
	if err != nil {
		return configState{exists: true}, err
	}
	st := configState{exists: true, ok: true, parsed: pc}
	raw := pc.Raw()
	st.ref, _ = raw["ref"].(string)
	_, st.hasRepo = raw["repo"]
	_, st.hasRef = raw["ref"]
	_, st.hasOTPApp = raw["otp_app"]
	st.coreOff = raw["core"] == false
	_, st.hasElixirTable = raw["elixir"]
	elixir, _ := raw["elixir"].(map[string]any)
	files, _ := elixir["files"].([]any)
	st.hasElixirFiles = len(files) > 0
	if value, has := raw["stacks"]; has {
		st.stacksSet = true
		list, isList := value.([]any)
		for _, v := range list {
			if s, isStr := v.(string); isStr {
				st.stacks = append(st.stacks, s)
			}
		}
		if !isList || len(st.stacks) != len(list) {
			st.stacksErr = errStacksNotStrings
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
	settingsPath := filepath.Join(p.Top, ".claude", "settings.json")
	data, err := fileio.Read(settingsPath, MaxFileBytes)
	if fileio.IsNotExist(err, settingsPath) {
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
