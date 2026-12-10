package docs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/templates"
)

// Usage is the help text of `buenzli docs`.
const Usage = `usage: buenzli docs inventory [--root <dir>] [--json]
       buenzli docs check [--root <dir>]
       buenzli docs template --list | <name>

inventory  Detects the project's docs against the docs format (core/docs-approach/README.md) and
           prints, without writing anything: the style (none, own, close), the detection result
           per capability (decision_log, decision_index, status_lines, docs_index, product_log,
           specs, guard, architecture) with its counts, every doc with its status and proposed
           destination, every decision record with the status map applied, the owner list
           (what the map cannot decide), what was skipped (over the size or count caps, not
           valid UTF-8, symlinks: never followed) and what will not be touched.
           --json prints the same as one JSON object.

check      The guard of docs format 1 (core/docs-approach/README.md section 8): status lines
           (history and decision records exempt; specs and plans, by the [spec] globs of
           buenzli.toml, only when it records [spec] choice = "playbook"), docs/README.md lists
           every current doc and no missing path, decision records named NNNN-*.md with unique
           numbers (gaps allowed), MADR front matter with status and date, supersession targets
           (partial supersession included), docs/decisions/README.md lists every record with its
           status in the Status cell and every category in its legend, every cited ADR-NNNN and
           D<n> exists (D<n> outside code, in a citation context). One line per finding:
           <path>:<line>: <rule>: <message> (line 0: the whole file). A symlink is never
           followed: one stderr note per symlink, no finding.

template   Prints a template of the docs format embedded in this binary (core/templates/);
           --list prints their names.

  --root <dir>  the project root; default the Git root of the working folder, else the working
                folder.

Exit 0 (check: no finding); 1 check found something; 2 on a usage error, an unreadable root,
any error reading buenzli.toml (check), an unknown template, or an inventory the scan could not
finish (the time limit ran out: the partial inventory is still printed, the cause on stderr).
`

// Main runs `buenzli docs` with the read caps of the setup detectors (setup.MaxFiles,
// setup.MaxFileBytes; the caller passes them: setup imports this package) and returns the exit
// code.
func Main(args []string, stdout, stderr io.Writer, maxFiles, maxBytes int) int {
	if len(args) == 0 {
		return usageError(stderr, "no subcommand")
	}
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") || args[0] == "help" {
		fmt.Fprint(stdout, Usage)
		return 0
	}
	switch args[0] {
	case "inventory", "check":
	case "template":
		return templateMain(args[1:], stdout, stderr)
	default:
		return usageError(stderr, "unknown subcommand "+args[0])
	}
	verb := args[0]
	root, rootGiven, asJSON := "", false, false
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case a == "--root":
			if i+1 >= len(rest) {
				return usageError(stderr, "--root needs a folder")
			}
			i++
			root, rootGiven = rest[i], true
		case strings.HasPrefix(a, "--root="):
			root, rootGiven = strings.TrimPrefix(a, "--root="), true
		case a == "--json" && verb == "inventory":
			asJSON = true
		default:
			return usageError(stderr, "unknown argument "+a)
		}
	}
	if !rootGiven {
		cwd, err := os.Getwd()
		if err != nil {
			return usageError(stderr, "cannot read the working folder")
		}
		root = project.GitRootOrSelf(cwd)
	}
	ctx, cancel := context.WithTimeout(context.Background(), scanTimeout)
	defer cancel()
	if verb == "check" {
		return checkMain(ctx, root, stdout, stderr)
	}
	inv, err := Scan(ctx, root, maxFiles, maxBytes)
	if err != nil && inv.Root == "" {
		return usageError(stderr, "cannot read the root "+root+": "+err.Error())
	}
	code := 0
	if err != nil { // a partial inventory (GO-17: it exited 0 and looked complete)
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

// scanTimeout bounds the read of the docs commands (a variable for tests).
var scanTimeout = 60 * time.Second

func usageError(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "buenzli docs: %s\n%s", msg, Usage)
	return 2
}

func checkMain(ctx context.Context, root string, stdout, stderr io.Writer) int {
	findings, symlinks, err := runCheck(ctx, root)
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
