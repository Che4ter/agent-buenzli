package fetchrules

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
)

// DefaultRepo is the public playbook repository a non-Elixir config pins.
const DefaultRepo = "https://github.com/Che4ter/agent-buenzli.git"

// InitPart is one stack's contribution to a first buenzli.toml: its name for `stacks`, lines that
// belong to the top level (before any table) and the text of its tables.
type InitPart struct {
	Stack string
	Top   []string
	Body  string
}

// InitFunc reports whether its stack is present at root and what it adds. An error refuses the
// whole --init (nothing is written). The core names no language: stacks register themselves.
type InitFunc func(ctx context.Context, root string) (part InitPart, present bool, err error)

var inits = map[string]InitFunc{}

// RegisterInit adds a stack's contributor for `fetch-rules --init`. It is the layering seam: core
// imports no stack, so the binary's wiring registers each contributor.
func RegisterInit(stack string, f InitFunc) { inits[stack] = f }

// runInit is `--init`: compose, validate with the config parser, create the file exclusively
// (WRITE-01: never overwrite; a re-run reports the file and exits 2).
func runInit(ctx context.Context, root string, extra []string, stdout io.Writer, fail func(string) int) int {
	path := filepath.Join(root, ConfigName)
	if _, err := os.Lstat(path); err == nil {
		return fail(fmt.Sprintf("%s exists; --init never overwrites it", path))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fail(fmt.Sprintf("cannot check %s: %v", path, err))
	}
	names := make([]string, 0, len(inits))
	for name := range inits {
		names = append(names, name)
	}
	slices.Sort(names)
	var parts []InitPart
	for _, name := range names {
		part, present, err := inits[name](ctx, root)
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
		if !nameRe.MatchString(name) {
			return fail(fmt.Sprintf("--stack %s: a stack name is lowercase letters, digits, - and _", pyRepr(name)))
		}
		if !slices.Contains(stacks, name) {
			stacks = append(stacks, name)
		}
	}
	var text strings.Builder
	hasElixir := slices.Contains(stacks, "elixir")
	if hasElixir {
		// the Elixir form: mix.lock pins the playbook, so no repo or ref; `stacks  =` with two
		// spaces is the bytes the Elixir init has always written
		text.WriteString("stacks  = " + jsonList(stacks) + "\n")
	} else {
		// fetched from the playbook repository (core-only included): repo and ref name where from
		text.WriteString("repo   = " + jsonStr(DefaultRepo) + "\n")
		text.WriteString("ref    = " + jsonStr("v"+version.String()) + "\n")
		text.WriteString("stacks = " + jsonList(stacks) + "\n")
	}
	for _, p := range parts {
		for _, line := range p.Top {
			text.WriteString(line + "\n")
		}
	}
	for _, p := range parts {
		text.WriteString("\n" + strings.TrimRight(p.Body, "\n") + "\n")
	}
	if msg := validateInit(text.String()); msg != "" {
		return fail("the composed " + ConfigName + " is invalid, nothing written: " + msg)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fail(fmt.Sprintf("cannot create %s: %v", path, err))
	}
	if _, err := f.WriteString(text.String()); err != nil {
		f.Close()
		os.Remove(path)
		return fail(fmt.Sprintf("cannot write %s: %v", path, err))
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return fail(fmt.Sprintf("cannot write %s: %v", path, err))
	}
	fmt.Fprintf(stdout, "wrote %s (stacks: %s)\n", path, strings.Join(stacks, ", "))
	return 0
}

// validateInit runs the text through the one config parser, in a scratch folder.
func validateInit(text string) string {
	dir, err := os.MkdirTemp("", "buenzli-init-")
	if err != nil {
		return err.Error()
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, ConfigName), []byte(text), 0o600); err != nil {
		return err.Error()
	}
	if _, err := Load(dir); err != nil {
		return err.Error()
	}
	return ""
}
