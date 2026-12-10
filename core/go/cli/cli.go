// Package cli routes the buenzli subcommands.
package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/adapter"
	"github.com/Che4ter/agent-buenzli/core/go/docs"
	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/instlog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/rulecompare"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
)

// Version is set at build time (-X); never read from a file at run time.
var Version = "0.0.0-dev"

// The two logs stamp every record with the binary version but cannot import cli: hand it over at
// start (-X sets Version at link time, before any init runs).
func init() {
	hooklog.Version = Version
	instlog.Version = Version
	fetchrules.Version = Version
}

const usage = "usage: buenzli version | buenzli hook <harness> <event> | buenzli explain <harness> <event> | buenzli setup decline|reset ... | buenzli fetch-rules [options] | buenzli spec-check [--root <dir>] <spec.md>... | buenzli docs inventory [--root <dir>] [--json] | buenzli docs check [--root <dir>] | buenzli docs template --list | <name> | buenzli rules compare --root <dir> [--ref <ref>] [--repo <url>] [--json]\n"

const explainUsage = `usage: buenzli explain <harness> <event> < payload.json

Reports what the hooks would do for a hook payload, without doing it: the payload fields read, the
project root and how it was found, the stacks detected and why, the hooks that would run in order
with their decisions (digest chosen, rule files matched per path and glob, Credo files and changed
lines, setup items found), and the output budget and what would be cut. It writes no log record
and no state file and runs no tool that writes; it reads Git (rev-parse, diff, ls-files) and Mise
(ls, which). Plain text on stdout, exit 0; exit 2 only for a usage error.

  <harness>  claude | codex
  <event>    session_start | subagent_start | instructions_loaded (claude) | pre_shell | post_edit | post_shell
  stdin      the JSON payload the harness sends the hook

Example: echo '{"cwd":"/tmp/demo_app","source":"startup"}' | buenzli explain claude session_start
`

// Main runs one invocation and returns the exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		fmt.Fprint(stdout, usage+"\nbuenzli <subcommand> --help prints the help of explain, setup, fetch-rules, spec-check, docs and rules.\n")
		return 0
	}
	if len(args) > 0 && args[0] == "version" {
		fmt.Fprintln(stdout, Version)
		return 0
	}
	if len(args) > 0 && args[0] == "hook" {
		return hook(args[1:], stdin, stdout, stderr)
	}
	if len(args) > 0 && args[0] == "explain" {
		return explainCmd(args[1:], stdin, stdout, stderr)
	}
	if len(args) > 0 && args[0] == "setup" {
		return setupCmd(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "fetch-rules" {
		return fetchrules.Main(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "spec-check" {
		return speccheck.Main(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "rules" {
		return rulecompare.Main(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "docs" {
		return docs.Main(args[1:], stdout, stderr, setup.MaxFiles, setup.MaxFileBytes)
	}
	fmt.Fprint(stderr, usage)
	return 2
}

// hooksDir is where the hook files sit: <folder of the binary>/../hooks, symlinks resolved.
var hooksDir = func() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Join(filepath.Dir(exe), "..", "hooks"), nil
}

// hook runs `buenzli hook <harness> <event>`: the payload on stdin, the response on stdout. It
// never fails the session: exit 0 on every own error (adapter.Run logs a failure inside the run
// as stage "adapter"); a failure before the run logs stage "entry"; exit 2 only when a post_edit
// hook blocks.
func hook(args []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	harness, kind := "", ""
	if len(args) > 0 {
		harness = args[0]
	}
	if len(args) > 1 {
		kind = args[1]
	}
	defer func() {
		if r := recover(); r != nil {
			logFailure(harness, kind, fmt.Sprintf("%T", r))
			code = 0
		}
	}()
	if !slices.Contains(model.Harnesses, harness) {
		logFailure(harness, kind, "unknown harness")
		return 0
	}
	dir, err := hooksDir()
	if err != nil {
		logFailure(harness, kind, fmt.Sprintf("%T", err))
		return 0
	}
	return adapter.Run(harness, kind, stdin, dir, adapter.DataDir(harness), stdout, stderr)
}

func logFailure(harness, kind, name string) {
	hooklog.Event(map[string]any{"outcome": "error", "event": kind, "error": name, "stage": "entry"}, harness+"_entry")
}

// explainCmd runs `buenzli explain <harness> <event>`: the report of what the hooks would do for the
// payload on stdin (adapter.Explain). The logs are muted for the whole run, so it writes no record.
// Exit 0 whatever the payload; exit 2 only for a usage error.
func explainCmd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		fmt.Fprint(stdout, explainUsage)
		return 0
	}
	if len(args) != 2 {
		fmt.Fprint(stderr, explainUsage)
		return 2
	}
	harness, kind := args[0], args[1]
	if !slices.Contains(model.Harnesses, harness) {
		fmt.Fprintf(stderr, "unknown harness %q (claude or codex)\n%s", harness, explainUsage)
		return 2
	}
	if _, ok := model.HarnessEvents[kind][harness]; !ok {
		fmt.Fprintf(stderr, "%s has no event %q (%s)\n%s", harness, kind, strings.Join(harnessEventNames(harness), ", "), explainUsage)
		return 2
	}
	if f, ok := stdin.(*os.File); ok {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			fmt.Fprintf(stderr, "explain reads the payload from stdin: pipe the JSON in\n%s", explainUsage)
			return 2
		}
	}
	dir, err := hooksDir()
	if err != nil {
		dir = ""
	}
	prev := hooklog.Muted
	hooklog.Muted = true
	defer func() { hooklog.Muted = prev }()
	adapter.Explain(harness, kind, stdin, dir, adapter.DataDir(harness), stdout)
	return 0
}

func harnessEventNames(harness string) []string {
	var names []string
	for _, kind := range model.Events {
		if _, ok := model.HarnessEvents[kind][harness]; ok {
			names = append(names, kind)
		}
	}
	return names
}
