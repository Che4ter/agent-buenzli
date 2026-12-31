// Package cli routes the buenzli subcommands.
package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/adapter"
	"github.com/Che4ter/agent-buenzli/core/go/docs"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/refresh"
	"github.com/Che4ter/agent-buenzli/core/go/rulecompare"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
)

const usage = "usage: buenzli version | buenzli hook <harness> <event> | buenzli explain <harness> <event> | buenzli setup decline|reset ... | buenzli fetch-rules [options] | buenzli spec-check [--root <dir>] <spec.md>... | buenzli docs inventory [--root <dir>] [--json] | buenzli docs check [--root <dir>] | buenzli docs template --list | <name> | buenzli rules compare --root <dir> [--ref <ref>] [--repo <url>] [--json] | buenzli refresh [--root <dir>]\n"

const explainUsage = `usage: buenzli explain <harness> <event> < payload.json

Reports what the hooks would do for a hook payload, without doing it: the payload fields read, the
project root and how it was found, the stacks detected and why, the hooks that would run in order
with their decisions (digest chosen, rule files matched per path and glob, Credo files and changed
lines, setup items found), and the output budget and what would be cut. It writes no log record
and no state file and runs no tool that writes; it reads Git (rev-parse, diff, ls-files) and Mise
(ls, which). Plain text on stdout, exit 0; exit 2 only for a usage error.

  <harness>  claude | codex
  <event>    session_start | subagent_start | instructions_loaded (claude) | pre_shell | post_edit | post_shell
             (a harness's own name works too: SessionStart, PreToolUse, ...; PostToolUse names
             post_edit and post_shell, so use the neutral name)
  stdin      the JSON payload the harness sends the hook

Example: echo '{"cwd":"/tmp/demo_app","source":"startup"}' | buenzli explain claude session_start
`

// Wiring is the binary plugged together: the tables core looks stack code up in, one field per
// seam. Core imports no stack, so the binary's main builds the Wiring (its wire function) and
// every stack package reaches core through it; nothing is registered in a package variable.
type Wiring struct {
	// Handlers are the hook handlers by the `call` names of dispatch.json.
	Handlers map[string]model.Handler
	// StackDetectors are the stack detectors by the `detect` names of dispatch.json's stacks (and
	// of the resolvers' stacks for `spec-check`).
	StackDetectors map[string]stacks.Detector
	// SetupDetectors are the stacks' setup detectors by the `detect` names of their setup items
	// (the core items' detectors are built into package setup).
	SetupDetectors map[string]setup.Detector
	// Pinners are, by stack, how a project whose buenzli.toml has no `ref` pins its version: how the
	// pin is found, read and moved.
	Pinners map[string]Pinner
	// Since is, by stack, the first release whose playbook has the stack (setup.Options.Since).
	Since map[string]string
	// Inits are the stacks' contributors to `fetch-rules --init`, by stack name.
	Inits map[string]fetchrules.InitFunc
	// Resolvers are the stacks' spec resolvers, each with its stack and detector name.
	Resolvers []speccheck.StackResolver
}

// A Pinner is the one entry of a stack that pins the playbook in a file of its own: the setup check
// reads the pin with it and `refresh` moves it.
type Pinner interface {
	refresh.Mover
	setup.Pinner
}

// SetupOptions are o with the tables of w that the setup check looks stacks up in.
func (w Wiring) SetupOptions(o setup.Options) setup.Options {
	o.Detectors, o.Since, o.Pinners = w.SetupDetectors, w.Since, map[string]setup.Pinner{}
	for stack, p := range w.Pinners {
		o.Pinners[stack] = p
	}
	return o
}

// Main runs one invocation under ctx (the binary's signal context) with w's tables and returns the
// exit code.
func (w Wiring) Main(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		fmt.Fprint(stdout, usage+"\nbuenzli <subcommand> --help prints the help of explain, setup, fetch-rules, spec-check, docs, rules and refresh.\n")
		return 0
	}
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version":
		fmt.Fprintln(stdout, version.String())
		return 0
	case "hook":
		return w.hook(ctx, exeHooksDir, args[1:], stdin, stdout, stderr)
	case "explain":
		return w.explainCmd(ctx, exeHooksDir, args[1:], stdin, stdout, stderr)
	case "setup":
		return setupCmd(ctx, args[1:], w.SetupDetectors, stdout, stderr)
	case "fetch-rules":
		return fetchrules.Options{Inits: w.Inits}.Main(ctx, args[1:], stdout, stderr)
	case "spec-check":
		return speccheck.Options{Stacks: w.StackDetectors, Resolvers: w.Resolvers}.Main(ctx, args[1:], stdout, stderr)
	case "rules":
		return rulecompare.Main(ctx, args[1:], stdout, stderr)
	case "refresh":
		return w.refreshOptions().Main(ctx, args[1:], stdout, stderr)
	case "docs":
		return docs.Options{MaxBytes: setup.MaxFileBytes}.Main(ctx, args[1:], stdout, stderr)
	}
	fmt.Fprint(stderr, usage)
	return 2
}

