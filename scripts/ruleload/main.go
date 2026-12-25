// Command ruleload measures the rule text a harness loads for an edited path.
//
// Usage:
//
//	ruleload <rules-dir> <path>...
//	ruleload -playbook <stack> [-tree DIR] <path>...
//
// The first form reads <rules-dir>/glob-table.json and the .md files there. A file without a
// table key is always loaded and counts for every path. The second form builds a temporary
// project from a playbook tree (default: the repository root), writes its rule files as
// `buenzli fetch-rules` (and, for elixir, `mix buenzli.rules_sync`) would, and measures there;
// the temporary folders live under $TMPDIR. `buenzli` comes from $BUENZLI_BIN, else it is built
// from ./core/go/cmd/buenzli of the repository root.
//
// One line per path: `<path> <bytes> <utf16-units> <codepoints> <files>`; files are sorted and
// comma-separated, an always-loaded file is marked `*`. With -playbook the first line of a path
// takes every opt-in module. For elixir and rust one more line per path follows:
// `<path>#rules` (the rule files without the opt-in modules, the set `buenzli fetch-rules --init`
// writes).
// Exit status: 0 ok, 2 usage or missing table, 1 otherwise.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/globs"
)

// errUsage marks a command-line or missing-table error (exit status 2).
var errUsage = errors.New("usage")

func main() {
	os.Exit(exitCode(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr)))
}

// exitCode maps the error of run to the exit status: 0 for nil, 2 for usage errors and a
// missing glob table, 1 otherwise.
func exitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage), errors.Is(err, fs.ErrNotExist):
		return 2
	}
	return 1
}

// Load is the rule text loaded for one path.
type Load struct {
	Path  string
	Bytes int
	UTF16 int
	Runes int
	Files []string // sorted; an always-loaded file carries a trailing "*"
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fl := flag.NewFlagSet("ruleload", flag.ContinueOnError)
	fl.SetOutput(stderr)
	playbook := fl.String("playbook", "", "measure a built project of this stack (go, elixir or rust)")
	tree := fl.String("tree", "", "playbook tree to read with -playbook (default: the repository root)")
	if err := fl.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	rest := fl.Args()
	if *playbook == "" {
		if *tree != "" || len(rest) < 2 {
			return fmt.Errorf("%w: usage: ruleload <rules-dir> <path> [<path> ...] | ruleload -playbook <stack> [-tree DIR] <path> [<path> ...]", errUsage)
		}
		return measureAndPrint(stdout, rest[0], "", rest[1:])
	}
	if len(rest) < 1 {
		return fmt.Errorf("%w: -playbook needs at least one path", errUsage)
	}
	return runPlaybook(ctx, stdout, *playbook, *tree, rest)
}

func measureAndPrint(w io.Writer, dir, suffix string, paths []string) error {
	loads, err := measure(dir, paths)
	if err != nil {
		return err
	}
	for _, l := range loads {
		fmt.Fprintf(w, "%s%s %d %d %d %s\n", l.Path, suffix, l.Bytes, l.UTF16, l.Runes, strings.Join(l.Files, ","))
	}
	return nil
}

// measure reads the rules in dir and returns the load of each path.
func measure(dir string, paths []string) ([]Load, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "glob-table.json"))
	if err != nil {
		return nil, fmt.Errorf("read glob table: %w", err)
	}
	var table map[string][]string
	if err := json.Unmarshal(raw, &table); err != nil {
		return nil, fmt.Errorf("%w: parse glob table: %v", errUsage, err)
	}
	matchers := make(map[string][]globs.Matcher, len(table))
	for name, gl := range table {
		matchers[name] = globs.CompileRule(gl)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read rules dir: %w", err)
	}
	texts := map[string]string{}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("read rule file: %w", err)
		}
		texts[e.Name()] = string(b)
		names = append(names, e.Name())
	}
	var out []Load
	for _, p := range paths {
		l := Load{Path: p}
		for _, name := range names {
			ms, scoped := matchers[name]
			label := name
			if !scoped {
				label += "*"
			} else if !slices.ContainsFunc(ms, func(m globs.Matcher) bool { return m.Match(p) }) {
				continue
			}
			b, u, r := units(texts[name])
			l.Bytes, l.UTF16, l.Runes = l.Bytes+b, l.UTF16+u, l.Runes+r
			l.Files = append(l.Files, label)
		}
		slices.Sort(l.Files)
		out = append(out, l)
	}
	return out, nil
}

// units returns the size of s in bytes, UTF-16 code units and Unicode code points.
func units(s string) (bytes, utf16Units, runes int) {
	return len(s), len(utf16.Encode([]rune(s))), utf8.RuneCountInString(s)
}
