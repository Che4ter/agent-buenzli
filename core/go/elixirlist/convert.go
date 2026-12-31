package elixirlist

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/globs"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/rulerequest"
)

// Planned is one rule file as the generator would write it.
type Planned struct {
	Name     string
	Sources  []string // "<package>:<name>", or the path of the playbook file; without the overlay
	Overlay  string   // relative to the project, "" for none
	Globs    []string // in this project
	Playbook []string // the playbook's globs as they stand there
}

// Project is what Convert knows about a project beside its config.
type Project struct {
	Root    string
	Rules   string   // the folder of the generated files, relative to Root
	Files   []string // of the project, slash-separated and relative to Root; nil when unknown
	Request *rulerequest.Request
	// HandWritten reports whether a file of that name in Rules is one that no generator wrote.
	HandWritten func(name string) bool
	// Plan returns the files of a config without the list, with the playbook of Request.
	Plan func(*projconfig.Config) ([]Planned, error)
}

// Convert returns text, the buenzli.toml that old was read from, without its list: the modules, and
// an override for each rule file that differs from the playbook's. In a config without a list it
// changes only what this version refuses or takes in another sense, often nothing. report tells, a
// line each, what was kept and what changes. A difference between the two forms that it cannot name
// is an error.
func Convert(text string, old *Config, p Project) (converted string, report []string, err error) {
	c := &converter{old: old, Project: p, byFile: map[string]*ruleEntry{}, choices: map[string]projconfig.Override{}, reached: map[string][]string{}}
	c.layout = p.Request.Layout(p.Root, c.appFolder())
	if err := c.read(); err != nil {
		return "", nil, err
	}
	if c.bare, err = p.Plan(c.bareConfig()); err != nil {
		return "", nil, err
	}
	if err := c.choose(); err != nil {
		return "", nil, err
	}
	converted, lost := c.rewrite(text)
	if err := c.verify(converted); err != nil {
		return "", nil, err
	}
	switch {
	case old.Files != nil:
		report = append(report, fmt.Sprintf("%s: %d entries of [[elixir.files]] became %d modules and %d overrides", projconfig.Name, len(old.Files), len(c.modules), len(c.added)))
	case converted != text:
		report = append(report, projconfig.Name+": had no list of the rule files, adapted to this version")
	default:
		report = append(report, projconfig.Name+": does not list the rule files, nothing to convert")
	}
	for _, note := range c.notes {
		report = append(report, "  "+note)
	}
	if len(lost) > 0 {
		report = append(report, "Comments that stood in what is gone:")
		report = append(report, lost...)
	}
	return converted, report, nil
}

// ruleEntry is one rule file of the playbook, or of the project's own, as the list had it.
type ruleEntry struct {
	name     string // of the file from now on
	file     string // below stacks/elixir/, "" for a file of the project's own
	upstream []string
	overlay  string // relative to the project, "" for none
	globs    []string
	own      bool // whether its globs stay as `paths`
}

type converter struct {
	Project
	old     *Config
	layout  rulerequest.Layout
	entries []*ruleEntry
	byFile  map[string]*ruleEntry
	modules []string
	bare    []Planned // the files without any override
	// added are the names of the new overrides in the order they are written; choices holds them.
	added   []string
	choices map[string]projconfig.Override
	dropped []string // the overrides of core files that say what is the default now
	notes   []string
	reached map[string][]string // memo of reach
}

func (c *converter) notef(format string, a ...any) {
	c.notes = append(c.notes, fmt.Sprintf(format, a...))
}

func (c *converter) umbrella() bool { return len(c.Request.Apps) > 0 }

// appFolder is the value of `otp_app` where the config still needs it: the folder below lib/ of the
// one app whose name is another one.
func (c *converter) appFolder() string {
	if c.umbrella() || c.old.OTPApp == nil || *c.old.OTPApp == c.Request.App {
		return ""
	}
	return *c.old.OTPApp
}

