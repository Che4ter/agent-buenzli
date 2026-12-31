package golayout

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/ownrules"
	"github.com/Che4ter/agent-buenzli/core/go/plugins"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
)

const (
	// maxModuleRoots bounds the module roots ModuleRoots returns.
	maxModuleRoots = 50
	// moduleRootsTimeout bounds the git call of ModuleRoots.
	moduleRootsTimeout = 2 * time.Second
	// confName is staticcheck's configuration file.
	confName = "staticcheck.conf"
	// goplsPlugin is the name of the Claude Code plugin that runs gopls as a language server.
	goplsPlugin = "gopls-lsp"
)

// citedCheck is a check of staticcheck with the Go rules that cite it.
type citedCheck struct {
	id    string
	rules []string
}

// citedChecks are the staticcheck checks the Go rules cite that staticcheck leaves off by default.
var citedChecks = []citedCheck{
	{"ST1000", []string{"GO-32"}},
	{"ST1003", []string{"GO-02", "GO-03"}},
	{"ST1016", []string{"GO-19"}},
	{"ST1020", []string{"GO-31"}},
	{"ST1021", []string{"GO-31"}},
	{"ST1022", []string{"GO-31"}},
}

// defaultChecks is staticcheck's built-in checks list as far as citedChecks are concerned: all
// checks, minus the non-default ones.
var defaultChecks = func() []string {
	list := []string{"all"}
	for _, c := range citedChecks {
		list = append(list, "-"+c.id)
	}
	return list
}()

// ModuleRoots are the folders of the go.mod files Git tracks below top (the Git root) and the working
// tree has, sorted, at most maxModuleRoots; the Git call is bounded by moduleRootsTimeout. A folder below a testdata or vendor folder is never a module root. A git
// failure, the timeout and a cancelled ctx are errors.
func ModuleRoots(ctx context.Context, top string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, moduleRootsTimeout)
	defer cancel()
	files, err := changes.TrackedNamed(ctx, top, "go.mod", "testdata", "vendor")
	if err != nil {
		return nil, err
	}
	roots := make([]string, min(len(files), maxModuleRoots))
	for i := range roots {
		roots[i] = filepath.Dir(files[i])
	}
	slices.Sort(roots)
	return roots, nil
}

// moduleRoots are the module roots the setup items look at: ModuleRoots of the Git root, plus the
// go stack's root when it holds a go.mod Git does not track yet (without Git: that root alone).
// Shared by the run's detectors.
func moduleRoots(ctx context.Context, p setup.Probe) ([]string, error) {
	stackRoot := p.StackRoots["go"]
	v, err := p.Memo("go.module_roots\x00"+p.Top+"\x00"+stackRoot, func() (any, error) {
		var roots []string
		if p.Top != "" {
			var err error
			if roots, err = ModuleRoots(ctx, p.Top); err != nil {
				return nil, err
			}
		}
		if stackRoot != "" && !slices.ContainsFunc(roots, project.SameDir(stackRoot)) {
			if fi, err := os.Stat(filepath.Join(stackRoot, "go.mod")); err == nil && fi.Mode().IsRegular() {
				roots = append(roots, stackRoot)
				slices.Sort(roots)
			}
		}
		return roots, nil
	})
	roots, _ := v.([]string)
	return roots, err
}

