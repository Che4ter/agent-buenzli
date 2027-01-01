// Package plugins reads which plugins the agent has installed and enabled, from the harness's own
// install state, and whether that state is this session's (the self-check).
//
// Where the state is (read 2026-12-08 and 2026-12-09, Claude Code 2.1.339 and 2.1.340):
//
//	Claude: $CLAUDE_CONFIG_DIR/plugins/installed_plugins.json (default ~/.claude), JSON
//	  {"version": 2, "plugins": {"<name>@<marketplace>": [
//	     {"scope": "user"|"project"|"local", "installPath": "<abs path>", "projectPath": "<project root>" (not for user), ...}]}}
//	  one array entry per install. A user-scope install counts everywhere; a project or local one
//	  only when its projectPath is this project's root. `claude plugin disable` writes
//	  {"enabledPlugins": {"<id>": false}} into the settings file of the scope (user
//	  $CLAUDE_CONFIG_DIR/settings.json, project <project>/.claude/settings.json, local
//	  <project>/.claude/settings.local.json); the first of local, project, user that names the id
//	  decides, none means enabled. Scope "managed" counts everywhere (never observed, assumed).
//	Codex: installed = a folder $CODEX_HOME/plugins/cache/<marketplace>/<name>/ exists (default
//	  ~/.codex), and $CODEX_HOME/config.toml does not set [plugins."<name>@<marketplace>"]
//	  enabled = false. The old 0.4 reader (package oldplugins) instead counts a config.toml table
//	  not set to false (Options.CodexByConfig).
//
// Known is the self-check: the state counts as this session's only when an install entry points at
// the running plugin (Claude: an entry whose installPath is the plugin root, links resolved; Codex:
// the plugin root is <CODEX_HOME>/plugins/cache/<marketplace>/agent-buenzli/<version>). A caller
// never reports "missing" from state that is not this session's (a custom config dir, a
// --plugin-dir session, hand registration). Found is always filled from whatever state was read.
//
// A state file that is missing is the normal case (Known false, no log). A file that is unreadable,
// larger than MaxStateBytes (rule INPUT-03, bytes) or not valid gives Known false, nothing found from it
// and one log line naming the file (fail open, rule INPUT-01).
package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
	"github.com/Che4ter/agent-buenzli/core/go/userdirs"
)

// MaxStateBytes is the read cap of one state or settings file, in bytes (rule INPUT-03).
const MaxStateBytes = 1 << 20

// selfName is the name of this plugin in the install state.
const selfName = "agent-buenzli"

// Found is one installed plugin.
type Found struct {
	ID    string // "<name>@<marketplace>"
	Name  string // one of the requested names
	Scope string // Claude: user, project, local or managed; Codex: "" (user config)
}

// State is what Read found.
type State struct {
	Known bool // the state is this session's (see the package doc)
	Found []Found
}

// Options tune Read for the one caller that needs another log line or the old Codex rule.
type Options struct {
	Event         string // "event" of the log line on a skipped file (default "plugin_state")
	Hook          string // "hook" of the log line (default "plugins")
	CodexByConfig bool   // Codex: installed = a config.toml table not set to enabled = false
}

// Read returns the installed and enabled plugins of names for projectRoot, sorted by id then scope.
// pluginRoot is the running plugin's root (the parent of the tree's hooks folder). A skipped file is
// logged through the hooklog.Logger of ctx.
func Read(ctx context.Context, harness model.Harness, projectRoot, pluginRoot string, names []string) State {
	return ReadWith(ctx, Options{}, harness, projectRoot, pluginRoot, names)
}

// ReadWith is Read with options.
func ReadWith(ctx context.Context, o Options, harness model.Harness, projectRoot, pluginRoot string, names []string) State {
	if o.Event == "" {
		o.Event = "plugin_state"
	}
	if o.Hook == "" {
		o.Hook = "plugins"
	}
	r := reader{o: o, names: names, pluginRoot: pluginRoot, logged: map[string]bool{}, log: hooklog.FromContext(ctx)}
	var s State
	switch harness {
	case model.Claude:
		s = r.claude(projectRoot)
	case model.Codex:
		s = r.codex()
	}
	slices.SortFunc(s.Found, func(a, b Found) int {
		if c := strings.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		return strings.Compare(a.Scope, b.Scope)
	})
	return s
}