// bareConfig is the new config before any override of an Elixir file.
func (c *converter) bareConfig() *projconfig.Config {
	cfg := *c.old.Config
	cfg.Overrides, cfg.OverrideNames = nil, nil
	cfg.Modules = maps.Clone(cfg.Modules)
	if len(c.modules) > 0 {
		if cfg.Modules == nil {
			cfg.Modules = map[string][]string{}
		}
		cfg.Modules["elixir"] = c.modules
	}
	if c.appFolder() == "" {
		cfg.OTPApp = nil
	}
	return &cfg
}

var playbookFile = regexp.MustCompile(`^(rules|modules)/([a-z0-9][a-z0-9_.-]*)\.md$`)

// read turns the list into entries, one per playbook file.
func (c *converter) read() error {
	for _, f := range c.old.Files {
		var upstream, files []string
		for _, source := range f.Sources {
			if strings.Contains(source, ":") {
				if len(files) > 0 {
					c.notef("%s: %s now comes before the playbook's text", f.Name, source)
				}
				upstream = append(upstream, source)
				continue
			}
			file := strings.TrimPrefix(source, "stacks/elixir/")
			if !playbookFile.MatchString(file) || file == "rules/README.md" || file == "modules/README.md" {
				return errf("[[elixir.files]] %s: the source %q is no rule file or module of the Elixir stack, so the entry has no new form. Remove it from the entry and convert again", f.Name, source)
			}
			files = append(files, file)
		}
		c.add(f, upstream, files)
	}
	seen := map[string]string{}
	for _, e := range c.entries {
		if first, twice := seen[e.name]; twice {
			return errf("[[elixir.files]]: %s and %s would both become %s, which the new form writes once. Put the globs of both into one of them, remove the other and convert again", first, cmp.Or(e.file, "an own file"), e.name)
		}
		seen[e.name] = cmp.Or(e.file, "an own file")
		if module, ok := strings.CutPrefix(e.file, "modules/"); ok {
			c.modules = append(c.modules, strings.TrimSuffix(module, ".md"))
		}
		if e.file != "" {
			c.byFile[e.file] = e
		}
	}
	return nil
}

// add makes the entries of f: one per playbook file, the upstream texts and the overlay with the
// file that has the entry's name, or with the first.
func (c *converter) add(f File, upstream, files []string) {
	house := path.Clean(c.old.Elixir.HouseDir)
	overlay := path.Join(house, f.Name)
	if f.House != nil {
		overlay = path.Join(house, *f.House)
	} else if !fileio.IsFile(filepath.Join(c.Root, filepath.FromSlash(overlay))) {
		overlay = ""
	}
	if len(files) == 0 {
		c.entries = append(c.entries, &ruleEntry{name: f.Name, upstream: upstream, overlay: overlay, globs: f.Paths, own: true})
		return
	}
	first := max(0, slices.IndexFunc(files, func(file string) bool { return path.Base(file) == f.Name }))
	var names []string
	for i, file := range files {
		e := &ruleEntry{name: path.Base(file), file: file, globs: f.Paths}
		if i == first {
			e.upstream, e.overlay = upstream, overlay
		}
		c.entries = append(c.entries, e)
		names = append(names, e.name)
	}
	if len(files) > 1 {
		c.notef("%s: written as %s, one file per source", f.Name, strings.Join(names, " and "))
	} else if names[0] != f.Name {
		c.notef("%s: written as %s, the playbook's name", f.Name, names[0])
	}
}