// EachModule runs check on the module roots of the probe in order (ModuleRoots of the Git root,
// plus the go stack's root when Git does not track its go.mod) and returns the first finding
// whose root is not declined, with Root the module root and the var "module" set to it; when
// every finding is declined, the first one (the setup check marks it declined). check returns the
// item's other vars and whether the item is missing there; its error, and an error listing the
// module roots, end the walk and are returned (the setup check logs and skips the item).
func EachModule(ctx context.Context, p setup.Probe, check func(module string) (vars map[string]string, missing bool, err error)) (setup.Result, error) {
	roots, err := moduleRoots(ctx, p)
	if err != nil {
		return setup.Result{}, err
	}
	var first *setup.Result
	for _, mod := range roots {
		vars, missing, err := check(mod)
		if err != nil {
			return setup.Result{}, err
		}
		if !missing {
			continue
		}
		all := map[string]string{"module": setup.Names(mod)}
		for k, v := range vars {
			all[k] = v
		}
		res := setup.Result{Missing: true, Root: mod, Vars: all}
		if p.Declined == nil || !p.Declined(p.ItemID, mod) {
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

// detectStaticcheckConf is the item go.staticcheck_conf: a module root whose staticcheck.conf
// files, from the Git root down to the module root (merged as staticcheck merges them), leave one
// of citedChecks off; a check whose rules the project all replaces is not asked for. staticcheck itself reads every staticcheck.conf up to the file-system
// root; one above the Git root is not the project's (no clone and no CI sees it), so it is not
// read. Without Git only the module root's file counts. An unreadable or invalid file is an
// error (the item is skipped).
func detectStaticcheckConf(ctx context.Context, p setup.Probe) (setup.Result, error) {
	return EachModule(ctx, p, func(mod string) (map[string]string, bool, error) {
		lists, err := confChecks(mod, p.Top)
		if err != nil {
			return nil, false, err
		}
		replaced := replacedRules(mod, p.Top)
		var wanted []string
		for _, c := range citedChecks {
			if slices.ContainsFunc(c.rules, func(id string) bool { return !replaced[id] }) {
				wanted = append(wanted, c.id)
			}
		}
		off := func(id string) bool { return slices.Contains(wanted, id) }
		if !slices.ContainsFunc(checksOff(lists), off) {
			return nil, false, nil
		}
		return map[string]string{
			"checks": strings.Join(wanted, ", "),
			"list":   `"` + strings.Join(wanted, `", "`) + `"`,
		}, true, nil
	})
}

// replacedRules are the ids that own rules replace in the folders from top (or in mod alone when top is
// "" or not above it) down to mod. It fails open: the checks of a rule in an unread file are asked for.
func replacedRules(mod, top string) map[string]bool {
	folders := []string{mod}
	if top != "" && project.Inside(top, mod) {
		folders = slices.Collect(project.Ancestors(mod, top))
	}
	replaced := map[string]bool{}
	for _, dir := range folders {
		own, _ := ownrules.Of(dir) // what could be read counts
		for _, r := range own {
			for _, id := range r.Replaces {
				replaced[id] = true
			}
		}
	}
	return replaced
}

// confChecks are the `checks` lists of the staticcheck.conf files from top (or mod alone when top
// is "" or not above it) down to mod, outermost first; a file without the key gives nil.
func confChecks(mod, top string) ([][]string, error) {
	if top != "" && !project.Inside(top, mod) {
		top = "" // never read a staticcheck.conf above a module outside top
	}
	var lists [][]string
	isTop := project.SameDir(top)
	for dir := mod; ; dir = filepath.Dir(dir) {
		p := filepath.Join(dir, confName)
		fi, err := os.Stat(p)
		switch {
		case err == nil && fi.Mode().IsRegular():
			data, err := fileio.Read(p, setup.MaxFileBytes)
			if err != nil {
				return nil, err
			}
			var conf struct {
				Checks []string `toml:"checks"`
			}
			if _, err := tomlfile.Decode(string(data), &conf); err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			lists = append(lists, conf.Checks)
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return nil, err
		}
		if top == "" || isTop(dir) || filepath.Dir(dir) == dir {
			break
		}
	}
	slices.Reverse(lists)
	return lists, nil
}

// checksOff are the checks of citedChecks that are off after merging lists (outermost
// first; nil = the file sets no checks) over defaultChecks, as staticcheck does: "inherit" stands
// for the parent's list, later entries win, "-" turns a check off, "all" and "*" match every
// check, "ST*" a category, "ST1*" a prefix; case is ignored.
func checksOff(lists [][]string) (off []string) {
	eff := defaultChecks
	for _, l := range lists {
		if l == nil {
			continue
		}
		var merged []string
		for _, c := range l {
			if c == "inherit" {
				merged = append(merged, eff...)
			} else {
				merged = append(merged, c)
			}
		}
		eff = merged
	}
	for _, c := range citedChecks {
		if !checkOn(eff, c.id) {
			off = append(off, c.id)
		}
	}
	return off
}

// checkOn reports whether id is on in the merged checks list (staticcheck's filterAnalyzerNames).
func checkOn(list []string, id string) bool {
	on := false
	cat := id[:strings.IndexFunc(id, unicode.IsNumber)]
	for _, c := range list {
		b := true
		if len(c) > 1 && c[0] == '-' {
			b, c = false, c[1:]
		}
		switch {
		case c == "*" || strings.EqualFold(c, "all"):
			on = b
		case strings.HasSuffix(c, "*"):
			prefix := c[:len(c)-1]
			if strings.IndexFunc(prefix, unicode.IsNumber) < 0 {
				if strings.EqualFold(prefix, cat) {
					on = b
				}
			} else if len(id) >= len(prefix) && strings.EqualFold(id[:len(prefix)], prefix) {
				on = b
			}
		case strings.EqualFold(c, id):
			on = b
		}
	}
	return on
}

// detectGoplsLsp is the item go.gopls_lsp (machine, Claude only): the gopls-lsp plugin is not
// installed and enabled, judged only from this session's own install state.
func detectGoplsLsp(ctx context.Context, p setup.Probe) (setup.Result, error) {
	if p.Harness != model.Claude {
		return setup.Result{}, nil
	}
	root := p.Top
	if root == "" {
		root = p.Start
	}
	st := plugins.Read(ctx, p.Harness, root, p.PluginRoot, []string{goplsPlugin})
	if !st.Known {
		return setup.Result{}, nil // state that is not this session's: never "missing"
	}
	return setup.Result{Missing: len(st.Found) == 0}, nil
}