type reader struct {
	o          Options
	names      []string
	pluginRoot string
	logged     map[string]bool // files already logged by skipped: one line per file and run
	log        hooklog.Logger
}

// nameOf returns the requested name of an id "<name>@<marketplace>", or "".
func (r reader) nameOf(id string) string {
	name, _, _ := strings.Cut(id, "@")
	if slices.Contains(r.names, name) {
		return name
	}
	return ""
}

func (r reader) skipped(file string, err error) {
	if r.logged[file] {
		return
	}
	r.logged[file] = true
	r.log.Event(map[string]any{"event": r.o.Event, "outcome": "skipped", "file": filepath.Base(file),
		"error": string(errkind.Of(err))}, r.o.Hook)
}

type tooLargeError struct{}

func (tooLargeError) Error() string { return "state file larger than the read cap" }

// Kind is errkind.TooLarge.
func (tooLargeError) Kind() errkind.Kind { return errkind.TooLarge }

// readFile reads file up to MaxStateBytes. exists is false for a file that is not there (not
// logged); ok is false for a file that exists but cannot be used (logged).
func (r reader) readFile(file string) (data []byte, exists, ok bool) {
	data, err := readCapped(file)
	switch {
	case err == nil:
		return data, true, true
	case fileio.IsNotExist(err, file):
		return nil, false, false
	}
	r.skipped(file, err)
	return nil, true, false
}

// readCapped reads a regular state file of at most MaxStateBytes (core/go/fileio: a FIFO or a
// device is an error, never a blocking open); a larger one is tooLargeError.
func readCapped(file string) ([]byte, error) {
	data, err := fileio.Read(file, MaxStateBytes)
	var big *fileio.TooLargeError
	if errors.As(err, &big) {
		return nil, tooLargeError{}
	}
	return data, err
}

// claudeConfigDir and codexHome are the harness's state folders: the variable, else the folder
// below the home; ok is false when neither is known (the state is then unknown).
func claudeConfigDir() (string, bool) { return stateDir("CLAUDE_CONFIG_DIR", ".claude") }

func codexHome() (string, bool) { return stateDir("CODEX_HOME", ".codex") }

func stateDir(env, name string) (string, bool) {
	if dir := os.Getenv(env); dir != "" {
		return dir, true
	}
	home, ok := userdirs.AbsHome()
	if !ok {
		return "", false
	}
	return filepath.Join(home, name), true
}

// samePath reports whether a and b are one folder, by spelling or by identity (the harness records
// the path it was started in; the binary's root may be spelled differently).
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b) || project.SameDir(a)(b)
}

type claudeEntry struct {
	Scope       string `json:"scope"`
	ProjectPath string `json:"projectPath"`
	InstallPath string `json:"installPath"`
}

func (r reader) claude(projectRoot string) State {
	config, ok := claudeConfigDir()
	if !ok {
		return State{}
	}
	file := filepath.Join(config, "plugins", "installed_plugins.json")
	data, _, ok := r.readFile(file)
	if !ok {
		return State{}
	}
	var doc struct {
		Plugins map[string][]claudeEntry `json:"plugins"`
	}
	if err := json.Unmarshal(data, &doc); err != nil { // rule INPUT-01: untrusted file, typed decode
		r.skipped(file, err)
		return State{}
	}
	s := State{}
	self := false
	settingsOK := true
	for id, entries := range doc.Plugins {
		name := r.nameOf(id)
		for _, e := range entries {
			isSelf := samePath(e.InstallPath, r.pluginRoot)
			if name == "" && !isSelf {
				continue
			}
			switch e.Scope {
			case "user", "managed":
			case "project", "local":
				// The entry names one folder. Another one of the same project, a linked worktree or a second
				// clone, has the plugin where its own settings enable it.
				if !samePath(e.ProjectPath, projectRoot) {
					here, _, readable := r.setting(id, projectSettings(projectRoot))
					settingsOK = settingsOK && readable
					if !here {
						continue
					}
				}
			default:
				continue
			}
			enabled, readable := r.claudeEnabled(id, config, projectRoot)
			if !readable {
				settingsOK = false
			}
			if !enabled {
				continue
			}
			if isSelf {
				self = true // this session's own entry: in scope for the project and enabled
			}
			if name == "" {
				continue
			}
			s.Found = append(s.Found, Found{ID: id, Name: name, Scope: e.Scope})
		}
	}
	s.Known = self && settingsOK
	return s
}

