package fetchrules

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// DefaultRepo is the public playbook repository a non-Elixir config pins.
const DefaultRepo = "https://github.com/Che4ter/agent-buenzli.git"

// InitPart is one stack's contribution to a first buenzli.toml: its name for `stacks`, lines that
// belong to the top level (before any table) and the text of its tables.
type InitPart struct {
	Stack string
	Top   []string
	Body  string
	Notes []string // printed on stdout after the `wrote` line, one per line
	Pin   string   // the version the stack's own lock file pins; "" when unknown or the config's `ref` pins
}

// InitFunc reports whether its stack is present at root and what it adds. An error refuses the
// whole --init (nothing is written). requested are the stacks named with --stack. The core names no language: the binary's wiring hands each
// stack's contributor in through Options.Inits.
type InitFunc func(ctx context.Context, root string, requested []string) (part InitPart, present bool, err error)

// InitSpecComment is in every composed config, after the stack tables: the one commented [spec] key
// a project without screens turns on (nothing is set by default).
const InitSpecComment = "\n# [spec]\n# ui = false  # no screens: core-spec.md asks for \"Structure and boundaries\" in place of the data-flow table\n"

// initRefreshComment ends a composed config whose project pins a version that reads [refresh].
const initRefreshComment = "\n# [refresh]\n# auto = true  # run `buenzli refresh` without asking when the pin is older than the plugin; merging its branch stays your decision\n"

// readsRefresh reports whether the binary of the pinned version accepts [refresh]; an older one
// refuses the unknown table (core/process/rule-delivery.md section 5).
func readsRefresh(pin string) bool { return versions.AtLeastMinor(pin, 0, 8) }

// runInit is `--init`: compose, validate with the config parser, create the file exclusively
// (WRITE-01: never overwrite; a re-run reports the file and exits 2).
func runInit(ctx context.Context, inits map[string]InitFunc, binary, root string, extra []string, stdout io.Writer, fail func(string) int) int {
	path := filepath.Join(root, projconfig.Name)
	if _, err := os.Lstat(path); err == nil {
		return fail(fmt.Sprintf("%s exists; --init never overwrites it", path))
	} else if !fileio.IsNotExist(err, path) {
		return fail(fmt.Sprintf("cannot check %s: %v", path, err))
	}
	names := make([]string, 0, len(inits))
	for name := range inits {
		names = append(names, name)
	}
	slices.Sort(names)
	var parts []InitPart
	for _, name := range names {
		part, present, err := inits[name](ctx, root, extra)
		if err != nil {
			return fail(fmt.Sprintf("%s: %v", name, err))
		}
		if present {
			if part.Stack == "" {
				part.Stack = name
			}
			parts = append(parts, part)
		}
	}
	stacks := make([]string, 0, len(parts)+len(extra))
	for _, p := range parts {
		stacks = append(stacks, p.Stack)
	}
	for _, name := range extra {
		if !projconfig.ValidStack(name) {
			return fail(fmt.Sprintf("--stack %s: a stack name is lowercase letters, digits, - and _", pycompat.Repr(name)))
		}
		if !slices.Contains(stacks, name) {
			stacks = append(stacks, name)
		}
	}
	var text strings.Builder
	hasElixir := slices.Contains(stacks, "elixir")
	pin := "v" + binary
	if hasElixir {
		pin = "" // the stack's lock file pins the version, not this binary
		for _, p := range parts {
			pin = cmp.Or(pin, p.Pin)
		}
		// the stack's lock file pins the playbook, so no repo or ref
		text.WriteString("stacks = " + jsonList(stacks) + "\n")
	} else {
		// fetched from the playbook repository (core-only included): repo and ref name where from
		text.WriteString("repo   = " + jsonStr(DefaultRepo) + "\n")
		text.WriteString("ref    = " + jsonStr(pin) + "\n")
		text.WriteString("stacks = " + jsonList(stacks) + "\n")
	}
	for _, p := range parts {
		for _, line := range p.Top {
			text.WriteString(line + "\n")
		}
	}
	for _, p := range parts {
		if strings.TrimSpace(p.Body) == "" {
			continue
		}
		text.WriteString("\n" + strings.TrimRight(p.Body, "\n") + "\n")
	}
	text.WriteString(InitSpecComment)
	if readsRefresh(pin) {
		text.WriteString(initRefreshComment)
	}
	if msg := validateInit(text.String()); msg != "" {
		return fail("the composed " + projconfig.Name + " is invalid, nothing written: " + msg)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fail(fmt.Sprintf("cannot create %s: %v", path, err))
	}
	if _, err := f.WriteString(text.String()); err != nil {
		_ = f.Close()       // the write error is the one reported
		_ = os.Remove(path) // best-effort removal of the partial file we created; the write error is the one reported
		return fail(fmt.Sprintf("cannot write %s: %v", path, err))
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path) // best-effort removal of the partial file we created; the close error is the one reported
		return fail(fmt.Sprintf("cannot write %s: %v", path, err))
	}
	fmt.Fprintf(stdout, "wrote %s (stacks: %s)\n", path, strings.Join(stacks, ", "))
	for _, p := range parts {
		for _, note := range p.Notes {
			fmt.Fprintln(stdout, note)
		}
	}
	return 0
}

// validateInit runs the text through the one config parser, in a scratch folder.
func validateInit(text string) string {
	dir, err := os.MkdirTemp("", "buenzli-init-")
	if err != nil {
		return err.Error()
	}
	defer func() { _ = os.RemoveAll(dir) }() // best-effort removal of our own scratch folder; the result is already decided
	if err := os.WriteFile(filepath.Join(dir, projconfig.Name), []byte(text), 0o600); err != nil {
		return err.Error()
	}
	if _, err := projconfig.Load(dir); err != nil {
		return err.Error()
	}
	return ""
}

func jsonList(items []string) string {
	parts := make([]string, len(items))
	for i, s := range items {
		parts[i] = jsonStr(s)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
