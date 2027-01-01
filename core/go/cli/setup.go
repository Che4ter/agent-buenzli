package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Che4ter/agent-buenzli/core/go/adapter"
	"github.com/Che4ter/agent-buenzli/core/go/internal/argparse"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

const setupUsage = `usage: buenzli setup decline <item> [--root DIR] [--for vX.Y] [--data-dir DIR] [--project-dir DIR]
       buenzli setup reset [<item> [--root DIR]] [--data-dir DIR] [--project-dir DIR]

decline records the user's no to a setup item, so the session-start setup check stops listing it:
for the project folder --root (an absolute path), in every worktree of its repository, or, without
it, for the whole machine; with --for only while the plugin has that minor version (v0.8), without it for good. reset
forgets every recorded no (both stores); with an item only that item's records (every root), with an item and
--root only its record for that root (--root alone is a usage error). Both write one file in the
plugin data folder (--data-dir, else the folder the harness gives the plugin), creating the
folder. Without a data folder the no is kept in .claude/buenzli-setup-declines of the project
(--project-dir, else the project of --root, else that of the working directory; in its main
worktree), which a later session reads too; git-ignore that file (it holds local paths, and a committed machine record would
silence that item for every clone). reset also clears that file always, so a reset leaves no
recorded no behind. reset with --project-dir and without --data-dir is meant for the project file
alone and leaves the plugin's store as it is. Otherwise, when no data folder is known (a
terminal), reset cannot reach the plugin's store and says so on stderr. Exit 0, 2 on a usage or
write error.
`

// setupConfig is the argument grammar of setup: no "--name=value" form, every other argument
// (an unknown option too) is a positional, and help stops the parse where it stands.
var setupConfig = argparse.Config{
	Options: []argparse.Option{
		{Names: []string{"-h", "--help"}, Help: true},
		{Names: []string{"--root"}, Value: true},
		{Names: []string{"--for"}, Value: true},
		{Names: []string{"--data-dir"}, Value: true},
		{Names: []string{"--project-dir"}, Value: true},
	},
	Unknown:     argparse.UnknownPositional,
	Positionals: true,
}

