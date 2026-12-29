package speccheck

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/internal/argparse"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// Usage returns the help text of `buenzli spec-check`.
func Usage() string {
	last := len(structureColumns) - 1
	return `usage: buenzli spec-check [--root <dir>] <spec.md>...
       buenzli spec-check [--root <dir>] --plan <plan.md>
       buenzli spec-check [--root <dir>] --staged

Checks specs for SPEC-01 (the section "## Screens, actors and data flow" with its eight columns, or
the line "Screens, actors and data flow: not applicable: <reason>") and SPEC-02 (the existing
modules and functions the rows name exist; a new one is marked "(new)"). It only reads.
With "[spec] ui = false" SPEC-10 applies in place of SPEC-01: the section "## Structure and
boundaries" with the columns
` + strings.Join(structureColumns[:last], ", ") + ` and ` + structureColumns[last] + `,
or the line "Structure and boundaries: not applicable: <reason>".

  --plan <plan.md>  SPEC-08: every flow of the plan's spec (its "**Spec:**" line) is owned by exactly
                    one task, with a trace test and a query-count test or "none: <reason>";
                    a flow of another plan has the line "Flow: <name> (elsewhere: <plan file>)" or
                    "(elsewhere: not planned yet: <reason>)" outside the tasks.
  --staged          SPEC-09, the pre-commit gate: a commit that adds or changes a spec carries nothing
                    outside the allow-list (default docs/**, test/fixtures/**, **/testdata/**), and
                    every staged spec and plan is checked as the index holds it. It always looks at the whole commit,
                    whatever --root is (paths are relative to the Git toplevel). The globs come from
                    the [spec] table of buenzli.toml (specs, plans, gate_allow, ui).

  --root <dir>  the project root; default the Git root of the working folder, else the working
                folder. With --root, the spec paths are relative to it; without, to the working folder.

Findings print as "<rel path>:<line>: SPEC-0N: <text>", notes as "<rel path>: note: <text>".
Exit 0 no findings, 1 findings, 2 usage or config error, 3 no findings and a file that could not be
checked (its note says why).
`
}

// cliConfig is the argument grammar of spec-check: "--name=value" only for --root and --plan,
// positionals between the options, the first unknown option ends the parse, a second --plan is
// an error. Help is any "-h" or "--help" among the arguments (argparse.HasHelp).
var cliConfig = argparse.Config{
	Options: []argparse.Option{
		{Names: []string{"--root"}, Value: true},
		{Names: []string{"--plan"}, Value: true, Once: true},
		{Names: []string{"--staged"}},
	},
	Equals:      argparse.EqualsValues,
	Positionals: true,
}

// usageMessage words a usage error of spec-check.
func usageMessage(err *argparse.Error) string {
	switch {
	case err.Kind == argparse.Repeated:
		return "--plan takes one plan"
	case err.Kind == argparse.MissingValue && err.Option == "--plan":
		return "--plan needs a plan file"
	case err.Kind == argparse.MissingValue:
		return "--root needs a folder"
	case err.Kind == argparse.Unknown:
		return "unknown option " + err.Args[0]
	default:
		// cliConfig cannot produce an ExplicitValue: "--name=value" is only split for --root and
		// --plan.
		return err.Error()
	}
}

