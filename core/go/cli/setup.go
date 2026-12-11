package cli

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/Che4ter/agent-buenzli/core/go/adapter"
	"github.com/Che4ter/agent-buenzli/core/go/internal/argparse"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

const setupUsage = `usage: buenzli setup decline <item> [--root DIR] [--data-dir DIR]
       buenzli setup reset [<item> [--root DIR]] [--data-dir DIR]

decline records the user's no to a setup item, so the session-start setup check stops listing it:
for the project folder --root (an absolute path) or, without it, for the whole machine. reset
forgets every recorded no; with an item only that item's records (every root), with an item and
--root only its record for that root (--root alone is a usage error). Both write one file in the
plugin data folder (--data-dir, else the folder the harness gives the plugin), creating the
folder. Exit 0, 2 on a usage or write error.
`

// setupConfig is the argument grammar of setup: no "--name=value" form, every other argument
// (an unknown option too) is a positional, and help stops the parse where it stands.
var setupConfig = argparse.Config{
	Options: []argparse.Option{
		{Names: []string{"-h", "--help"}, Help: true},
		{Names: []string{"--root"}, Value: true},
		{Names: []string{"--data-dir"}, Value: true},
	},
	Unknown:     argparse.UnknownPositional,
	Positionals: true,
}

// setupCmd runs `buenzli setup decline|reset`: the one writer of the decline store.
func setupCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, setupUsage)
		return 2
	}
	if args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, setupUsage)
		return 0
	}
	verb := args[0]
	r, perr := argparse.Parse(setupConfig, args[1:])
	if perr != nil {
		switch perr.Kind {
		case argparse.MissingValue:
			return setupFail(stderr, "%s needs a value\n%s", perr.Option, setupUsage)
		default:
			// setupConfig cannot produce the other kinds: unknown arguments are positionals,
			// there is no "--name=value" form and no Once option.
			return setupFail(stderr, "buenzli setup: %v\n%s", perr, setupUsage)
		}
	}
	if r.Help {
		fmt.Fprint(stdout, setupUsage)
		return 0
	}
	root, _ := r.Value("--root")
	dataDir, _ := r.Value("--data-dir")
	if verb != "decline" && verb != "reset" {
		fmt.Fprint(stderr, setupUsage)
		return 2
	}
	if dataDir == "" {
		for _, h := range model.Harnesses() {
			if dataDir = adapter.DataDir(h); dataDir != "" {
				break
			}
		}
	}
	if dataDir == "" {
		return setupFail(stderr, "no plugin data folder: pass --data-dir")
	}
	if verb == "reset" {
		return setupReset(r.Args, root, dataDir, stdout, stderr)
	}
	return setupDecline(r.Args, root, dataDir, stdout, stderr)
}

// setupFail prints a setup error line and returns exit 2.
func setupFail(stderr io.Writer, format string, a ...any) int {
	fmt.Fprintf(stderr, format+"\n", a...)
	return 2
}

// setupItemError is the error of an item id that is not one, or of a --root that is not
// absolute; "" when both are fine.
func setupItemError(item, root string) string {
	if !setup.ValidID(item) {
		return fmt.Sprintf("%q is not an item id like core.superpowers", item)
	}
	if root != "" && !filepath.IsAbs(root) {
		return fmt.Sprintf("--root must be an absolute path, got %q", root)
	}
	return ""
}

// setupReset is `buenzli setup reset [<item> [--root DIR]]`.
func setupReset(positional []string, root, dataDir string, stdout, stderr io.Writer) int {
	if len(positional) > 1 || (root != "" && len(positional) == 0) {
		return setupFail(stderr, "reset takes at most one item, and --root only with an item\n%s", setupUsage)
	}
	if len(positional) == 0 {
		n, err := setup.Reset(dataDir)
		if err != nil {
			return setupFail(stderr, "buenzli setup reset: %v", err)
		}
		fmt.Fprintf(stdout, "forgot %d declined %s\n", n, plural(n, "item"))
		return 0
	}
	item := positional[0]
	if msg := setupItemError(item, root); msg != "" {
		return setupFail(stderr, "%s", msg)
	}
	n, err := setup.ResetItem(dataDir, item, root)
	if err != nil {
		return setupFail(stderr, "buenzli setup reset: %v", err)
	}
	fmt.Fprintf(stdout, "forgot %d declined %s of %s\n", n, plural(n, "record"), item)
	return 0
}

// setupDecline is `buenzli setup decline <item> [--root DIR]`.
func setupDecline(positional []string, root, dataDir string, stdout, stderr io.Writer) int {
	if len(positional) != 1 {
		return setupFail(stderr, "decline takes exactly one item\n%s", setupUsage)
	}
	item := positional[0]
	if msg := setupItemError(item, root); msg != "" {
		return setupFail(stderr, "%s", msg)
	}
	if _, err := setup.Decline(dataDir, item, root); err != nil {
		return setupFail(stderr, "buenzli setup decline: %v", err)
	}
	if root == "" {
		fmt.Fprintf(stdout, "declined %s on this machine\n", item)
	} else {
		fmt.Fprintf(stdout, "declined %s for %s\n", item, root)
	}
	return 0
}

// plural is word for one, word+"s" for any other count.
func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