// setupCmd runs `buenzli setup decline|reset`: the one writer of the decline store. stacks are the
// wired detectors; without any, the binary cannot tell an unknown item and takes every id.
func setupCmd(ctx context.Context, args []string, stacks map[string]setup.Detector, stdout, stderr io.Writer) int {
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
	minor, _ := r.Value("--for")
	dataDir, _ := r.Value("--data-dir")
	projectDir, _ := r.Value("--project-dir")
	if verb != "decline" && verb != "reset" {
		fmt.Fprint(stderr, setupUsage)
		return 2
	}
	if r.Has("--for") && (verb == "reset" || !versions.IsMinorTag(minor)) {
		return setupFail(stderr, "--for goes with decline and takes a minor version like v0.8, got %q\n%s", minor, setupUsage)
	}
	// The command printed for a damaged project file names that file's folder alone: it must not
	// clear the plugin's store, nor tell the user how to.
	projectNamed := verb == "reset" && projectDir != ""
	if dataDir == "" && !projectNamed {
		for _, h := range model.Harnesses() {
			if dataDir = adapter.DataDir(h); dataDir != "" {
				break
			}
		}
	}
	if dataDir == "" || projectDir != "" || verb == "reset" {
		if projectDir == "" {
			from := "."
			if verb == "decline" && root != "" {
				if info, err := os.Stat(root); filepath.IsAbs(root) && (err != nil || !info.IsDir()) {
					return setupFail(stderr, "--root: %s is no folder", root)
				}
				from = root
			}
			start, top := project.Resolve(ctx, from)
			projectDir = top
			if projectDir == "" {
				projectDir = start
			}
		}
		if !filepath.IsAbs(projectDir) {
			abs, err := filepath.Abs(projectDir)
			if err != nil {
				return setupFail(stderr, "--project-dir: %v", err)
			}
			projectDir = abs
		}
	}
	if verb == "reset" {
		return setupReset(r.Args, root, dataDir, projectDir, projectNamed, stdout, stderr)
	}
	if len(r.Args) == 1 && len(stacks) > 0 && setup.ValidID(r.Args[0]) && !setup.KnownID(r.Args[0], stacks) {
		return setupFail(stderr, "no setup item is called %q; the setup check prints the decline command of each item it lists", r.Args[0])
	}
	return setupDecline(r.Args, root, minor, dataDir, projectDir, stdout, stderr)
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

// setupReset is `buenzli setup reset [<item> [--root DIR]]`; projectNamed says that the user
// gave --project-dir.
func setupReset(positional []string, root, dataDir, projectDir string, projectNamed bool, stdout, stderr io.Writer) int {
	if len(positional) > 1 || (root != "" && len(positional) == 0) {
		return setupFail(stderr, "reset takes at most one item, and --root only with an item\n%s", setupUsage)
	}
	folders := []string{projectDir}
	if !projectNamed {
		folders = setup.FallbackFolders(projectDir)
	}
	if len(positional) == 0 {
		n, changed, err := resetBoth(dataDir, folders, func(d string) (int, error) { return setup.Reset(d) },
			func(p string) (int, error) { return setup.ResetFallback(p, "", "") })
		if err != nil {
			return storeFail(stderr, "reset", err)
		}
		fmt.Fprintf(stdout, "forgot %d declined %s\n%s", n, plural(n, "item"), changed)
		if !projectNamed {
			noteDataStore(stderr, dataDir)
		}
		return 0
	}
	item := positional[0]
	if msg := setupItemError(item, root); msg != "" {
		return setupFail(stderr, "%s", msg)
	}
	n, changed, err := resetBoth(dataDir, folders, func(d string) (int, error) { return setup.ResetItem(d, item, root) },
		func(p string) (int, error) { return setup.ResetFallback(p, item, root) })
	if err != nil {
		return storeFail(stderr, "reset", err)
	}
	fmt.Fprintf(stdout, "forgot %d declined %s of %s\n%s", n, plural(n, "record"), item, changed)
	if !projectNamed {
		noteDataStore(stderr, dataDir)
	}
	return 0
}

// setupDecline is `buenzli setup decline <item> [--root DIR] [--for vX.Y]`.
func setupDecline(positional []string, root, minor, dataDir, projectDir string, stdout, stderr io.Writer) int {
	if len(positional) != 1 {
		return setupFail(stderr, "decline takes exactly one item\n%s", setupUsage)
	}
	item := positional[0]
	if msg := setupItemError(item, root); msg != "" {
		return setupFail(stderr, "%s", msg)
	}
	var err error
	where, scope := "", "on this machine"
	if minor != "" {
		where = ", while the plugin is " + minor
	}
	if dataDir != "" {
		_, err = setup.Decline(dataDir, item, root, minor)
	} else {
		// The main worktree's file counts in every worktree.
		folders := setup.FallbackFolders(projectDir)
		projectDir, scope = folders[len(folders)-1], "in this project"
		_, err = setup.DeclineFallback(projectDir, item, root, minor)
		where += " (kept in " + filepath.Join(projectDir, filepath.FromSlash(setup.FallbackFile)) + "; add it to .gitignore)"
	}
	if err != nil {
		return storeFail(stderr, "decline", err)
	}
	if root == "" {
		fmt.Fprintf(stdout, "declined %s %s%s\n", item, scope, where)
	} else {
		fmt.Fprintf(stdout, "declined %s for %s%s\n", item, root, where)
	}
	return 0
}

// noteDataStore says that a reset without a data folder left the plugin's own store as it was:
// outside a hook or a printed command the folder is not known.
func noteDataStore(stderr io.Writer, dataDir string) {
	if dataDir == "" {
		fmt.Fprintln(stderr, "buenzli setup reset: no plugin data folder is known here, so the plugin's own store was "+
			"not touched; run it again with --data-dir DIR (a Decline command of the setup check carries it)")
	}
}

// storeFail prints a store error and returns exit 2; for a decline file that cannot be read the
// line ends with the command that clears it.
func storeFail(stderr io.Writer, verb string, err error) int {
	var unreadable *setup.UnreadableError
	if !errors.As(err, &unreadable) {
		return setupFail(stderr, "buenzli setup %s: %v", verb, err)
	}
	// The data store needs no project folder, and a reset with --project-dir alone clears the project
	// file, here or in the main worktree.
	dataDir, projectDir := unreadable.Folder, ""
	if unreadable.File != setup.StoreFile {
		dataDir, projectDir = "", unreadable.Folder
	}
	return setupFail(stderr, "buenzli setup %s: %v; to clear it, run: %s", verb, err, setup.ResetCommand(dataDir, projectDir))
}

// plural is word for one, word+"s" for any other count.
func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// resetBoth runs the data store reset when there is a data folder, and the fallback reset on each of
// the project folders. It adds the counts and names, one line each, the files that were changed or
// removed. A failing later reset says how many records the ones before have already forgotten.
func resetBoth(dataDir string, projectDirs []string, data, fallback func(string) (int, error)) (n int, changed string, err error) {
	if dataDir != "" {
		n, changed, err = resetFile(filepath.Join(dataDir, setup.StoreFile), dataDir, data)
		if err != nil {
			return 0, "", err
		}
	}
	for i, dir := range projectDirs {
		k, also, err := resetFile(filepath.Join(dir, filepath.FromSlash(setup.FallbackFile)), dir, fallback)
		switch {
		case err != nil && i > 0:
			return n, "", fmt.Errorf("%w (%d %s already forgotten)", err, n, plural(n, "record"))
		case err != nil && dataDir != "":
			return n, "", fmt.Errorf("%w (%d %s already forgotten in the plugin data folder)", err, n, plural(n, "record"))
		case err != nil:
			return 0, "", err
		}
		n, changed = n+k, changed+also
	}
	return n, changed, nil
}

// resetFile runs reset on dir, whose decline file is path, and says what became of the file: a
// line, or "" when it was not there or is as it was.
func resetFile(path, dir string, reset func(string) (int, error)) (n int, changed string, err error) {
	_, before := os.Lstat(path)
	if n, err = reset(dir); err != nil || before != nil {
		return n, "", err
	}
	if _, after := os.Lstat(path); after != nil {
		return n, "removed " + path + "\n", nil
	}
	if n > 0 {
		return n, "changed " + path + "\n", nil
	}
	return n, "", nil
}
