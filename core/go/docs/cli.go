package docs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/internal/argparse"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/templates"
)

// Usage is the help text of `buenzli docs`. Its link names the docs format at the binary's tag.
func Usage() string {
	return usageHead + "\nThe docs format: https://github.com/Che4ter/agent-buenzli/blob/v" + version.String() +
		"/core/docs-approach/README.md\n\n" + usageBody
}

const usageHead = `usage: buenzli docs inventory [--root <dir>] [--json]
       buenzli docs check [--root <dir>]
       buenzli docs template --list | <name>
`

const usageBody = `inventory  Detects the project's docs against the docs format and
           prints, without writing anything: the style (none, own, close), the detection result
           per capability (decision_log, decision_index, status_lines, docs_index, product_log,
           specs, guard, architecture) with its counts, every doc with its status and proposed
           destination, every decision record with the status map applied, the owner list
           (what the map cannot decide), what was skipped (over the size or count caps, not
           valid UTF-8, symlinks: never followed) and what will not be touched.
           --json prints the same as one JSON object.

check      The guard of docs format 1 (its section 8): status lines
           (history and decision records exempt; specs and plans, by the [spec] globs of
           buenzli.toml, only when it records [spec] choice = "playbook"), docs/README.md lists
           every current doc and no missing path, decision records named NNNN-*.md with unique
           numbers (gaps allowed), MADR front matter with status and date, supersession targets
           (partial supersession included), docs/decisions/README.md lists every record with its
           status in the Status cell and every category in its legend, every cited ADR-NNNN and
           D<n> exists (D<n> outside code, in a citation context). One line per finding:
           <path>:<line>: <rule>: <message> (line 0: the whole file). A symlink is never
           followed: one stderr note per symlink, no finding.

template   Prints a template embedded in this binary (the docs format's, and agent-file.md for a
           project's CLAUDE.md or AGENTS.md); --list prints their names.

  --root <dir>  the project root; default the Git root of the working folder, else the working
                folder.

Exit 0 (check: no finding); 1 check found something; 2 on a usage error, an unreadable root,
any error reading buenzli.toml (check), an unknown template, or an inventory the scan could not
finish (the time limit ran out, or files are left unread past the file cap of 10000: the partial
inventory is still printed, the cause on stderr).
`

// defaultScanTimeout bounds the read of the docs commands.
const defaultScanTimeout = 60 * time.Second

// Options are the read caps and the time limit of `buenzli docs`. MaxBytes must be set: it has
// no default, and zero reads nothing. The unexported fields take their defaults when zero.
type Options struct {
	// MaxBytes is the inventory's byte cap: each file is read up to MaxBytes. The caller sets it:
	// the binary passes the setup detectors' cap (setup.MaxFileBytes), which this package cannot
	// import (setup imports it). The inventory's file cap is the check's (checkFiles): it is a CLI
	// command, no hook calls it, and a tree past the cap is an incomplete inventory (exit 2).
	MaxBytes int

	scanTimeout   time.Duration // the time limit of a run; 0 = defaultScanTimeout (tests)
	checkMaxFiles int           // the file cap of check and inventory; 0 = defaultCheckMaxFiles (tests)
}

func (o Options) timeout() time.Duration {
	if o.scanTimeout != 0 {
		return o.scanTimeout
	}
	return defaultScanTimeout
}

func (o Options) checkFiles() int {
	if o.checkMaxFiles != 0 {
		return o.checkMaxFiles
	}
	return defaultCheckMaxFiles
}

// rootOption and jsonOption are the options of inventory and check: "--root=<dir>" is allowed,
// --json only for inventory, and the first unknown argument ends the parse.
var (
	rootOption = argparse.Option{Names: []string{"--root"}, Value: true}
	jsonOption = argparse.Option{Names: []string{"--json"}}
)

