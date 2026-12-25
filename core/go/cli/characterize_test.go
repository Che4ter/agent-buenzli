package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/docs"
	"github.com/Che4ter/agent-buenzli/core/go/rulecompare"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
)

// The characterization of the five argument parsers (fetch-rules, spec-check, docs, rules compare,
// setup): the exact stdout, stderr and exit code of each subcommand for an unknown option, a missing
// value, `--x=` with an empty value, `--flag=v` on a boolean, a repeated option, a single-dash
// `-root`, an interspersed positional, `-h` and `--help=x`. The cases pin the parsers' behaviour,
// differences between the subcommands included; their expectations do not change.

// fetchUsage and fetchHelp are copies of fetch-rules' usage and help text (kept byte-identical with
// 0.4.0 output).
const fetchUsage = "usage: fetch-rules [-h] [--check] [--root ROOT] [--elixir-config]\n" +
	"                   [--checkout CHECKOUT] [--sha SHA] [--init]\n" +
	"                   [--stack NAME]\n"

const fetchHelp = fetchUsage + `
fetch-rules: write .claude/rules/ from the agent-buenzli playbook.

options:
  -h, --help            show this help message and exit
  --check               exit 1 when a generated file is missing, changed or
                        stale
  --root ROOT           project root (default: the current directory)
  --elixir-config       print the validated Elixir config as JSON for ` + "`mix\n" +
	"                        buenzli.rules_sync`" + ` (machine mode)
  --checkout CHECKOUT   Elixir mode: the dependency checkout of the playbook
                        (with --sha)
  --sha SHA             Elixir mode: the sha mix.lock pins; HEAD of --checkout
                        must be it
  --init                write a first buenzli.toml for the stacks found at
                        --root, or a core-only one (never overwrites; takes
                        no other option than --root and --stack)
  --stack NAME          with --init: also list this stack (repeatable)
`

// charCase is one invocation: args after the binary name ("<T>" stands for the case's working
// folder) and the expected exit code, stdout and stderr (the working folder printed as "<T>", the
// usage and help texts as the tokens of charTokens).
type charCase struct {
	name           string
	args           []string
	code           int
	stdout, stderr string
}

// charTokens are the long texts the expectations name by token.
var charTokens = []struct{ token, text string }{
	{"<FETCH_HELP>", fetchHelp},
	{"<FETCH_USAGE>", fetchUsage},
	{"<SPEC_USAGE>", speccheck.Usage()},
	{"<DOCS_USAGE>", docs.Usage()},
	{"<RULES_USAGE>", rulecompare.Usage},
	{"<SETUP_USAGE>", setupUsage},
}

// runChar runs each case through Main in its own working folder: an empty temp folder with a
// broken buenzli.toml in its subfolder bad/ (for the rules compare cases), no plugin data folder in
// the environment and no playbook checkout.
func runChar(t *testing.T, cases []charCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range []string{"CLAUDE_PLUGIN_DATA", "PLUGIN_DATA", "BUENZLI_CHECKOUT"} {
				t.Setenv(k, "")
			}
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(dir, "bad"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "bad", "buenzli.toml"), []byte("stacks = [\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Chdir(dir)
			args := make([]string, len(tc.args))
			for i, a := range tc.args {
				args[i] = strings.ReplaceAll(a, "<T>", dir)
			}
			var out, errb bytes.Buffer
			code := Wiring{}.Main(t.Context(), args, strings.NewReader(""), &out, &errb)
			norm := func(s string) string {
				s = strings.ReplaceAll(s, dir, "<T>")
				for _, tok := range charTokens {
					s = strings.ReplaceAll(s, tok.text, tok.token)
				}
				return s
			}
			gotOut, gotErr := norm(out.String()), norm(errb.String())
			if code != tc.code || gotOut != tc.stdout || gotErr != tc.stderr {
				t.Errorf("%q:\ngot  code %d, stdout %q, stderr %q\nwant code %d, stdout %q, stderr %q",
					tc.args, code, gotOut, gotErr, tc.code, tc.stdout, tc.stderr)
			}
		})
	}
}

