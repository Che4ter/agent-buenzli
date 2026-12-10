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

	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// Usage is the help text of `buenzli spec-check`.
const Usage = `usage: buenzli spec-check [--root <dir>] <spec.md>...
       buenzli spec-check [--root <dir>] --plan <plan.md>
       buenzli spec-check [--root <dir>] --staged

Checks specs for SPEC-01 (the section "## Screens, actors and data flow" with its eight columns, or
the line "Screens, actors and data flow: not applicable: <reason>") and SPEC-02 (the existing
modules and functions the rows name exist; a new one is marked "(new)"). It only reads.

  --plan <plan.md>  SPEC-08: every flow of the plan's spec (its "**Spec:**" line) is owned by exactly
                    one task, with a trace test and a query-count test or "none: <reason>".
  --staged          SPEC-09, the pre-commit gate: a commit that adds or changes a spec carries nothing
                    outside the allow-list (default docs/**, test/fixtures/**, **/testdata/**), and
                    every staged spec and plan is checked as the index holds it. It always looks at the whole commit,
                    whatever --root is (paths are relative to the Git toplevel). The globs come from
                    the [spec] table of buenzli.toml (specs, plans, gate_allow).

  --root <dir>  the project root; default the Git root of the working folder, else the working
                folder. With --root, the spec paths are relative to it; without, to the working folder.

Findings print as "<rel path>:<line>: SPEC-0N: <text>", notes as "<rel path>: note: <text>".
Exit 0 no findings, 1 findings, 2 usage or config error.
`

// Main runs `buenzli spec-check` and returns the exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		fmt.Fprint(stdout, Usage)
		return 0
	}
	root, rootGiven := "", false
	plan, stagedMode := "", false
	var files []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--root":
			if i+1 >= len(args) {
				return usageError(stderr, "--root needs a folder")
			}
			i++
			root, rootGiven = args[i], true
		case strings.HasPrefix(a, "--root="):
			root, rootGiven = strings.TrimPrefix(a, "--root="), true
		case a == "--plan":
			if i+1 >= len(args) {
				return usageError(stderr, "--plan needs a plan file")
			}
			i++
			if plan != "" {
				return usageError(stderr, "--plan takes one plan")
			}
			plan = args[i]
		case strings.HasPrefix(a, "--plan="):
			if plan != "" {
				return usageError(stderr, "--plan takes one plan")
			}
			plan = strings.TrimPrefix(a, "--plan=")
		case a == "--staged":
			stagedMode = true
		case strings.HasPrefix(a, "-") && a != "-":
			return usageError(stderr, "unknown option "+a)
		default:
			files = append(files, a)
		}
	}
	switch {
	case stagedMode && (plan != "" || len(files) > 0):
		return usageError(stderr, "--staged takes no spec and no --plan")
	case plan != "" && len(files) > 0:
		return usageError(stderr, "--plan takes one plan and no spec")
	case !stagedMode && plan == "" && len(files) == 0:
		return usageError(stderr, "no spec given")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return usageError(stderr, "cannot read the working folder")
	}
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	if !rootGiven {
		root = project.GitRootOrSelf(cwd)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return usageError(stderr, "bad --root")
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return usageError(stderr, "--root is not a folder: "+root)
	}
	base := cwd
	if rootGiven {
		base = root
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if stagedMode {
		g, err := LoadGlobs(root)
		if err != nil {
			return usageError(stderr, err.Error())
		}
		findings, notes, err := CheckStaged(ctx, root, g, cwd)
		if err != nil {
			return usageError(stderr, err.Error())
		}
		return report(stdout, findings, notes)
	}
	if plan != "" {
		abs := plan
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(base, plan)
		}
		if info, err := os.Stat(abs); err != nil || info.IsDir() {
			return usageError(stderr, "no such plan: "+plan)
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil || strings.HasPrefix(filepath.ToSlash(rel), "../") {
			return usageError(stderr, "the plan is outside the root: "+plan)
		}
		findings, notes, err := CheckPlan(ctx, root, filepath.ToSlash(rel))
		if err != nil {
			notes = append(notes, Note{Rel: filepath.ToSlash(rel), Text: "not checked: " + err.Error()})
		}
		return report(stdout, findings, notes)
	}
	var abss []string
	for _, file := range files {
		abs := file
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(base, file)
		}
		if info, err := os.Stat(abs); err != nil || info.IsDir() {
			return usageError(stderr, "no such spec: "+file)
		}
		abss = append(abss, abs)
	}
	exit := 0
	for i, file := range files {
		abs := abss[i]
		// Detection starts at the spec's folder, then the working folder, then the root: a Mix root in
		// a monorepo subfolder is found from a spec below it or from the folder the command runs in,
		// and the resolver searches that root.
		present := detectStacks([]string{filepath.Dir(abs), cwd, root}, root)
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			rel = file
		}
		rel = filepath.ToSlash(rel)
		findings, notes, err := CheckSpec(ctx, root, rel, present)
		if err != nil {
			notes = append(notes, Note{Rel: rel, Text: "not checked: " + err.Error()})
		}
		if report(stdout, findings, notes) != 0 {
			exit = 1
		}
	}
	return exit
}

// report prints findings, then notes, and returns the exit code: 1 with findings, else 0.
func report(stdout io.Writer, findings []Finding, notes []Note) int {
	for _, f := range findings {
		fmt.Fprintln(stdout, f.String())
	}
	for _, n := range notes {
		fmt.Fprintf(stdout, "%s: note: %s\n", n.Rel, n.Text)
	}
	if len(findings) > 0 {
		return 1
	}
	return 0
}

func usageError(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "buenzli spec-check: %s\n%s", msg, Usage)
	return 2
}