// choose decides the override of every file.
func (c *converter) choose() error {
	for _, e := range c.entries {
		o := projconfig.Override{Upstream: e.upstream}
		if want := path.Join(path.Clean(c.old.Elixir.HouseDir), e.name); e.overlay != "" && e.overlay != want {
			o.House = strings.TrimPrefix(e.overlay, path.Clean(c.old.Elixir.HouseDir)+"/")
		}
		if e.file == "" {
			if slices.ContainsFunc(c.bare, func(p Planned) bool { return p.Name == e.name }) {
				return errf("[[elixir.files]] %s holds only another package's text but has the name of a playbook file. Give the entry a name of its own and convert again", e.name)
			}
			o.Paths, o.HasPaths = e.globs, true
		} else {
			c.chooseGlobs(e, &o)
		}
		if o.Upstream != nil || o.House != "" || o.HasPaths || o.AddPaths != nil {
			c.override(e.name, o)
		}
	}
	version := writtenBy(filepath.Join(c.Root, filepath.FromSlash(c.Rules)), c.Request.Playbook.Name, c.old.Files)
	var arriving []string
	for _, p := range c.bare {
		file, isElixir := strings.CutPrefix(p.source(), "stacks/elixir/")
		if _, set := c.old.Overrides[p.Name]; set || !isElixir || !strings.HasPrefix(file, "rules/") || c.byFile[file] != nil {
			continue
		}
		switch {
		case hadFile(version, file):
			c.override(p.Name, projconfig.Override{Skip: true})
			c.notef("%s: was left out of the list, stays out with `skip = true`", p.Name)
		case c.HandWritten(p.Name):
			c.override(p.Name, projconfig.Override{Skip: true})
			c.notef("%s: the project has a file of its own with this name, so the playbook's stays out with `skip = true`; to get it, rename yours and remove the override", p.Name)
		case c.old.Files != nil:
			c.notef("%s: not in the list, is written from now on; `skip = true` in [overrides.%q] leaves it out", p.Name, p.Name)
		case !fileio.IsFile(filepath.Join(c.Root, filepath.FromSlash(c.Rules), p.Name)):
			arriving = append(arriving, p.Name)
		}
	}
	if len(arriving) > 0 {
		c.notef("new, and loaded from now on: %s; `skip = true` in [overrides.\"<file>\"] leaves one out", strings.Join(arriving, ", "))
	}
	if c.old.OTPApp != nil && c.appFolder() == "" {
		c.notef("`otp_app` is gone, Mix names the app")
	}
	if c.umbrella() {
		c.dropCoreOverrides()
	}
	return nil
}

func (c *converter) override(name string, o projconfig.Override) {
	c.added = append(c.added, name)
	c.choices[name] = o
}

// source is the playbook file of p, "" where it has none.
func (p Planned) source() string {
	if len(p.Sources) == 0 || strings.Contains(p.Sources[len(p.Sources)-1], ":") {
		return ""
	}
	return p.Sources[len(p.Sources)-1]
}

// chooseGlobs decides whether the globs of e are the playbook's, more than those, or its own.
func (c *converter) chooseGlobs(e *ruleEntry, o *projconfig.Override) {
	lists := c.playbookLists(e)
	if slices.ContainsFunc(lists, func(list []string) bool { return sameSet(list, e.globs) }) {
		return
	}
	hasShorthand := slices.ContainsFunc(e.globs, func(g string) bool { return strings.HasPrefix(g, ":") })
	if files := c.reach(e.globs); len(files) > 0 && !hasShorthand {
		if slices.ContainsFunc(lists, func(list []string) bool { return slices.Equal(files, c.reach(list)) }) {
			c.notef("%s: its globs %s reach the same files (%d) as the playbook's, which it takes now", e.name, quoted(e.globs), len(files))
			return
		}
	}
	for _, list := range lists {
		if more := without(e.globs, list); len(list) > 0 && len(without(list, e.globs)) == 0 {
			o.AddPaths = more
			c.notef("%s: %s beside the playbook's globs, now in `add_paths`", e.name, quoted(more))
			return
		}
	}
	o.Paths, o.HasPaths, e.own = e.globs, true, true
	c.notef("%s: keeps its own globs in `paths`%s", e.name, c.leftOut(e.globs, lists[0]))
}

// playbookLists are the lists that count as the playbook's globs for e, as the project would have
// written them: the last one first, then the earlier ones and the one of today; in an umbrella also
// with the globs of a project with one app, which a copied example has.
func (c *converter) playbookLists(e *ruleEntry) [][]string {
	raw := playbookGlobs()[e.file]
	for _, p := range c.bare {
		if p.source() == "stacks/elixir/"+e.file {
			raw = append(raw, p.Playbook)
		}
	}
	layouts := []rulerequest.Layout{c.layout}
	if c.old.OTPApp != nil {
		layouts = append(layouts, rulerequest.OneApp(*c.old.OTPApp))
	}
	var lists [][]string
	for _, layout := range layouts {
		for _, list := range raw {
			lists = append(lists, layout.Fit(list))
		}
	}
	if len(lists) == 0 {
		lists = [][]string{nil} // a file of no known version, which the plan refuses
	}
	return lists
}

