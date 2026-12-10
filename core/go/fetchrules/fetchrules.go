// Package fetchrules is `buenzli fetch-rules`, the Go port of the 0.4.0 Python script:
// the one reader of a project's buenzli.toml and the generator of .claude/rules/ for the stacks
// whose rule files are plain playbook files. Exit codes: 0 ok, 1 drift (--check), 2 config, fetch
// or usage error.
package fetchrules

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	elixirConfigVersion = 1
)

var hex40 = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

// loadConfig is replaced by a test to prove an unexpected failure is answered, never a crash.
var loadConfig = Load

// Version is the binary's version, set by package cli at start; a non-Elixir --init pins
// `ref = "v<Version>"`. Release builds set it through scripts/build-binary (the one file holding the
// release build flags); a dev build keeps this default, so its --init pins `ref = "v0.0.0-dev"`.
var Version = "0.0.0-dev"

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

// usageText is argparse's usage line for these options (80 columns).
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

// parse is argparse with allow_abbrev=False for the six options; the error is the text argparse
// puts after "error: ".
func parse(args []string) (options, string) {
	opts := options{root: "."}
	var extra []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, val, hasVal := a, "", false
		if strings.HasPrefix(a, "--") {
			name, val, hasVal = strings.Cut(a, "=")
		}
		switch name {
		case "-h", "--help":
			if hasVal {
				return opts, "argument -h/--help: ignored explicit argument " + pyReprStr(val)
			}
			opts.help = true
			return opts, "" // argparse prints help the moment it sees the option, before a later error
		case "--check", "--elixir-config", "--init":
			if hasVal {
				return opts, fmt.Sprintf("argument %s: ignored explicit argument %s", name, pyReprStr(val))
			}
			switch name {
			case "--check":
				opts.check = true
			case "--init":
				opts.init = true
			default:
				opts.elixirConfig = true
			}
		case "--root", "--checkout", "--sha", "--stack":
			if !hasVal {
				if i+1 >= len(args) || (strings.HasPrefix(args[i+1], "-") && len(args[i+1]) > 1) {
					return opts, fmt.Sprintf("argument %s: expected one argument", name)
				}
				i++
				val = args[i]
			}
			switch name {
			case "--root":
				opts.root = val
			case "--checkout":
				opts.checkout = val
			case "--stack":
				opts.stacks = append(opts.stacks, val)
			default:
				opts.sha = val
			}
		default:
			extra = append(extra, a)
		}
	}
	if len(extra) > 0 {
		return opts, "unrecognized arguments: " + strings.Join(extra, " ")
	}
	return opts, ""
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
// json.dumps(..., ensure_ascii=False) with Python's default ", " and ": " separators.
func ElixirConfigJSON(cfg *Config) (string, error) {
	if cfg.Elixir == nil {
		return "", errf("%s: --elixir-config needs \"elixir\" in `stacks`", ConfigName)
	}
	otp := "null"
	if cfg.Core && cfg.OtpApp != nil {
		otp = jsonStr(*cfg.OtpApp)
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
	return fmt.Sprintf(`{"version": %d, "otp_app": %s, "house_dir": %s, "edits_file": %s, "files": [%s]}`,
		elixirConfigVersion, otp, jsonStr(cfg.Elixir.HouseDir), jsonStr(cfg.Elixir.EditsFile), strings.Join(files, ", ")), nil
}

// Main runs one `fetch-rules` invocation; args exclude the subcommand name.
func Main(args []string, stdout, stderr io.Writer) int {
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
	return run(opts, machine, stdout, stderr, fail)
}

func run(opts options, machine bool, stdout, stderr io.Writer, fail func(string) int) (code int) {
	defer func() { // never a traceback: exit 2 is "could not do it", 1 is drift
		if r := recover(); r != nil {
			name, text, ok := pyExceptionText(r)
			if !ok {
				name, text = fmt.Sprintf("%T", r), fmt.Sprint(r)
			}
			code = fail(fmt.Sprintf("unexpected %s: %s", name, text))
		}
	}()
	root, err := filepath.Abs(opts.root)
	if err != nil {
		return fail(fmt.Sprintf("unexpected %T: %v", err, err))
	}
	if len(opts.stacks) > 0 && !opts.init {
		return fail("--stack is used only with --init")
	}
	if opts.init {
		if opts.check || opts.elixirConfig || opts.checkout != "" || opts.sha != "" {
			return fail("--init takes no other option than --root and --stack")
		}
		return runInit(root, opts.stacks, stdout, fail)
	}
	if opts.elixirConfig {
		if opts.check || opts.checkout != "" || opts.sha != "" {
			return fail("--elixir-config takes no --check, --checkout or --sha")
		}
		cfg, err := loadConfig(root)
		if err != nil {
			return fail(err.Error())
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
	cfg, err := loadConfig(root)
	if err != nil {
		return fail(err.Error())
	}
	elixir := cfg.Elixir != nil
	if opts.checkout != "" {
		if !elixir {
			return fail(fmt.Sprintf("--checkout and --sha are Elixir mode and need \"elixir\" in `stacks` of %s", ConfigName))
		}
		if !hex40.MatchString(opts.sha) {
			return fail(fmt.Sprintf("--sha must be the full 40-character sha that mix.lock pins, got %s", pyReprStr(opts.sha)))
		}
	} else if elixir {
		return fail(fmt.Sprintf("%s lists \"elixir\": run `mix buenzli.rules_sync` (it writes the Elixir and the core rules from the dependency checkout); this script alone delivers the other stacks", ConfigName))
	}
	code, err = generate(root, cfg, opts, stdout, stderr)
	if err != nil {
		var py *pyError
		if errors.As(err, &py) {
			return fail(fmt.Sprintf("unexpected %s: %s", py.Name, py.Text))
		}
		return fail(err.Error())
	}
	return code
}