func (w Wiring) refreshOptions() refresh.Options {
	movers := map[string]refresh.Mover{}
	for stack, p := range w.Pinners {
		movers[stack] = p
	}
	return refresh.Options{Movers: movers}
}

// exeHooksDir is where the hook files sit: <folder of the binary>/../hooks, symlinks resolved.
func exeHooksDir() (string, error) {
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
// hook blocks. hooksDir locates the hook files (exeHooksDir in the binary).
func (w Wiring) hook(ctx context.Context, hooksDir func() (string, error), args []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	harness, kind := "", ""
	if len(args) > 0 {
		harness = args[0]
	}
	if len(args) > 1 {
		kind = args[1]
	}
	defer func() {
		if r := recover(); r != nil { // the hook entry's crash guard: a hook never fails the session
			logFailure(ctx, harness, kind, string(errkind.Panic))
			code = 0
		}
	}()
	h, ok := model.ParseHarness(harness)
	if !ok {
		logFailure(ctx, harness, kind, "unknown harness")
		return 0
	}
	dir, err := hooksDir()
	if err != nil {
		logFailure(ctx, harness, kind, string(errkind.Of(err)))
		return 0
	}
	return adapter.Run(ctx, adapter.Request{Harness: h, Kind: kind, Stdin: stdin, HooksDir: dir, DataDir: adapter.DataDir(h),
		Stdout: stdout, Stderr: stderr, Handlers: w.Handlers, StackDetectors: w.StackDetectors})
}

// logFailure logs a failure before the run; what is an error kind or a fixed reason ("unknown harness").
func logFailure(ctx context.Context, harness, kind, what string) {
	hooklog.Event(ctx, map[string]any{"outcome": "error", "event": kind, "error": what, "stage": "entry"}, harness+"_entry")
}

// explainCmd runs `buenzli explain <harness> <event>`: the report of what the hooks would do for the
// payload on stdin (adapter.Explain, whose run carries a muted logger, so it writes no record).
// Exit 0 whatever the payload; exit 2 only for a usage error.
func (w Wiring) explainCmd(ctx context.Context, hooksDir func() (string, error), args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		fmt.Fprint(stdout, explainUsage)
		return 0
	}
	if len(args) != 2 {
		fmt.Fprint(stderr, explainUsage)
		return 2
	}
	harness, ok := model.ParseHarness(args[0])
	if !ok {
		fmt.Fprintf(stderr, "unknown harness %q (claude or codex)\n%s", args[0], explainUsage)
		return 2
	}
	kind, known := model.ParseEventKind(args[1])
	if !known {
		if kinds := model.HarnessEventKinds(harness, args[1]); len(kinds) > 1 {
			names := make([]string, len(kinds))
			for i, k := range kinds {
				names[i] = string(k)
			}
			fmt.Fprintf(stderr, "%s is %s; name one\n", args[1], strings.Join(names, " or "))
			return 2
		}
		kind, known = model.ParseHarnessEvent(harness, args[1])
	}
	if _, ok := model.HarnessEventOf(kind, harness); !known || !ok {
		fmt.Fprintf(stderr, "%s has no event %q (%s)\n%s", harness, args[1], strings.Join(harnessEventNames(harness), ", "), explainUsage)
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
	adapter.Explain(ctx, adapter.Request{Harness: harness, Kind: string(kind), Stdin: stdin, HooksDir: dir, DataDir: adapter.DataDir(harness),
		Stdout: stdout, Handlers: w.Handlers, StackDetectors: w.StackDetectors})
	return 0
}

func harnessEventNames(harness model.Harness) []string {
	var names []string
	for _, kind := range model.Events() {
		if _, ok := model.HarnessEventOf(kind, harness); ok {
			names = append(names, string(kind))
		}
	}
	return names
}
