package rulecompare

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/internal/argparse"
)

// Usage is the help of `buenzli rules compare`.
const Usage = `usage: buenzli rules compare --root <dir> [--ref <ref>] [--repo <url>] [--json]

Sorts every rule item of the hand-copied rule files in <dir>/.claude/rules (header-less .md files
holding a rule line with a registered prefix) against the playbook at a ref. An item is the rule
line with its list-item body (indented lines and continuation lines). Verdicts: covered (same item,
whitespace collapsed), edited (same id, other text or body), foreign (same id, but the two texts share
so few words that they are two rules: the project numbered its own under a prefix of the playbook),
retired (the playbook line is retired; see names its successors), unknown (registered prefix, id not in the playbook at that ref, or
only in its text for the other value of [spec] ui; also every
line of a stack the playbook at that ref lacks), own (unregistered prefix) and unreadable (the
whole file: not UTF-8 or over the read cap). It also lists the rule ids of the generated files in
<dir>/.claude/rules (generated_ids). It reads the project and writes nothing; the playbook comes
from BUENZLI_CHECKOUT (then repo is not used; the report names the folder as checkout) or the
fetch-rules cache.

  --root <dir>   the project root
  --ref <ref>    playbook tag, branch or sha (default: ref of buenzli.toml, else v<version>)
  --repo <url>   playbook repository; a relative path is taken from the working folder (default:
                 repo of buenzli.toml, relative to the root, else the public playbook)
  --json         print the report as JSON instead of the tables

Each of --ref and --repo falls back on its own: a flag for one and buenzli.toml for the other is
allowed, so check that the ref belongs to that repo.

Exit 0 with the report on stdout; exit 2 on any error, with nothing on stdout.
`

// cliConfig is the argument grammar of rules compare: no "--name=value" form, an empty value is no
// value, the first unknown argument ends the parse, and help stops it where it stands.
var cliConfig = argparse.Config{
	Options: []argparse.Option{
		{Names: []string{"-h", "--help"}, Help: true},
		{Names: []string{"--json"}},
		{Names: []string{"--root"}, Value: true},
		{Names: []string{"--ref"}, Value: true},
		{Names: []string{"--repo"}, Value: true},
	},
	EmptyIsNoValue: true,
}

// Main runs `buenzli rules <args>` under ctx; only the subcommand compare exists.
func Main(ctx context.Context, args []string, stdout, stderr io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil { // crash guard: exit 2 with one line, never a traceback
			fmt.Fprintf(stderr, "rules compare: %v\n", r)
			code = 2
		}
	}()
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprint(stdout, Usage)
		return 0
	}
	if len(args) == 0 || args[0] != "compare" {
		fmt.Fprint(stderr, Usage)
		return 2
	}
	parsed, perr := argparse.Parse(cliConfig, args[1:])
	if perr != nil {
		switch perr.Kind {
		case argparse.MissingValue:
			fmt.Fprintf(stderr, "%s needs a value\n%s", perr.Option, Usage)
		case argparse.Unknown:
			fmt.Fprintf(stderr, "unknown argument %q\n%s", perr.Args[0], Usage)
		default:
			// cliConfig cannot produce the other kinds: there is no "--name=value" form and no
			// Once option.
			fmt.Fprintf(stderr, "rules compare: %v\n%s", perr, Usage)
		}
		return 2
	}
	if parsed.Help {
		fmt.Fprint(stdout, Usage)
		return 0
	}
	var opts Options
	opts.Root, _ = parsed.Value("--root")
	opts.Ref, _ = parsed.Value("--ref")
	opts.Repo, _ = parsed.Value("--repo")
	asJSON := parsed.Has("--json")
	if opts.Root == "" {
		fmt.Fprintf(stderr, "--root is required\n%s", Usage)
		return 2
	}
	abs, err := filepath.Abs(opts.Root)
	if err != nil {
		fmt.Fprintf(stderr, "rules compare: %v\n", err)
		return 2
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		fmt.Fprintf(stderr, "rules compare: --root is not a folder: %s\n", opts.Root)
		return 2
	}
	opts.Root = abs
	if opts.Repo != "" { // a relative path in the flag is taken from the working folder
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "rules compare: %v\n", err)
			return 2
		}
		opts.Repo = fetchrules.ResolveRepo(wd, opts.Repo)
	}
	r, err := Compare(ctx, opts, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "rules compare: %v\n", err)
		return 2
	}
	var out bytes.Buffer
	if asJSON {
		enc := json.NewEncoder(&out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(r); err != nil {
			fmt.Fprintf(stderr, "rules compare: %v\n", err)
			return 2
		}
	} else {
		writeText(&out, r)
	}
	if _, err := stdout.Write(out.Bytes()); err != nil {
		fmt.Fprintf(stderr, "rules compare: %v\n", err)
		return 2
	}
	return 0
}

// writeText prints one table per file (no | id | verdict | detail), then the summary.
func writeText(w io.Writer, r Report) {
	stacks := "core"
	if len(r.Stacks) > 0 {
		stacks += ", " + strings.Join(r.Stacks, ", ")
	}
	read := ""
	if r.Checkout != "" {
		read = ", read from " + r.Checkout
	}
	fmt.Fprintf(w, "playbook %s at %s (%s%s); stacks: %s\n", r.Repo, r.Ref, r.SHA[:min(12, len(r.SHA))], read, stacks)
	if len(r.Files) == 0 {
		fmt.Fprintln(w, "\nno hand-copied rule files in .claude/rules")
		return
	}
	for _, f := range r.Files {
		title := f.File
		if f.GeneratedName {
			title += " (a generated name)"
		}
		fmt.Fprintf(w, "\n%s\nno | id | verdict | detail\n", title)
		for _, row := range r.Rows {
			if row.File == f.File {
				fmt.Fprintf(w, "%d | %s | %s | %s\n", row.No, row.ID, row.Verdict, cell(detail(row, r.Ref)))
			}
		}
	}
	fmt.Fprintln(w, "\nsummary")
	for _, f := range r.Files {
		unreadable := slices.ContainsFunc(r.Rows, func(row Row) bool { return row.File == f.File && row.Verdict == Unreadable })
		if unreadable {
			fmt.Fprintf(w, "%s: unreadable\n", f.File)
			continue
		}
		fmt.Fprintf(w, "%s: %d covered, %d edited, %d foreign, %d retired, %d unknown, %d own, %d other lines, rest %s\n",
			f.File, f.Covered, f.Edited, f.Foreign, f.Retired, f.Unknown, f.Own, f.OtherLines, f.Rest)
	}
}

// cell keeps a table cell on one line and in its column: `|` is escaped, a line break is " // ".
func cell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\r", "")
	return strings.ReplaceAll(s, "\n", " // ")
}

func detail(row Row, ref string) string {
	switch row.Verdict {
	case Covered:
		return row.PlaybookFile
	case Edited, Foreign:
		return fmt.Sprintf("local: %s / playbook (%s): %s", row.Local, row.PlaybookFile, row.Playbook)
	case Retired:
		if len(row.See) == 0 {
			return "retired in " + row.PlaybookFile
		}
		return "see " + strings.Join(row.See, ", ")
	case Unknown:
		return "not in the playbook at " + ref
	case Own:
		return "unregistered prefix"
	}
	return row.Local
}