// Main runs `buenzli spec-check` under ctx with o's tables and returns the exit code.
func (o Options) Main(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if argparse.HasHelp(args) {
		fmt.Fprint(stdout, Usage())
		return 0
	}
	r, perr := argparse.Parse(cliConfig, args)
	if perr != nil {
		return usageError(stderr, usageMessage(perr))
	}
	root, rootGiven := r.Value("--root")
	plan, _ := r.Value("--plan")
	stagedMode := r.Has("--staged")
	files := r.Args
	switch {
	case stagedMode && (plan != "" || len(files) > 0):
		return usageError(stderr, "--staged takes no spec and no --plan")
	case plan != "" && len(files) > 0:
		return usageError(stderr, "--plan takes one plan and no spec")
	case !stagedMode && plan == "" && len(files) == 0:
		return usageError(stderr, "no paths given (use --staged or list spec files)")
	}
	f, msg := resolveFolders(ctx, root, rootGiven)
	if msg != "" {
		return usageError(stderr, msg)
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	switch {
	case stagedMode:
		return o.runStaged(ctx, f, stdout, stderr)
	case plan != "":
		return runPlan(ctx, f, plan, stdout, stderr)
	}
	return o.runSpecs(ctx, f, files, stdout, stderr)
}

// folders are the folders of one run: the working folder (symlinks resolved), the project root
// and the base the given paths are relative to (the root with --root, else the working folder).
type folders struct{ cwd, root, base string }

// resolveFolders resolves the folders of a run; msg is a usage error ("" when none).
func resolveFolders(ctx context.Context, root string, rootGiven bool) (f folders, msg string) {
	cwd, err := os.Getwd()
	if err != nil {
		return folders{}, "cannot read the working folder"
	}
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	if !rootGiven {
		root = project.GitRootOrSelf(ctx, cwd)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return folders{}, "bad --root"
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return folders{}, "--root is not a folder: " + root
	}
	f = folders{cwd: cwd, root: root, base: cwd}
	if rootGiven {
		f.base = root
	}
	return f, ""
}

// runStaged is `spec-check --staged`.
func (o Options) runStaged(ctx context.Context, f folders, stdout, stderr io.Writer) int {
	g, err := LoadGlobs(f.root)
	if err != nil {
		return usageError(stderr, err.Error())
	}
	findings, notes, err := o.CheckStaged(ctx, f.root, g, f.cwd)
	if err != nil {
		return usageError(stderr, err.Error())
	}
	return report(stdout, findings, notes)
}

// runPlan is `spec-check --plan <plan>`.
func runPlan(ctx context.Context, f folders, plan string, stdout, stderr io.Writer) int {
	abs := plan
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(f.base, plan)
	}
	if info, err := os.Stat(abs); err != nil || info.IsDir() {
		return usageError(stderr, "no such plan: "+plan)
	}
	rel, ok := project.Rel(f.root, abs)
	if !ok {
		return usageError(stderr, "the plan is outside the root: "+plan)
	}
	g, err := LoadGlobs(f.root)
	if err != nil {
		return usageError(stderr, err.Error())
	}
	findings, notes, err := CheckPlan(ctx, f.root, rel, g)
	if err != nil {
		notes = append(notes, Note{Rel: rel, Text: "not checked: " + err.Error(), Unchecked: true})
	}
	return report(stdout, findings, notes)
}

// rootRel is the slash path of the spec abs from root, also for a spec outside it (checked too);
// given when there is none (another volume).
func rootRel(root, abs, given string) string {
	if rel, ok := project.Rel(root, abs); ok {
		return rel
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		rel = given
	}
	return filepath.ToSlash(rel)
}

// runSpecs is `spec-check <spec.md>...`: every spec must exist before any is checked.
func (o Options) runSpecs(ctx context.Context, f folders, files []string, stdout, stderr io.Writer) int {
	g, err := LoadGlobs(f.root)
	if err != nil {
		return usageError(stderr, err.Error())
	}
	var abss []string
	for _, file := range files {
		abs := file
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(f.base, file)
		}
		if info, err := os.Stat(abs); err != nil || info.IsDir() {
			return usageError(stderr, "no such spec: "+file)
		}
		abss = append(abss, abs)
	}
	var findings []Finding
	var notes []Note
	for i, file := range files {
		abs := abss[i]
		// Detection starts at the spec's folder, then the working folder, then the root: a Mix root in
		// a monorepo subfolder is found from a spec below it or from the folder the command runs in,
		// and the resolver searches that root.
		present := o.detectStacks(ctx, []string{filepath.Dir(abs), f.cwd, f.root}, f.root)
		rel := rootRel(f.root, abs, file)
		fs, ns, err := o.CheckSpec(ctx, f.root, rel, g, present)
		if err != nil {
			ns = append(ns, Note{Rel: rel, Text: "not checked: " + err.Error(), Unchecked: true})
		}
		findings, notes = append(findings, fs...), append(notes, ns...)
	}
	return report(stdout, findings, notes)
}

// report prints findings, then notes, and returns the exit code: 1 with findings, 3 without one
// when a file could not be checked, else 0.
func report(stdout io.Writer, findings []Finding, notes []Note) int {
	for _, f := range findings {
		fmt.Fprintln(stdout, f.String())
	}
	for _, n := range notes {
		fmt.Fprintf(stdout, "%s: note: %s\n", n.Rel, n.Text)
	}
	switch {
	case len(findings) > 0:
		return 1
	case slices.ContainsFunc(notes, func(n Note) bool { return n.Unchecked }):
		return 3
	}
	return 0
}

func usageError(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "buenzli spec-check: %s\n%s", msg, Usage())
	return 2
}
