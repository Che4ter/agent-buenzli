// Package fetchrules is `buenzli fetch-rules`: the one reader of a project's buenzli.toml and the generator of .claude/rules/ for the stacks
// whose rule files are plain playbook files. Exit codes: 0 ok, 1 drift (--check), 2 config, fetch
// or usage error.
package fetchrules

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/internal/argparse"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

const (
	elixirConfigVersion = 1
)

var hex40 = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

type options struct {
	check        bool
	root         string
	elixirConfig bool
	checkout     string
	sha          string
	help         bool
	init         bool
	stacks       []string // --stack, repeatable (with --init)
}

// usageText is the usage line for these options (80 columns), kept byte-identical with 0.4.0 output.
const usageText = "usage: fetch-rules [-h] [--check] [--root ROOT] [--elixir-config]\n" +
	"                   [--checkout CHECKOUT] [--sha SHA] [--init]\n" +
	"                   [--stack NAME]\n"

const helpText = usageText + `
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

// cliConfig is the argument grammar of fetch-rules: argparse with allow_abbrev=False (kept
// byte-identical with the 0.4.0 argument parser; tests pin it): "--name=value" for every option, a
// following argument that starts with "-" is no value, every unknown argument is reported at
// the end, help stops the parse where it stands.
var cliConfig = argparse.Config{
	Options: []argparse.Option{
		{Names: []string{"-h", "--help"}, Help: true},
		{Names: []string{"--check"}},
		{Names: []string{"--root"}, Value: true},
		{Names: []string{"--elixir-config"}},
		{Names: []string{"--checkout"}, Value: true},
		{Names: []string{"--sha"}, Value: true},
		{Names: []string{"--init"}},
		{Names: []string{"--stack"}, Value: true},
	},
	Equals:        argparse.EqualsAll,
	Unknown:       argparse.UnknownCollect,
	DashIsNoValue: true,
}

// parse reads the options; the error is the text printed after "error: " (kept byte-identical
// with the 0.4.0 argument parser; tests pin it).
func parse(args []string) (options, string) {
	r, err := argparse.Parse(cliConfig, args)
	if err != nil {
		return options{}, usageMessage(err)
	}
	opts := options{help: r.Help, root: ".", stacks: r.Values("--stack")}
	if root, ok := r.Value("--root"); ok {
		opts.root = root
	}
	opts.checkout, _ = r.Value("--checkout")
	opts.sha, _ = r.Value("--sha")
	opts.check = r.Has("--check")
	opts.init = r.Has("--init")
	opts.elixirConfig = r.Has("--elixir-config")
	return opts, ""
}

// usageMessage words a usage error as argparse does.
func usageMessage(err *argparse.Error) string {
	switch err.Kind {
	case argparse.MissingValue:
		return fmt.Sprintf("argument %s: expected one argument", err.OptionNames)
	case argparse.ExplicitValue:
		return fmt.Sprintf("argument %s: ignored explicit argument %s", err.OptionNames, pycompat.ReprString(err.Value))
	case argparse.Unknown:
		return "unrecognized arguments: " + strings.Join(err.Args, " ")
	default:
		// cliConfig has no Once option, so it cannot produce a Repeated error.
		return err.Error()
	}
}

// jsonStr is json.dumps(s, ensure_ascii=False): only the quote, the backslash and the control
// characters are escaped.
func jsonStr(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func jsonList(items []string) string {
	parts := make([]string, len(items))
	for i, s := range items {
		parts[i] = jsonStr(s)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// ElixirConfigJSON is the Elixir part of a validated config as `--elixir-config` prints it:
// the JSON of the config with ", " and ": " separators and no ASCII escaping (kept
// byte-identical with 0.4.0 output).
func ElixirConfigJSON(cfg *projconfig.Config) (string, error) {
	if cfg.Elixir == nil {
		return "", errf("%s: --elixir-config needs \"elixir\" in `stacks`", projconfig.Name)
	}
	otp := "null"
	if cfg.Core && cfg.OTPApp != nil {
		otp = jsonStr(*cfg.OTPApp)
	}
	files := make([]string, len(cfg.Elixir.Files))
	for i, f := range cfg.Elixir.Files {
		house := "null"
		if f.House != nil {
			house = jsonStr(*f.House)
		}
		files[i] = fmt.Sprintf(`{"name": %s, "sources": %s, "paths": %s, "house": %s}`,
			jsonStr(f.Name), jsonList(f.Sources), jsonList(f.Paths), house)
	}
	// The `_set` marks are further keys, so an older :buenzli_elixir reads this version as before.
	house := jsonStr(cfg.Elixir.HouseDir)
	if cfg.Elixir.HouseDirSet {
		house += `, "house_dir_set": true`
	}
	edits := jsonStr(cfg.Elixir.EditsFile)
	if cfg.Elixir.EditsFileSet {
		edits += `, "edits_file_set": true`
	}
	return fmt.Sprintf(`{"version": %d, "otp_app": %s, "house_dir": %s, "edits_file": %s, "files": [%s]}`,
		elixirConfigVersion, otp, house, edits, strings.Join(files, ", ")), nil
}

// Options are the stack parts of `fetch-rules`, built by the binary's wiring (cli.Wiring; core
// imports no stack): Inits are the stacks' contributors to `--init` by stack name, UmbrellaReader
// the Elixir stack's one mix.exs reader for the umbrella warning.
type Options struct {
	Inits          map[string]InitFunc
	UmbrellaReader UmbrellaReader
	Version        string // the version --init pins; "" is this binary's own
}

// Main runs one `fetch-rules` invocation under ctx with o's stack parts; args exclude the subcommand
// name. A cancelled ctx (a signal to the binary) stops a running git as its timeout does.
func (o Options) Main(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return o.mainWith(ctx, projconfig.Load, args, stdout, stderr)
}

// mainWith is Main with buenzli.toml read by load (projconfig.Load in the binary; a test proves through it
// that an unexpected failure is answered, never a crash).
func (o Options) mainWith(ctx context.Context, load func(root string) (*projconfig.Config, error), args []string, stdout, stderr io.Writer) int {
	machine := false
	for _, a := range args {
		if a == "--elixir-config" {
			machine = true
		}
	}
	fail := func(message string) int {
		if machine {
			fmt.Fprintf(stdout, "{\"error\": %s, \"kind\": \"config\"}\n", jsonStr("fetch-rules: "+message))
		} else {
			fmt.Fprintf(stderr, "fetch-rules: %s\n", message)
		}
		return 2
	}
	opts, usageErr := parse(args)
	if opts.help {
		fmt.Fprint(stdout, helpText)
		return 0
	}
	if usageErr != "" {
		if machine {
			return fail(usageErr)
		}
		fmt.Fprintf(stderr, "%sfetch-rules: error: %s\n", usageText, usageErr)
		return 2
	}
	return o.run(ctx, load, opts, stdout, stderr, fail)
}

// errElixirConfig is the refusal of a plain run in a project that lists "elixir".
func errElixirConfig() error {
	return errf("%s lists \"elixir\": run `mix buenzli.rules_sync` (it writes the Elixir and the core rules from the dependency checkout); this script alone delivers the other stacks", projconfig.Name)
}

func (o Options) run(ctx context.Context, load func(root string) (*projconfig.Config, error), opts options, stdout, stderr io.Writer, fail func(string) int) (code int) {
	defer func() { // crash guard, never a traceback: exit 2 is "could not do it", 1 is drift
		if r := recover(); r != nil {
			code = fail(fmt.Sprintf("unexpected %s: %v", errkind.Panic, r))
		}
	}()
	failErr := func(err error) int { // an uncaught failure is "unexpected <Name>: <text>"
		if text, ok := unexpectedText(err); ok {
			return fail(text)
		}
		return fail(err.Error())
	}
	root, err := filepath.Abs(opts.root)
	if err != nil {
		return fail(fmt.Sprintf("unexpected %s: %v", errkind.Of(err), err))
	}
	if len(opts.stacks) > 0 && !opts.init {
		return fail("--stack is used only with --init")
	}
	if opts.init {
		if opts.check || opts.elixirConfig || opts.checkout != "" || opts.sha != "" {
			return fail("--init takes no other option than --root and --stack")
		}
		return runInit(ctx, o.Inits, cmp.Or(o.Version, version.String()), root, opts.stacks, stdout, fail)
	}
	if opts.elixirConfig {
		if opts.check || opts.checkout != "" || opts.sha != "" {
			return fail("--elixir-config takes no --check, --checkout or --sha")
		}
		cfg, err := load(root)
		if err != nil {
			return failErr(err)
		}
		text, err := ElixirConfigJSON(cfg)
		if err != nil {
			return fail(err.Error())
		}
		fmt.Fprintln(stdout, text)
		return 0
	}
	if (opts.checkout != "") != (opts.sha != "") {
		return fail("--checkout and --sha go together (Elixir mode, run by `mix buenzli.rules_sync`)")
	}
	cfg, err := load(root)
	if err != nil {
		return failErr(err)
	}
	elixir := cfg.Elixir != nil
	if opts.checkout != "" {
		if !elixir {
			return fail(fmt.Sprintf("--checkout and --sha are Elixir mode and need \"elixir\" in `stacks` of %s", projconfig.Name))
		}
		if !hex40.MatchString(opts.sha) {
			return fail(fmt.Sprintf("--sha must be the full 40-character sha that mix.lock pins, got %s", pycompat.ReprString(opts.sha)))
		}
	} else if elixir {
		return fail(errElixirConfig().Error())
	}
	code, err = o.generate(ctx, root, cfg, opts, stdout, stderr)
	if err != nil {
		return failErr(err)
	}
	return code
}