// Main runs `buenzli docs` with o under ctx and returns the exit code.
func (o Options) Main(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return usageError(stderr, "no subcommand")
	}
	if argparse.HasHelp(args) || args[0] == "help" {
		fmt.Fprint(stdout, Usage())
		return 0
	}
	cfg := argparse.Config{Options: []argparse.Option{rootOption}, Equals: argparse.EqualsValues}
	switch args[0] {
	case "inventory":
		cfg.Options = append(cfg.Options, jsonOption)
	case "check":
	case "template":
		return templateMain(args[1:], stdout, stderr)
	default:
		return usageError(stderr, "unknown subcommand "+args[0])
	}
	verb := args[0]
	r, perr := argparse.Parse(cfg, args[1:])
	if perr != nil {
		switch perr.Kind {
		case argparse.MissingValue:
			return usageError(stderr, "--root needs a folder")
		case argparse.Unknown:
			return usageError(stderr, "unknown argument "+perr.Args[0])
		default:
			// The config cannot produce the other kinds: "--name=value" only for --root, no Once
			// option.
			return usageError(stderr, perr.Error())
		}
	}
	root, rootGiven := r.Value("--root")
	asJSON := r.Has("--json")
	if !rootGiven {
		cwd, err := os.Getwd()
		if err != nil {
			return usageError(stderr, "cannot read the working folder")
		}
		root = project.GitRootOrSelf(ctx, cwd)
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout())
	defer cancel()
	if verb == "check" {
		return checkMain(ctx, root, o.checkFiles(), stdout, stderr)
	}
	inv, err := Scan(ctx, root, o.checkFiles(), o.MaxBytes)
	if err != nil && inv.Root == "" {
		return usageError(stderr, "cannot read the root "+root+": "+err.Error())
	}
	if err == nil && inv.unread > 0 { // a partial inventory: files left unread past the cap
		err = fmt.Errorf("%s beyond the cap of %d, not read", files(inv.unread), inv.readCap)
	}
	code := 0
	if err != nil { // a partial inventory
		code = 2
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(inv); err != nil {
			fmt.Fprintf(stderr, "buenzli docs: %v\n", err)
			return 2
		}
	} else {
		Render(stdout, inv)
	}
	if err != nil {
		fmt.Fprintf(stderr, "buenzli docs: the inventory is incomplete: %v\n", err)
	}
	return code
}

// files is "1 file" or "<n> files".
func files(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}

func usageError(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "buenzli docs: %s\n%s", msg, Usage())
	return 2
}

func checkMain(ctx context.Context, root string, maxFiles int, stdout, stderr io.Writer) int {
	findings, symlinks, noFormat, err := runCheck(ctx, root, maxFiles)
	var cfg *ConfigError
	if errors.As(err, &cfg) {
		fmt.Fprintf(stderr, "buenzli docs check: %s\n", cfg.Error())
		return 2
	}
	if err != nil {
		return usageError(stderr, "cannot check the root "+root+": "+err.Error())
	}
	for _, rel := range symlinks {
		fmt.Fprintf(stderr, "docs check: skipped symlink %s\n", rel)
	}
	for _, f := range findings {
		fmt.Fprintf(stdout, "%s:%d: %s: %s\n", f.Path, f.Line, f.Rule, f.Message)
	}
	if noFormat {
		fmt.Fprintln(stdout, `hint: no document uses docs format 1 yet; run the docs-migrate skill, or choose "own" in the docs offer`)
	}
	if len(findings) > 0 {
		return 1
	}
	return 0
}

// templateMain serves the templates embedded from core/templates/ (one source for both
// harnesses).
func templateMain(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		return usageError(stderr, "template takes --list or one template name")
	}
	if args[0] == "--list" {
		entries, err := fs.ReadDir(templates.FS, ".")
		if err != nil {
			fmt.Fprintf(stderr, "buenzli docs: %v\n", err)
			return 2
		}
		for _, e := range entries {
			fmt.Fprintln(stdout, e.Name())
		}
		return 0
	}
	name := args[0]
	data, err := fs.ReadFile(templates.FS, name)
	if err != nil || strings.ContainsAny(name, `/\\`) {
		return usageError(stderr, "unknown template "+name+" (buenzli docs template --list)")
	}
	if _, err := stdout.Write(data); err != nil {
		fmt.Fprintf(stderr, "buenzli docs: %v\n", err)
		return 2
	}
	return 0
}