func TestCharacterizeFetchRules(t *testing.T) {
	runChar(t, []charCase{
		{name: "unknown option", args: []string{"fetch-rules", "--bogus"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: unrecognized arguments: --bogus\n"},
		{name: "unknown options and positionals are collected", args: []string{"fetch-rules", "--bogus", "x", "--check", "y"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: unrecognized arguments: --bogus x y\n"},
		{name: "missing value at the end", args: []string{"fetch-rules", "--root"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: argument --root: expected one argument\n"},
		{name: "missing value before an option", args: []string{"fetch-rules", "--root", "--check"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: argument --root: expected one argument\n"},
		{name: "a lone dash is a value", args: []string{"fetch-rules", "--root", "-", "--stack", "x"}, code: 2, stderr: "fetch-rules: --stack is used only with --init\n"},
		{name: "empty value", args: []string{"fetch-rules", "--root=", "--stack", "x"}, code: 2, stderr: "fetch-rules: --stack is used only with --init\n"},
		{name: "equals value", args: []string{"fetch-rules", "--stack=x"}, code: 2, stderr: "fetch-rules: --stack is used only with --init\n"},
		{name: "boolean with a value", args: []string{"fetch-rules", "--check=v"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: argument --check: ignored explicit argument 'v'\n"},
		{name: "boolean with an empty value", args: []string{"fetch-rules", "--check="}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: argument --check: ignored explicit argument ''\n"},
		{name: "boolean with a value then an unknown option", args: []string{"fetch-rules", "--bogus", "--init=v"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: argument --init: ignored explicit argument 'v'\n"},
		{name: "repeated value, the last wins", args: []string{"fetch-rules", "--root", "nowhere", "--root", "<T>"}, code: 2, stderr: "fetch-rules: buenzli.toml not found under <T>\n"},
		{name: "repeated boolean", args: []string{"fetch-rules", "--check", "--check", "--stack", "x"}, code: 2, stderr: "fetch-rules: --stack is used only with --init\n"},
		{name: "single-dash option", args: []string{"fetch-rules", "-root", "x"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: unrecognized arguments: -root x\n"},
		{name: "interspersed positional", args: []string{"fetch-rules", "pos", "--stack", "x"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: unrecognized arguments: pos\n"},
		{name: "double dash", args: []string{"fetch-rules", "--"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: unrecognized arguments: --\n"},
		{name: "-h", args: []string{"fetch-rules", "-h"}, code: 0, stdout: "<FETCH_HELP>"},
		{name: "-h after an unknown option", args: []string{"fetch-rules", "--bogus", "-h"}, code: 0, stdout: "<FETCH_HELP>"},
		{name: "-h after a boolean with a value", args: []string{"fetch-rules", "--check=v", "-h"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: argument --check: ignored explicit argument 'v'\n"},
		{name: "-h as a value", args: []string{"fetch-rules", "--root", "-h"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: argument --root: expected one argument\n"},
		{name: "--help=x", args: []string{"fetch-rules", "--help=x"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: argument -h/--help: ignored explicit argument 'x'\n"},
		{name: "-h=x", args: []string{"fetch-rules", "-h=x"}, code: 2, stderr: "<FETCH_USAGE>fetch-rules: error: unrecognized arguments: -h=x\n"},
		{name: "machine mode usage error", args: []string{"fetch-rules", "--elixir-config", "--bogus"}, code: 2, stdout: "{\"error\": \"fetch-rules: unrecognized arguments: --bogus\", \"kind\": \"config\"}\n"},
		{name: "machine mode missing value", args: []string{"fetch-rules", "--sha", "--elixir-config"}, code: 2, stdout: "{\"error\": \"fetch-rules: argument --sha: expected one argument\", \"kind\": \"config\"}\n"},
	})
}

func TestCharacterizeSpecCheck(t *testing.T) {
	runChar(t, []charCase{
		{name: "unknown option", args: []string{"spec-check", "--bogus"}, code: 2, stderr: "buenzli spec-check: unknown option --bogus\n<SPEC_USAGE>"},
		{name: "missing --root value", args: []string{"spec-check", "--root"}, code: 2, stderr: "buenzli spec-check: --root needs a folder\n<SPEC_USAGE>"},
		{name: "missing --plan value", args: []string{"spec-check", "--plan"}, code: 2, stderr: "buenzli spec-check: --plan needs a plan file\n<SPEC_USAGE>"},
		{name: "an option is a value", args: []string{"spec-check", "--root", "--staged"}, code: 2, stderr: "buenzli spec-check: no paths given (use --staged or list spec files)\n<SPEC_USAGE>"},
		{name: "empty value", args: []string{"spec-check", "--root=", "missing.md"}, code: 2, stderr: "buenzli spec-check: no such spec: missing.md\n<SPEC_USAGE>"},
		{name: "boolean with a value", args: []string{"spec-check", "--staged=x"}, code: 2, stderr: "buenzli spec-check: unknown option --staged=x\n<SPEC_USAGE>"},
		{name: "repeated --plan", args: []string{"spec-check", "--plan", "a.md", "--plan", "b.md"}, code: 2, stderr: "buenzli spec-check: --plan takes one plan\n<SPEC_USAGE>"},
		{name: "repeated --plan=", args: []string{"spec-check", "--plan=a.md", "--plan=b.md"}, code: 2, stderr: "buenzli spec-check: --plan takes one plan\n<SPEC_USAGE>"},
		{name: "repeated --root, the last wins", args: []string{"spec-check", "--root", "nowhere", "--root", "<T>", "x.md"}, code: 2, stderr: "buenzli spec-check: no such spec: x.md\n<SPEC_USAGE>"},
		{name: "repeated --staged", args: []string{"spec-check", "--staged", "--staged", "x.md"}, code: 2, stderr: "buenzli spec-check: --staged takes no spec and no --plan\n<SPEC_USAGE>"},
		{name: "single-dash option", args: []string{"spec-check", "-root", "x"}, code: 2, stderr: "buenzli spec-check: unknown option -root\n<SPEC_USAGE>"},
		{name: "a lone dash is a spec", args: []string{"spec-check", "-"}, code: 2, stderr: "buenzli spec-check: no such spec: -\n<SPEC_USAGE>"},
		{name: "interspersed positional", args: []string{"spec-check", "a.md", "--root", "<T>", "b.md"}, code: 2, stderr: "buenzli spec-check: no such spec: a.md\n<SPEC_USAGE>"},
		{name: "-h", args: []string{"spec-check", "-h"}, code: 0, stdout: "<SPEC_USAGE>"},
		{name: "-h after an unknown option", args: []string{"spec-check", "--bogus", "-h"}, code: 0, stdout: "<SPEC_USAGE>"},
		{name: "-h as a value", args: []string{"spec-check", "--root", "-h"}, code: 0, stdout: "<SPEC_USAGE>"},
		{name: "--help=x", args: []string{"spec-check", "--help=x"}, code: 2, stderr: "buenzli spec-check: unknown option --help=x\n<SPEC_USAGE>"},
	})
}

func TestCharacterizeDocs(t *testing.T) {
	runChar(t, []charCase{
		{name: "no subcommand", args: []string{"docs"}, code: 2, stderr: "buenzli docs: no subcommand\n<DOCS_USAGE>"},
		{name: "unknown subcommand", args: []string{"docs", "bogus"}, code: 2, stderr: "buenzli docs: unknown subcommand bogus\n<DOCS_USAGE>"},
		{name: "unknown option", args: []string{"docs", "check", "--bogus"}, code: 2, stderr: "buenzli docs: unknown argument --bogus\n<DOCS_USAGE>"},
		{name: "missing value", args: []string{"docs", "check", "--root"}, code: 2, stderr: "buenzli docs: --root needs a folder\n<DOCS_USAGE>"},
		{name: "an option is a value", args: []string{"docs", "check", "--root", "--json", "--bogus"}, code: 2, stderr: "buenzli docs: unknown argument --bogus\n<DOCS_USAGE>"},
		{name: "empty value", args: []string{"docs", "check", "--root="}, code: 1, stdout: "docs/README.md:0: index_missing: no docs index: every current doc is listed in docs/README.md\n"},
		{name: "--json on check", args: []string{"docs", "check", "--json"}, code: 2, stderr: "buenzli docs: unknown argument --json\n<DOCS_USAGE>"},
		{name: "boolean with a value", args: []string{"docs", "inventory", "--json=x"}, code: 2, stderr: "buenzli docs: unknown argument --json=x\n<DOCS_USAGE>"},
		{name: "repeated --root, the last wins", args: []string{"docs", "check", "--root", "nowhere", "--root", "<T>"}, code: 1, stdout: "docs/README.md:0: index_missing: no docs index: every current doc is listed in docs/README.md\n"},
		{name: "repeated --json", args: []string{"docs", "inventory", "--json", "--json", "--bogus"}, code: 2, stderr: "buenzli docs: unknown argument --bogus\n<DOCS_USAGE>"},
		{name: "single-dash option", args: []string{"docs", "check", "-root", "x"}, code: 2, stderr: "buenzli docs: unknown argument -root\n<DOCS_USAGE>"},
		{name: "interspersed positional", args: []string{"docs", "inventory", "--root", "<T>", "pos"}, code: 2, stderr: "buenzli docs: unknown argument pos\n<DOCS_USAGE>"},
		{name: "-h", args: []string{"docs", "check", "-h"}, code: 0, stdout: "<DOCS_USAGE>"},
		{name: "-h first", args: []string{"docs", "-h"}, code: 0, stdout: "<DOCS_USAGE>"},
		{name: "help first", args: []string{"docs", "help"}, code: 0, stdout: "<DOCS_USAGE>"},
		{name: "-h after an unknown option", args: []string{"docs", "check", "--bogus", "-h"}, code: 0, stdout: "<DOCS_USAGE>"},
		{name: "-h as a value", args: []string{"docs", "check", "--root", "-h"}, code: 0, stdout: "<DOCS_USAGE>"},
		{name: "-h after an unknown subcommand", args: []string{"docs", "bogus", "-h"}, code: 0, stdout: "<DOCS_USAGE>"},
		{name: "--help=x", args: []string{"docs", "check", "--help=x"}, code: 2, stderr: "buenzli docs: unknown argument --help=x\n<DOCS_USAGE>"},
		{name: "template with two arguments", args: []string{"docs", "template", "--list", "x"}, code: 2, stderr: "buenzli docs: template takes --list or one template name\n<DOCS_USAGE>"},
		{name: "template -h", args: []string{"docs", "template", "-h"}, code: 0, stdout: "<DOCS_USAGE>"},
		{name: "template unknown", args: []string{"docs", "template", "--bogus"}, code: 2, stderr: "buenzli docs: unknown template --bogus (buenzli docs template --list)\n<DOCS_USAGE>"},
	})
}

func TestCharacterizeRulesCompare(t *testing.T) {
	runChar(t, []charCase{
		{name: "no subcommand", args: []string{"rules"}, code: 2, stderr: "<RULES_USAGE>"},
		{name: "unknown subcommand", args: []string{"rules", "bogus"}, code: 2, stderr: "<RULES_USAGE>"},
		{name: "-h before the subcommand", args: []string{"rules", "-h"}, code: 0, stdout: "<RULES_USAGE>"},
		{name: "--help before the subcommand", args: []string{"rules", "--help"}, code: 0, stdout: "<RULES_USAGE>"},
		{name: "unknown option", args: []string{"rules", "compare", "--bogus"}, code: 2, stderr: "unknown argument \"--bogus\"\n<RULES_USAGE>"},
		{name: "missing value", args: []string{"rules", "compare", "--root"}, code: 2, stderr: "--root needs a value\n<RULES_USAGE>"},
		{name: "empty value", args: []string{"rules", "compare", "--root", ""}, code: 2, stderr: "--root needs a value\n<RULES_USAGE>"},
		{name: "equals form", args: []string{"rules", "compare", "--root=x"}, code: 2, stderr: "unknown argument \"--root=x\"\n<RULES_USAGE>"},
		{name: "an option is a value", args: []string{"rules", "compare", "--ref", "--json"}, code: 2, stderr: "--root is required\n<RULES_USAGE>"},
		{name: "boolean with a value", args: []string{"rules", "compare", "--json=x"}, code: 2, stderr: "unknown argument \"--json=x\"\n<RULES_USAGE>"},
		{name: "no --root", args: []string{"rules", "compare", "--json", "--json", "--ref", "a", "--ref", "b"}, code: 2, stderr: "--root is required\n<RULES_USAGE>"},
		{name: "repeated --root, the last wins", args: []string{"rules", "compare", "--root", "nowhere", "--root", "<T>/bad"}, code: 2, stderr: "rules compare: buenzli.toml: toml: line 1 (last key \"stacks\"): unexpected EOF; expected value\n"},
		{name: "single-dash option", args: []string{"rules", "compare", "-root", "x"}, code: 2, stderr: "unknown argument \"-root\"\n<RULES_USAGE>"},
		{name: "interspersed positional", args: []string{"rules", "compare", "--root", "<T>", "pos"}, code: 2, stderr: "unknown argument \"pos\"\n<RULES_USAGE>"},
		{name: "-h", args: []string{"rules", "compare", "-h"}, code: 0, stdout: "<RULES_USAGE>"},
		{name: "-h after an unknown option", args: []string{"rules", "compare", "--bogus", "-h"}, code: 2, stderr: "unknown argument \"--bogus\"\n<RULES_USAGE>"},
		{name: "-h before an unknown option", args: []string{"rules", "compare", "-h", "--bogus"}, code: 0, stdout: "<RULES_USAGE>"},
		{name: "--help=x", args: []string{"rules", "compare", "--help=x"}, code: 2, stderr: "unknown argument \"--help=x\"\n<RULES_USAGE>"},
	})
}

func TestCharacterizeSetup(t *testing.T) {
	runChar(t, []charCase{
		{name: "no verb", args: []string{"setup"}, code: 2, stderr: "<SETUP_USAGE>"},
		{name: "unknown verb", args: []string{"setup", "bogus"}, code: 2, stderr: "<SETUP_USAGE>"},
		{name: "unknown option", args: []string{"setup", "decline", "--bogus", "--data-dir", "<T>"}, code: 2, stderr: "\"--bogus\" is not an item id like core.superpowers\n"},
		{name: "missing value", args: []string{"setup", "decline", "core.a", "--root"}, code: 2, stderr: "--root needs a value\n<SETUP_USAGE>\n"},
		{name: "missing --data-dir value", args: []string{"setup", "decline", "core.a", "--data-dir"}, code: 2, stderr: "--data-dir needs a value\n<SETUP_USAGE>\n"},
		{name: "an option is a value", args: []string{"setup", "decline", "core.a", "--root", "--data-dir"}, code: 2, stderr: "--root must be an absolute path, got \"--data-dir\"\n"},
		{name: "equals form is a positional", args: []string{"setup", "decline", "core.a", "--root=/x", "--data-dir", "<T>"}, code: 2, stderr: "decline takes exactly one item\n<SETUP_USAGE>\n"},
		{name: "empty equals form", args: []string{"setup", "decline", "--root=", "--data-dir", "<T>"}, code: 2, stderr: "\"--root=\" is not an item id like core.superpowers\n"},
		{name: "--help=x is a positional", args: []string{"setup", "decline", "--help=x", "--data-dir", "<T>"}, code: 2, stderr: "\"--help=x\" is not an item id like core.superpowers\n"},
		{name: "repeated --root, the last wins", args: []string{"setup", "decline", "core.a", "--root", "<T>/x", "--root", "<T>/y", "--data-dir", "<T>"}, code: 0, stdout: "declined core.a for <T>/y\n"},
		{name: "single-dash option", args: []string{"setup", "decline", "-root", "/x", "--data-dir", "<T>"}, code: 2, stderr: "decline takes exactly one item\n<SETUP_USAGE>\n"},
		{name: "interspersed positional", args: []string{"setup", "decline", "--data-dir", "<T>", "core.a"}, code: 0, stdout: "declined core.a on this machine\n"},
		{name: "no data folder", args: []string{"setup", "decline", "core.a"}, code: 0, stdout: "declined core.a on this machine (kept in " + filepath.Join("<T>", ".claude", "buenzli-setup-declines") + "; add it to .gitignore)\n"},
		{name: "-h", args: []string{"setup", "decline", "-h"}, code: 0, stdout: "<SETUP_USAGE>"},
		{name: "-h as the verb", args: []string{"setup", "-h"}, code: 0, stdout: "<SETUP_USAGE>"},
		{name: "--help as the verb", args: []string{"setup", "--help"}, code: 0, stdout: "<SETUP_USAGE>"},
		{name: "-h after an unknown verb", args: []string{"setup", "bogus", "-h"}, code: 0, stdout: "<SETUP_USAGE>"},
		{name: "-h as a value", args: []string{"setup", "decline", "core.a", "--root", "-h", "--data-dir", "<T>"}, code: 2, stderr: "--root must be an absolute path, got \"-h\"\n"},
	})
}

// Follow-up cases, pinned against the binary of the commit before the shared parser: an empty
// --plan counts as not given, the --plan repeat is found in order before a later error, and
// rules compare has no "--root=" form.
func TestCharacterizeFollowUp(t *testing.T) {
	runChar(t, []charCase{
		{name: "spec-check empty --plan= then a plan", args: []string{"spec-check", "--plan=", "--plan", "b.md"}, code: 2, stderr: "buenzli spec-check: no such plan: b.md\n<SPEC_USAGE>"},
		{name: "spec-check empty --plan then a plan", args: []string{"spec-check", "--plan", "", "--plan", "b.md"}, code: 2, stderr: "buenzli spec-check: no such plan: b.md\n<SPEC_USAGE>"},
		{name: "spec-check a plan then an empty --plan", args: []string{"spec-check", "--plan", "a.md", "--plan", ""}, code: 2, stderr: "buenzli spec-check: --plan takes one plan\n<SPEC_USAGE>"},
		{name: "spec-check repeat before an unknown option", args: []string{"spec-check", "--plan", "a.md", "--plan", "b.md", "--bogus"}, code: 2, stderr: "buenzli spec-check: --plan takes one plan\n<SPEC_USAGE>"},
		{name: "spec-check repeat before a missing value", args: []string{"spec-check", "--plan", "a.md", "--plan", "b.md", "--root"}, code: 2, stderr: "buenzli spec-check: --plan takes one plan\n<SPEC_USAGE>"},
		{name: "rules compare --root=", args: []string{"rules", "compare", "--root="}, code: 2, stderr: "unknown argument \"--root=\"\n<RULES_USAGE>"},
	})
}