// leftOut tells which files of the project only one of the two lists reaches.
func (c *converter) leftOut(own, playbook []string) string {
	if c.Files == nil {
		return ""
	}
	mine, theirs := c.reach(own), c.reach(playbook)
	if len(own) == 0 {
		mine = c.Files // without globs it loads everywhere
	}
	var parts []string
	for _, side := range []struct {
		files []string
		words string
	}{{without(theirs, mine), "files only the playbook's reach: %d, such as %s"}, {without(mine, theirs), "files only its own reach: %d, such as %s"}} {
		if len(side.files) > 0 {
			parts = append(parts, fmt.Sprintf(side.words, len(side.files), side.files[0]))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "; " + strings.Join(parts, "; ")
}

// dropCoreOverrides leaves out the globs an umbrella had to write for the core files where they are
// the default now.
func (c *converter) dropCoreOverrides() {
	for _, p := range c.bare {
		o, ok := c.old.Overrides[p.Name]
		if !ok || !o.HasPaths || o.Skip || !strings.HasPrefix(p.source(), "core/") {
			continue
		}
		files := c.reach(o.Paths)
		if !sameSet(o.Paths, p.Globs) && (len(files) == 0 || !slices.Equal(files, c.reach(p.Globs))) {
			c.notef("%s: keeps its `paths`%s", p.Name, c.leftOut(o.Paths, p.Globs))
			continue
		}
		c.dropped = append(c.dropped, p.Name)
		c.notef("%s: its `paths` %s are what an umbrella gets by itself now, the override is gone", p.Name, quoted(o.Paths))
	}
}

// reach returns the files of the project that one of list matches, a shorthand standing for its
// files.
func (c *converter) reach(list []string) []string {
	key := strings.Join(list, "\x00")
	if files, ok := c.reached[key]; ok {
		return files
	}
	matchers := make([]globs.Matcher, 0, len(list))
	for _, g := range c.expand(list) {
		matchers = append(matchers, globs.Compile(g))
	}
	var files []string
	for _, f := range c.Files {
		if slices.ContainsFunc(matchers, func(m globs.Matcher) bool { return m.Match(f) }) {
			files = append(files, f)
		}
	}
	c.reached[key] = files
	return files
}

// expand returns list with the files of a shorthand in its place.
func (c *converter) expand(list []string) []string {
	var out []string
	for _, g := range list {
		if strings.HasPrefix(g, ":") {
			out = append(out, c.Request.Lists[g]...)
			continue
		}
		out = append(out, g)
	}
	return out
}

// verify reads the converted text back and compares, with one playbook, what it makes with what the
// list made: the sources, the overlay and the globs of each file. What changes by the conversion is
// noted; any other difference is an error.
func (c *converter) verify(text string) error {
	pc, err := projconfig.Parse([]byte(text))
	if err != nil {
		return errf("the file cannot be converted as it is written (%v). Move the list by hand to this form:\n\n%s", err, c.tables())
	}
	if _, _, found := pc.WithoutElixirKey(key); found {
		return errf("the conversion would leave the list in the file, because it is not written as [[elixir.files]] tables. Move it by hand to this form:\n\n%s", c.tables())
	}
	cfg, err := pc.Validate()
	if err != nil {
		return err
	}
	if err := c.sameRest(cfg); err != nil {
		return err
	}
	planned, err := c.Plan(cfg)
	if err != nil {
		return err
	}
	left := map[string]*ruleEntry{}
	for _, e := range c.entries {
		left[e.name] = e
	}
	for _, p := range planned {
		e := left[p.Name]
		delete(left, p.Name)
		if e == nil {
			continue // told as new, or not an Elixir file
		}
		sources := slices.Clone(e.upstream)
		if e.file != "" {
			sources = append(sources, "stacks/elixir/"+e.file)
		}
		if !slices.Equal(sources, p.Sources) {
			return unnamed(e.name, "sources", quoted(sources), quoted(p.Sources))
		}
		if e.overlay == "" && p.Overlay != "" {
			return errf("%s would take the overlay %s from now on, which no rule file used so far. Rename or delete that overlay and convert again", e.name, p.Overlay)
		}
		if e.overlay != p.Overlay {
			return unnamed(e.name, "overlay", e.overlay, p.Overlay)
		}
		before := c.expand(e.globs)
		gone, more := without(before, p.Globs), without(p.Globs, before)
		if len(gone)+len(more) == 0 && (len(before) == 0) == (len(p.Globs) == 0) {
			continue
		}
		if e.own {
			return unnamed(e.name, "globs", quoted(before), quoted(p.Globs))
		}
		c.noteGlobs(e.name, gone, more)
	}
	if len(left) > 0 {
		name := slices.Min(slices.Collect(maps.Keys(left)))
		if !c.umbrella() {
			return unnamed(name, "file", "written", "not written")
		}
		for _, name := range slices.Sorted(maps.Keys(left)) {
			c.notef("%s: no longer written, no app of the umbrella has a folder it is for", name)
		}
	}
	return nil
}

func (c *converter) noteGlobs(name string, gone, more []string) {
	var parts []string
	if len(more) > 0 {
		parts = append(parts, "new "+quoted(more))
	}
	if len(gone) > 0 {
		parts = append(parts, "gone "+quoted(gone))
	}
	c.notef("%s: takes the playbook's globs of this version: %s", name, strings.Join(parts, ", "))
}

func unnamed(name, what, before, after string) error {
	return errf("%s would change in a way the conversion does not know: its %s, before %s, afterwards %s. Nothing is changed; please report it", name, what, cmp.Or(before, "none"), cmp.Or(after, "none"))
}

// sameRest refuses a converted config that differs in more than what the conversion is for.
func (c *converter) sameRest(cfg *projconfig.Config) error {
	before, after := *c.old.Config, *cfg
	rest := func(cfg *projconfig.Config) map[string]projconfig.Override {
		out := map[string]projconfig.Override{}
		for name, o := range cfg.Overrides {
			if _, chosen := c.choices[name]; !chosen && !slices.Contains(c.dropped, name) {
				out[name] = o
			}
		}
		return out
	}
	modules := func(cfg *projconfig.Config) map[string][]string {
		out := maps.Clone(cfg.Modules)
		maps.DeleteFunc(out, func(stack string, list []string) bool { return stack == "elixir" || len(list) == 0 })
		return out
	}
	elixirModules := c.modules
	if c.old.Files == nil {
		elixirModules = before.Modules["elixir"]
	}
	same := maps.EqualFunc(rest(&before), rest(&after), func(a, b projconfig.Override) bool { return reflect.DeepEqual(a, b) }) &&
		maps.EqualFunc(modules(&before), modules(&after), slices.Equal[[]string]) && slices.Equal(elixirModules, after.Modules["elixir"])
	for _, cfg := range []*projconfig.Config{&before, &after} {
		cfg.Overrides, cfg.OverrideNames, cfg.Modules, cfg.OTPApp = nil, nil, nil, nil
	}
	if !same || !reflect.DeepEqual(before, after) {
		return errf("the conversion would change more of the file than the list, nothing is changed. Move the list by hand to this form:\n\n%s", c.tables())
	}
	return nil
}

// without returns the elements of list that are not in other.
func without(list, other []string) []string {
	in := map[string]bool{}
	for _, s := range other {
		in[s] = true
	}
	var out []string
	for _, s := range list {
		if !in[s] {
			out = append(out, s)
		}
	}
	return out
}

func sameSet(a, b []string) bool { return len(without(a, b)) == 0 && len(without(b, a)) == 0 }

func quoted(list []string) string {
	parts := make([]string, len(list))
	for i, s := range list {
		parts[i] = tomlString(s)
	}
	return strings.Join(parts, ", ")
}
