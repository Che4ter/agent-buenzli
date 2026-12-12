package golayout

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

// detectMaxEntries is the walk bound of the setup detector; a variable so a test can lower it.
var detectMaxEntries = MaxEntries

// codeRowName is the generated rule file whose glob-table.json row is the Go code layer.
const codeRowName = "go-errors.md"

// maxNamed is how many folders the message names before "…".
const maxNamed = 5

// ModuleRoot is the stack detector `go.module_root`: the nearest folder holding a regular go.mod
// or go.work file, from start up to top (without Git: up to, not including, $HOME, as the Elixir
// walk). A stat error other than "not there" is returned when no root was found (the caller counts
// the stack as absent and logs it, rule INPUT-01).
func ModuleRoot(ctx context.Context, start, top string) (string, error) {
	nogit := top == ""
	bound := top
	if nogit {
		bound = homeBound(start)
	}
	var firstErr error
	for dir := start; ; dir = filepath.Dir(dir) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if nogit && dir == bound {
			break
		}
		for _, name := range []string{"go.mod", "go.work"} {
			info, err := os.Stat(filepath.Join(dir, name))
			switch {
			case err == nil && info.Mode().IsRegular():
				return dir, nil
			case err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) && firstErr == nil:
				firstErr = err
			}
		}
		if dir == bound || filepath.Dir(dir) == dir {
			break
		}
	}
	return "", firstErr
}

// homeBound is where a walk without Git stops: $HOME (resolved) when start is under it, else the
// file system root.
func homeBound(start string) string {
	bound := string(filepath.Separator)
	home := project.HomeDir()
	if home == "" {
		return bound
	}
	if abs, err := filepath.Abs(home); err == nil {
		if resolved, err := filepath.EvalSymlinks(abs); err == nil && fileio.Within(resolved, start) {
			return resolved
		}
	}
	return bound
}

// Detectors are the Go stack's setup detectors by their `detect` names (setup.Options.Detectors).
func Detectors() map[string]setup.Detector {
	return map[string]setup.Detector{
		"go.code_globs": detectCodeGlobs,
	}
}

// detectCodeGlobs is the item go.code_globs: Go package folders that the go-errors.md row of the
// effective glob-table.json does not reach, so the code-layer rules never load there. Silent unless
// buenzli.toml (at the config root: the Git root, else the start folder) lists "go" and the table
// has the row; it walks from the config root with the --init walk and warns only on suggested globs,
// never on unclear folders. Fail open: an unreadable config or table and a walk past the bound are
// "not missing"; a walk error is returned (logged, the item skipped).
func detectCodeGlobs(ctx context.Context, p setup.Probe) (setup.Result, error) {
	root := p.Top
	if root == "" {
		root = p.Start
	}
	v, err := p.Memo("go.layout\x00"+root, func() (any, error) { return codeGlobs(ctx, root) })
	if err != nil {
		return setup.Result{}, err
	}
	res, _ := v.(setup.Result)
	return res, nil
}

func codeGlobs(ctx context.Context, root string) (setup.Result, error) {
	pc, err := fetchrules.ReadConfig(root)
	if err != nil || pc == nil || !listsGo(pc.Raw()) {
		return setup.Result{}, nil
	}
	row, ok := tableRow(root)
	if !ok {
		return setup.Result{}, nil
	}
	l, err := Walk(ctx, root, detectMaxEntries)
	if err != nil {
		return setup.Result{}, err
	}
	if l.Truncated {
		return setup.Result{}, nil
	}
	var globs, names []string
	for _, g := range Suggest(l, row).Globs {
		if d := globFolder(g); safeName(d) {
			globs = append(globs, g)
			names = append(names, d+"/")
		}
	}
	if len(globs) == 0 {
		return setup.Result{}, nil
	}
	count := 0
	for _, dir := range l.Folders {
		if !isCovered(dir, l.files[dir], row) && isCovered(dir, l.files[dir], globs) {
			count++
		}
	}
	if len(names) > maxNamed {
		names = append(names[:maxNamed], "…")
	}
	quoted := make([]string, len(globs))
	for i, g := range globs {
		quoted[i] = `"` + g + `"`
	}
	return setup.Result{Missing: true, Root: root, Vars: map[string]string{
		"count":   strconv.Itoa(count),
		"folders": braces(strings.Join(names, ", ")),
		"globs":   braces(strings.Join(quoted, ", ")),
	}}, nil
}

// listsGo: the config's stacks list holds "go" (read leniently, as the other setup items do).
func listsGo(raw map[string]any) bool {
	list, _ := raw["stacks"].([]any)
	return slices.ContainsFunc(list, func(v any) bool { s, _ := v.(string); return s == "go" })
}

// tableRow is the go-errors.md row of <root>/.claude/rules/glob-table.json; false when the table
// cannot be read or parsed or has no such row of strings.
func tableRow(root string) ([]string, bool) {
	data, err := fileio.Read(filepath.Join(root, ".claude", "rules", "glob-table.json"), setup.MaxFileBytes)
	if err != nil {
		return nil, false
	}
	var table map[string]any
	if json.Unmarshal(data, &table) != nil {
		return nil, false
	}
	list, ok := table[codeRowName].([]any)
	if !ok {
		return nil, false
	}
	row := make([]string, 0, len(list))
	for _, v := range list {
		s, ok := v.(string)
		if !ok {
			return nil, false
		}
		row = append(row, s)
	}
	return row, true
}

// braces doubles { and } so a var value renders literally (setup's expandText reads {{ and }}).
func braces(s string) string {
	return strings.NewReplacer("{", "{{", "}", "}}").Replace(s)
}
