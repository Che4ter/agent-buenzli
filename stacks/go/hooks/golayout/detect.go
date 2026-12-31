package golayout

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
)

// codeRowName is the generated rule file whose glob-table.json row is the Go code layer.
const codeRowName = "go-errors.md"

// maxNamed is how many folders the message names before "…".
const maxNamed = 5

// ModuleRoot is the stack detector `go.module_root` (stacks.FileRoot): the nearest folder holding a
// regular go.mod or go.work file, else the Git root when its buenzli.toml lists "go".
func ModuleRoot(ctx context.Context, start, top string) (string, error) {
	return stacks.FileRoot("go", "go.mod", "go.work")(ctx, start, top)
}

// NearestModule is the nearest folder holding a regular go.mod file (a go.work does not count),
// as project.Nearest finds it: the module whose root the Go hooks run `go vet` and `go list` in.
func NearestModule(start, top string) (string, error) {
	return project.Nearest(start, top, "go.mod")
}

// Detectors are the Go stack's setup detectors by their `detect` names (setup.Options.Detectors).
func Detectors() map[string]setup.Detector {
	return map[string]setup.Detector{
		"go.code_globs":       detectCodeGlobs,
		"go.staticcheck_conf": detectStaticcheckConf,
		"go.gopls_lsp":        detectGoplsLsp,
	}
}

// detectCodeGlobs is the item go.code_globs: Go package folders that the go-errors.md row of the
// effective glob-table.json does not reach, so the code-layer rules never load there. It looks at
// the config root (the Git root, else the start folder), then at each module root (EachModule's
// roots) that holds its own buenzli.toml, and reports the first finding whose root is not declined.
// A root is silent unless its buenzli.toml lists "go" and its table has the row; it walks from
// that root with the --init walk and warns only on suggested globs, never on unclear folders.
// Fail open: an unreadable config or table and a walk past the bound are "not missing"; a walk
// error is returned (logged, the item skipped); module roots that cannot be listed are left out.
func detectCodeGlobs(ctx context.Context, p setup.Probe) (setup.Result, error) {
	return detectCodeGlobsWithin(ctx, p, MaxEntries)
}

// detectCodeGlobsWithin is detectCodeGlobs with each walk bounded by maxEntries entries.
func detectCodeGlobsWithin(ctx context.Context, p setup.Probe, maxEntries int) (setup.Result, error) {
	root := p.Top
	if root == "" {
		root = p.Start
	}
	roots := []string{root}
	if mods, err := moduleRoots(ctx, p); err == nil {
		for _, m := range mods {
			if !slices.ContainsFunc(roots, project.SameDir(m)) {
				roots = append(roots, m)
			}
		}
	}
	var first *setup.Result
	for _, r := range roots {
		v, err := p.Memo("go.layout\x00"+r, func() (any, error) { return codeGlobs(ctx, r, maxEntries) })
		if err != nil {
			return setup.Result{}, err
		}
		res, _ := v.(setup.Result)
		if !res.Missing {
			continue
		}
		if p.Declined == nil || !p.Declined(p.ItemID, res.Root) {
			return res, nil
		}
		if first == nil {
			first = &res
		}
	}
	if first != nil {
		return *first, nil
	}
	return setup.Result{}, nil
}

func codeGlobs(ctx context.Context, root string, maxEntries int) (setup.Result, error) {
	pc, err := projconfig.Read(root)
	if err != nil || !pc.Written().Lists("go") {
		return setup.Result{}, nil
	}
	row, ok := tableRow(root)
	if !ok {
		return setup.Result{}, nil
	}
	l, err := Walk(ctx, root, maxEntries)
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
		"folders": setup.Names(strings.Join(names, ", ")),
		"globs":   setup.Literal(strings.Join(quoted, ", ")), // whole, since they go into the config; safeName keeps them to one line
	}}, nil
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
