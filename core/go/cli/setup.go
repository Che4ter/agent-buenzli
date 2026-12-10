package cli

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/Che4ter/agent-buenzli/core/go/adapter"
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

// setupCmd runs `buenzli setup decline|reset`: the one writer of the decline store.
func setupCmd(args []string, stdout, stderr io.Writer) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, format+"\n", a...)
		return 2
	}
	if len(args) == 0 {
		fmt.Fprint(stderr, setupUsage)
		return 2
	}
	verb := args[0]
	var positional []string
	var root, dataDir string
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		switch a := rest[i]; a {
		case "--help", "-h":
			fmt.Fprint(stdout, setupUsage)
			return 0
		case "--root", "--data-dir":
			if i+1 >= len(rest) {
				return fail("%s needs a value\n%s", a, setupUsage)
			}
			i++
			if a == "--root" {
				root = rest[i]
			} else {
				dataDir = rest[i]
			}
		default:
			positional = append(positional, a)
		}
	}
	if verb != "decline" && verb != "reset" {
		fmt.Fprint(stderr, setupUsage)
		return 2
	}
	if dataDir == "" {
		for _, h := range []string{"claude", "codex"} {
			if dataDir = adapter.DataDir(h); dataDir != "" {
				break
			}
		}
	}
	if dataDir == "" {
		return fail("no plugin data folder: pass --data-dir")
	}
	switch verb {
	case "reset":
		if len(positional) > 1 || (root != "" && len(positional) == 0) {
			return fail("reset takes at most one item, and --root only with an item\n%s", setupUsage)
		}
		if len(positional) == 1 {
			item := positional[0]
			if !setup.IDPattern.MatchString(item) {
				return fail("%q is not an item id like core.superpowers", item)
			}
			if root != "" && !filepath.IsAbs(root) {
				return fail("--root must be an absolute path, got %q", root)
			}
			n, err := setup.ResetItem(dataDir, item, root)
			if err != nil {
				return fail("buenzli setup reset: %v", err)
			}
			fmt.Fprintf(stdout, "forgot %d declined %s of %s\n", n, plural(n, "record"), item)
			return 0
		}
		n, err := setup.Reset(dataDir)
		if err != nil {
			return fail("buenzli setup reset: %v", err)
		}
		fmt.Fprintf(stdout, "forgot %d declined %s\n", n, plural(n, "item"))
		return 0
	default:
		if len(positional) != 1 {
			return fail("decline takes exactly one item\n%s", setupUsage)
		}
		item := positional[0]
		if !setup.IDPattern.MatchString(item) {
			return fail("%q is not an item id like core.superpowers", item)
		}
		if root != "" && !filepath.IsAbs(root) {
			return fail("--root must be an absolute path, got %q", root)
		}
		if _, err := setup.Decline(dataDir, item, root); err != nil {
			return fail("buenzli setup decline: %v", err)
		}
		if root == "" {
			fmt.Fprintf(stdout, "declined %s on this machine\n", item)
		} else {
			fmt.Fprintf(stdout, "declined %s for %s\n", item, root)
		}
		return 0
	}
}

// plural is word for one, word+"s" for any other count.
func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
