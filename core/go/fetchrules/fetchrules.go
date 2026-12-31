// Package fetchrules is `buenzli fetch-rules`: the one reader of a project's buenzli.toml and the one
// generator of .claude/rules/. Exit codes: 0 ok, 1 drift (--check), 2 config, fetch or usage error.
package fetchrules

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/elixirlist"
	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/internal/argparse"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/Che4ter/agent-buenzli/core/go/rulerequest"
)

type options struct {
	check   bool
	root    string
	help    bool
	needs   bool
	convert bool
	request string
	init    bool
	stacks  []string // --stack, repeatable (with --init)
}

// usageText is the usage line for these options (80 columns).
const usageText = "usage: fetch-rules [-h] [--check] [--root ROOT] [--needs]\n" +
	"                   [--request FILE] [--convert] [--init] [--stack NAME]\n"

const helpText = usageText + `
fetch-rules: write .claude/rules/ from the agent-buenzli playbook.

options:
  -h, --help            show this help message and exit
  --check               exit 1 when a generated file is missing, changed or
                        stale
  --root ROOT           project root (default: the current directory)
  --needs               print as JSON what the config of an Elixir project
                        needs in the file of --request
  --request FILE        what ` + "`mix buenzli.rules_sync`" + ` knows about the Elixir
                        project, as JSON; writes every rule file, the
                        Elixir ones too
  --convert             with --needs or --request: for a buenzli.toml that
                        still lists the Elixir files; rewrites it and writes
                        no rule file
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
		{Names: []string{"--needs"}},
		{Names: []string{"--request"}, Value: true},
		{Names: []string{"--convert"}},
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
	opts.check = r.Has("--check")
	opts.needs = r.Has("--needs")
	opts.convert = r.Has("--convert")
	opts.request, _ = r.Value("--request")
	opts.init = r.Has("--init")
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

// needsVersion is the version of the JSON that --needs prints.
const needsVersion = 1

// needs is the answer of --needs: what the package has to look up for this config before it makes
// its request.
type needs struct {
	Version  int      `json:"version"`
	Packages []string `json:"packages"` // whose texts the config takes
	// EditsFile is the file with the edits of upstream texts; EditsFileSet is whether the config
	// names it, and then it has to exist.
	EditsFile    string   `json:"edits_file"`
	EditsFileSet bool     `json:"edits_file_set"`
	Lists        []string `json:"lists"` // the shorthands the config uses
}

// needsOf returns what cfg, which lists "elixir", needs.
func needsOf(cfg *projconfig.Config) needs {
	n := needs{Version: needsVersion, Packages: []string{}, Lists: []string{}, EditsFile: cfg.Elixir.EditsFile, EditsFileSet: cfg.Elixir.EditsFileSet}
	for _, name := range cfg.OverrideNames {
		o := cfg.Overrides[name]
		if o.Skip {
			continue
		}
		for _, source := range o.Upstream {
			pkg, _, _ := strings.Cut(source, ":")
			n.Packages = addNew(n.Packages, []string{pkg})
		}
		for _, g := range slices.Concat(o.Paths, o.AddPaths) {
			if strings.HasPrefix(g, ":") {
				n.Lists = addNew(n.Lists, []string{g})
			}
		}
	}
	return n
}

// Options are the stack parts of `fetch-rules`, built by the binary's wiring (cli.Wiring; core
// imports no stack): Inits are the stacks' contributors to `--init` by stack name.
type Options struct {
	Inits   map[string]InitFunc
	Version string // the version --init pins; "" is this binary's own
}

// Main runs one `fetch-rules` invocation under ctx with o's stack parts; args exclude the subcommand
// name. A cancelled ctx (a signal to the binary) stops a running git as its timeout does.
func (o Options) Main(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return o.mainWith(ctx, elixirlist.LoadConverted, args, stdout, stderr)
}

// mainWith is Main with buenzli.toml read by load (elixirlist.LoadConverted in the binary; a test proves through it
// that an unexpected failure is answered, never a crash).
func (o Options) mainWith(ctx context.Context, load func(root string) (*projconfig.Config, error), args []string, stdout, stderr io.Writer) int {
	fail := func(message string) int {
		fmt.Fprintf(stderr, "fetch-rules: %s\n", message)
		return 2
	}
	opts, usageErr := parse(args)
	if opts.help {
		fmt.Fprint(stdout, helpText)
		return 0
	}
	if usageErr != "" {
		fmt.Fprintf(stderr, "%sfetch-rules: error: %s\n", usageText, usageErr)
		return 2
	}
	return o.run(ctx, load, opts, stdout, stderr, fail)
}

// errElixirConfig is the refusal of a plain run in a project that lists "elixir".
func errElixirConfig() error {
	return errf("%s lists \"elixir\": run `mix buenzli.rules_sync` (it writes the rules of every stack from the dependency checkout)", projconfig.Name)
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
		if opts.check || opts.needs || opts.request != "" || opts.convert {
			return fail("--init takes no other option than --root and --stack")
		}
		return runInit(ctx, o.Inits, cmp.Or(o.Version, version.String()), root, opts.stacks, stdout, fail)
	}
	if opts.needs || opts.request != "" || opts.convert {
		if opts.needs == (opts.request != "") || opts.check && (opts.needs || opts.convert) {
			return fail("--needs or --request, each with --root; --convert goes with both, --check only with --request")
		}
		if opts.convert {
			load = elixirlist.LoadBefore
		}
		cfg, err := load(root)
		if err != nil {
			return failErr(err)
		}
		if cfg.Elixir == nil {
			return fail(fmt.Sprintf("--needs and --request need \"elixir\" in `stacks` of %s", projconfig.Name))
		}
		if opts.needs {
			if err := json.NewEncoder(stdout).Encode(needsOf(cfg)); err != nil {
				return failErr(err)
			}
			return 0
		}
		if opts.convert {
			if err := convert(ctx, root, opts.request, stdout, stderr); err != nil {
				return failErr(err)
			}
			return 0
		}
		code, err := generateFor(ctx, root, cfg, opts, stdout, stderr)
		if err != nil {
			return failErr(err)
		}
		return code
	}
	cfg, err := load(root)
	if err != nil {
		return failErr(err)
	}
	if cfg.Elixir != nil {
		return failErr(errElixirConfig())
	}
	code, err = generate(ctx, root, cfg, nil, opts.check, stdout, stderr)
	if err != nil {
		return failErr(err)
	}
	return code
}

// generateFor is generate for the request of the Elixir package.
func generateFor(ctx context.Context, root string, cfg *projconfig.Config, opts options, stdout, stderr io.Writer) (int, error) {
	req, err := rulerequest.Read(opts.request)
	if err != nil {
		return 0, err
	}
	if len(req.Apps) > 0 && cfg.OTPApp != nil {
		return 0, errf("%s: remove `otp_app` (`mix buenzli.rules_sync --convert` does it): in an umbrella Mix names the apps; one whose folder below lib/ has another name takes `paths` in [overrides]", projconfig.Name)
	}
	for _, folder := range []string{path.Dir(outDir), outDir} {
		if fi, err := os.Lstat(filepath.Join(root, folder)); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return 0, errf("%s is a symlink; replace it with a folder: the rule files are never written through a link", folder)
		}
	}
	warnMissingFolders(root, cfg, req, stderr)
	return generate(ctx, root, cfg, req, opts.check, stdout, stderr)
}
