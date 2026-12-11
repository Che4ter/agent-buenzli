// Package oldplugins tells whether a 0.4 plugin (the two plugins agent-buenzli replaced) is still
// installed next to agent-buenzli (ADR 0007). While one is, every agent-buenzli hook stays silent
// except one line on session start that names the old plugin and how to remove it, so no session
// runs both generations.
//
// Where the install state is (read on 2026-12-08 from a temp CLAUDE_CONFIG_DIR with Claude Code
// 2.1.339 `claude plugin install`, user, project and local scope):
//
//	Claude: $CLAUDE_CONFIG_DIR/plugins/installed_plugins.json (default ~/.claude), JSON
//	  {"version": 2, "plugins": {"<name>@<marketplace>": [
//	     {"scope": "user"|"project"|"local", "projectPath": "<project root>" (not for user), ...}]}}
//	  one array entry per install of that plugin. A user-scope install counts everywhere; a project
//	  or local one only when its projectPath is this project's root (0.4 installs used --scope
//	  project), so an install for project A does not silence project B.
//	Disabled: `claude plugin disable <id> [--scope S]` (observed the same day) writes
//	  {"enabledPlugins": {"<id>": false}} into the settings file of the scope and leaves the
//	  installed_plugins.json entry: user $CLAUDE_CONFIG_DIR/settings.json, project
//	  <project>/.claude/settings.json, local <project>/.claude/settings.local.json. An old plugin
//	  counts only when it is not set to false there; the first of local, project, user settings of
//	  this project that names the id decides, none means enabled. An unreadable settings file makes
//	  that plugin not count (empty rather than a wrong silence, rule INPUT-01). Scope "managed" is
//	  counted everywhere but was never observed (assumed, no managed install was made).
//	Codex: $CODEX_HOME/config.toml (default ~/.codex), a table [plugins."<name>@<marketplace>"]
//	  with enabled = true|false (an absent key counts as enabled; false: the plugin does not run).
//
// Any read problem gives an empty list and one log line naming the file that was skipped (fail
// open, rule INPUT-01: a state file the binary cannot read never silences the hooks). A file that does
// not exist is the normal case and is not logged.
package oldplugins

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/plugins"
)

// oldNames are the names of the two retired 0.4 plugins.
var oldNames = []string{"buenzli-core", "buenzli-elixir"}

// Found is one installed old plugin.
type Found = plugins.Found

// Find returns the old plugins installed for projectRoot, sorted by id then scope. The state is
// read by package plugins (the self-check Known is ignored here: an old plugin in any state
// silences, and none of the golden states lists agent-buenzli); a Codex plugin counts by its
// config.toml table, not by the cache folder.
func Find(ctx context.Context, harness model.Harness, projectRoot string) []Found {
	return plugins.ReadWith(ctx, plugins.Options{Event: "old_plugins", Hook: "oldplugins", CodexByConfig: true},
		harness, projectRoot, "", oldNames).Found
}

// NoticeFor is the one line the session-start hook prints for the old plugins found (Find), "" when
// none is.
func NoticeFor(harness model.Harness, found []Found) string {
	if len(found) == 0 {
		return ""
	}
	var names, cmds []string
	for _, f := range found {
		if !slices.Contains(names, f.Name) {
			names = append(names, f.Name)
		}
		cmds = append(cmds, removeCommand(harness, f))
	}
	list := strings.Join(names, " and ")
	return fmt.Sprintf("agent-buenzli is installed next to %s; remove %s with: %s", list, list, strings.Join(cmds, "; "))
}

func removeCommand(harness model.Harness, f Found) string {
	if harness == model.Codex {
		return "codex plugin remove " + f.ID // verified against a real Codex: removes the cache and the config entry
	}
	return fmt.Sprintf("claude plugin uninstall %s --scope %s", f.ID, f.Scope)
}
