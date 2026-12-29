package refresh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/internal/argparse"
)

// Usage is the help of `buenzli refresh`.
const Usage = `usage: buenzli refresh [--root <dir>]

Moves the pin of the project in <dir> (default: the current folder) to the version of this binary,
writes that version's rules and commits both on a new branch buenzli/refresh-v<X.Y.Z>. It starts
from the commit HEAD, in a temporary worktree: your working tree, index and current branch are not
touched, and it never merges or pushes. The report goes to stdout.

Exit 0: the branch is made, or there is nothing to do. Exit 1: refused, with the steps by hand on
stderr. Exit 2: usage, Git, network or generator failure. With 1 and 2 no branch is made.
`

// cliConfig is the argument grammar of refresh: no "--name=value" form, an empty value is no
// value, the first unknown argument ends the parse, and help stops it where it stands.
var cliConfig = argparse.Config{
	Options: []argparse.Option{
		{Names: []string{"-h", "--help"}, Help: true},
		{Names: []string{"--root"}, Value: true},
	},
	EmptyIsNoValue: true,
}

// Main runs `buenzli refresh <args>` under ctx and returns the exit code.
func (o Options) Main(ctx context.Context, args []string, stdout, stderr io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil { // crash guard: exit 2 with one line, never a traceback
			fmt.Fprintf(stderr, "buenzli refresh: %s\n", oneLine(fmt.Sprint(r)))
			code = 2
		}
	}()
	parsed, perr := argparse.Parse(cliConfig, args)
	switch {
	case perr != nil && perr.Kind == argparse.MissingValue:
		fmt.Fprintf(stderr, "%s needs a value\n%s", perr.Option, Usage)
		return 2
	case perr != nil:
		fmt.Fprintf(stderr, "unknown argument %q\n%s", perr.Args[0], Usage)
		return 2
	case parsed.Help:
		fmt.Fprint(stdout, Usage)
		return 0
	}
	root, _ := parsed.Value("--root")
	root, err := filepath.Abs(root) // "" is the working folder
	if err != nil {
		fmt.Fprintf(stderr, "buenzli refresh: %s\n", oneLine(err.Error()))
		return 2
	}
	res, err := o.Run(ctx, root, stderr)
	var refused *Refused
	switch {
	case errors.As(err, &refused):
		fmt.Fprintf(stderr, "buenzli refresh: refused: %s\nBy hand, in %s:\n", oneLine(refused.Reason), oneLine(root))
		for _, s := range refused.Steps {
			fmt.Fprintf(stderr, "- %s\n", oneLine(s))
		}
		return 1
	case err != nil:
		fmt.Fprintf(stderr, "buenzli refresh: %s\n", oneLine(err.Error()))
		var move *moveError
		if errors.As(err, &move) { // the report, which holds these sections, is not written
			fmt.Fprintf(stderr, "buenzli refresh: what an upgrade to %s needs is in the \"Upgrading from\" sections of %s\n", move.to, changelogURL(move.to))
		}
		return 2
	}
	writeReport(stdout, res)
	return 0
}

// changelogURL is the public page of the playbook's CHANGELOG at the release tag, also for a project
// that fetches the playbook from a mirror.
func changelogURL(tag string) string {
	return strings.TrimSuffix(fetchrules.DefaultRepo, ".git") + "/blob/" + tag + "/CHANGELOG.md"
}