// claudeEnabled reports whether the settings of this project and the user do not switch id off;
// readable is false when a settings file could not be used (then enabled is false too).
func (r reader) claudeEnabled(id, config, projectRoot string) (enabled, readable bool) {
	files := append(projectSettings(projectRoot), filepath.Join(config, "settings.json"))
	value, set, readable := r.setting(id, files)
	return readable && (!set || value), readable
}

// projectSettings are the settings files of the project at projectRoot, the stronger one first.
func projectSettings(projectRoot string) []string {
	if projectRoot == "" {
		return nil
	}
	return []string{filepath.Join(projectRoot, ".claude", "settings.local.json"), filepath.Join(projectRoot, ".claude", "settings.json")}
}

// setting is what the first of files that names id says about it; a value that is no boolean counts
// as true. readable is false when a file before that one could not be used.
func (r reader) setting(id string, files []string) (value, set, readable bool) {
	for _, file := range files {
		data, exists, ok := r.readFile(file)
		if !exists {
			continue
		}
		if !ok {
			return false, false, false
		}
		var doc struct {
			Enabled map[string]any `json:"enabledPlugins"`
		}
		if err := json.Unmarshal(data, &doc); err != nil { // rule INPUT-01
			r.skipped(file, err)
			return false, false, false
		}
		if v, ok := doc.Enabled[id]; ok {
			b, isBool := v.(bool)
			return !isBool || b, true, true
		}
	}
	return false, false, true
}

type codexConfig struct {
	Plugins map[string]struct {
		Enabled *bool `toml:"enabled"`
	} `toml:"plugins"`
}

func (r reader) codex() State {
	home, ok := codexHome()
	if !ok {
		return State{}
	}
	file := filepath.Join(home, "config.toml")
	var cfg codexConfig
	data, exists, ok := r.readFile(file)
	if exists && !ok {
		return State{}
	}
	if exists {
		if _, err := tomlfile.Decode(string(data), &cfg); err != nil { // rule INPUT-01
			r.skipped(file, err)
			return State{}
		}
	}
	if r.o.CodexByConfig {
		var s State
		for id, p := range cfg.Plugins {
			if name := r.nameOf(id); name != "" && (p.Enabled == nil || *p.Enabled) {
				s.Found = append(s.Found, Found{ID: id, Name: name})
			}
		}
		return s
	}
	var s State
	cache := filepath.Join(home, "plugins", "cache")
	markets, err := os.ReadDir(cache)
	if err != nil {
		if !fileio.IsNotExist(err, cache) {
			r.skipped(cache, err)
		}
		return State{}
	}
	for _, m := range markets {
		if !m.IsDir() {
			continue
		}
		marketDir := filepath.Join(cache, m.Name())
		entries, err := os.ReadDir(marketDir)
		if err != nil {
			r.skipped(marketDir, err) // rule INPUT-01
			continue
		}
		for _, p := range entries {
			if !p.IsDir() {
				continue
			}
			id := p.Name() + "@" + m.Name()
			disabled := false
			if c, ok := cfg.Plugins[id]; ok && c.Enabled != nil && !*c.Enabled {
				disabled = true
			}
			if p.Name() == selfName && !disabled {
				pluginDir := filepath.Join(marketDir, p.Name())
				versions, err := os.ReadDir(pluginDir)
				if err != nil {
					r.skipped(pluginDir, err) // rule INPUT-01
				}
				for _, v := range versions {
					if v.IsDir() && samePath(filepath.Join(pluginDir, v.Name()), r.pluginRoot) {
						s.Known = true
					}
				}
			}
			if r.nameOf(id) == "" || disabled {
				continue
			}
			s.Found = append(s.Found, Found{ID: id, Name: p.Name()})
		}
	}
	return s
}
