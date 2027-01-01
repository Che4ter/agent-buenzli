package fetchrules

import (
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/ownrules"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/ruleids"
	"github.com/Che4ter/agent-buenzli/core/go/rulerequest"
)

// texts puts the text of a generated file together. A file of the Elixir stack can hold other
// packages' texts before the playbook's and an overlay of the project after it.
type texts struct {
	job
	houseDir string            // the overlay folder, slash-separated and relative to the root
	edited   map[string]bool   // the sources read so far that an edit can name
	own      []ownrules.Rule   // the rules of the project that replace one of the playbook
	ownErr   error             // why own is not complete
	replaced map[string]string // ownrules.Replaced of own
	written  map[string]bool   // the ids of the playbook's rules in the texts so far
}

// newTexts returns the texts of the run, once the overlay folder is one it can take.
func (j job) newTexts() (*texts, error) {
	t := &texts{job: j, edited: map[string]bool{}, written: map[string]bool{}}
	if err := t.checkHouseDir(); err != nil {
		return nil, err
	}
	t.own, t.ownErr = ownrules.Read(j.root, j.cfg)
	t.replaced = ownrules.Replaced(t.own)
	return t, nil
}

// checkHouseDir sets the overlay folder of an Elixir project and refuses one that cannot be it.
func (t *texts) checkHouseDir() error {
	if t.req == nil {
		return nil
	}
	written := t.cfg.Elixir.HouseDir
	t.houseDir = path.Clean(written)
	if t.houseDir == "." || strings.HasPrefix(outDir+"/", t.houseDir+"/") {
		return errf("%s: [elixir] house_dir %q holds the generated files; give the overlays a folder of their own", projconfig.Name, written)
	}
	if t.cfg.Elixir.HouseDirSet && !fileio.IsDir(filepath.Join(t.root, filepath.FromSlash(t.houseDir))) {
		return errf("%s: [elixir] house_dir %q is not a folder", projconfig.Name, written)
	}
	return nil
}

// part is one source of a generated file: its line in the header and its text.
type part struct{ origin, text string }

// of returns the text of f: the frontmatter with its globs, the header and the body.
func (t *texts) of(f plannedFile) (string, error) {
	if t.req == nil || !f.isElixir() {
		text := frontmatter(f.paths) + header(t.sha, f.rel) + "\n\n" + t.annotate(f.name, f.body)
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		return text, nil
	}
	parts, err := t.parts(f)
	if err != nil {
		return "", err
	}
	var origins, bodies []string
	for _, p := range parts {
		origins = append(origins, "  "+p.origin+"\n")
		bodies = append(bodies, strings.TrimSpace(p.text)+"\n")
	}
	head := fmt.Sprintf("<!-- GENERATED v%d by %s; do not edit. Edit the playbook or %s/. Sources, in order:\n%s-->\n\n",
		headerVersion, t.req.By, t.houseDir, strings.Join(origins, ""))
	return frontmatter(f.paths) + head + strings.Join(bodies, "\n"), nil
}

// parts are the sources of f in their order: upstream, playbook, overlay.
func (t *texts) parts(f plannedFile) ([]part, error) {
	ov := t.cfg.Overrides[f.name]
	var parts []part
	for _, source := range ov.Upstream {
		pkg, name, _ := strings.Cut(source, ":")
		file := "usage-rules/" + name + ".md"
		p, ok := t.req.Package(pkg)
		if !ok {
			return nil, errf("[overrides.\"%s\"] upstream %q: the project has no package %s, or it is not fetched (`mix deps.get`)", f.name, source, pkg)
		}
		at := filepath.Join(p.Path, filepath.FromSlash(file))
		if !fileio.IsFile(at) {
			return nil, errf("[overrides.\"%s\"] upstream %q: missing source %s; run `mix deps.get` if the package is not fetched", f.name, source, at)
		}
		text, err := readText(at)
		if err != nil {
			return nil, err
		}
		if text, err = t.edit(source, text); err != nil {
			return nil, err
		}
		parts = append(parts, part{p.Name + " " + p.Version + " " + file, text})
	}
	if f.rel != "" {
		text, err := t.edit(f.rel, withoutComment(f.body))
		if err != nil {
			return nil, err
		}
		parts = append(parts, part{t.req.Playbook.Name + " " + t.sha + " " + f.rel, t.annotate(f.name, text)})
	}
	house := t.overlay(f.name)
	if house == "" {
		return parts, nil
	}
	text, err := readText(filepath.Join(t.root, filepath.FromSlash(house)))
	if err != nil {
		return nil, errf("cannot read the overlay %s: %v. Fix the file or `house` in %s", house, err, projconfig.Name)
	}
	return append(parts, part{"house - " + house, text}), nil
}

// annotate returns the playbook's text of the file name with a note at each rule that a rule of the
// project replaces.
func (t *texts) annotate(name, text string) string {
	if name == "digest.md" || strings.HasSuffix(name, "-digest.md") {
		return ruleids.AnnotateDigest(text, t.replaced)
	}
	text, ids := ruleids.Annotate(text, t.replaced)
	for _, id := range ids {
		t.written[id] = true
	}
	return text
}

// unknown says which own rules replace a rule that no text has, and that a file of them could not be read.
func (t *texts) unknown() (notes []string) {
	if t.ownErr != nil {
		notes = append(notes, fmt.Sprintf("warning: which rules this project replaces is not known for every file: %v", t.ownErr))
	}
	for _, r := range t.own {
		for _, id := range r.Replaces {
			if strings.Contains(id, "\x00") { // what Replaces leaves of a code span
				notes = append(notes, fmt.Sprintf("warning: %s in `%s` names what it replaces in backticks, where it is not read", r.ID, r.File))
			} else if !t.written[id] {
				notes = append(notes, fmt.Sprintf("warning: %s in `%s` replaces %s, which is in no generated rule file here", r.ID, r.File, id))
			}
		}
	}
	return notes
}

// overlay is the overlay of the file name, relative to the root; "" where it has none, which only
// the one with the file's own name may be.
func (t *texts) overlay(name string) string {
	named := t.cfg.Overrides[name].House
	house := path.Join(t.houseDir, cmp.Or(named, name))
	at := filepath.Join(t.root, filepath.FromSlash(house))
	if _, err := os.Stat(at); named == "" && fileio.IsNotExist(err, at) {
		return ""
	}
	return house
}

// takeOverlays returns the files of the project that have a part in planned, its overlays and the own
// rules that replace one, and a note for each overlay that no file of planned takes. Such a text is
// loaded nowhere, so its rules replace none. An overlay that is taken can name it by its path: then it
// is a text to look up and needs no note. A folder below .claude/rules is loaded as it is.
func (t *texts) takeOverlays(planned []plannedFile) (notes, sources []string) {
	if t.req != nil && !strings.HasPrefix(t.houseDir, outDir+"/") {
		taken := map[string]bool{}
		var loaded strings.Builder // the text of the overlays that are taken
		for _, f := range planned {
			if house := t.overlay(f.name); f.isElixir() && house != "" {
				taken[house] = true
				sources = append(sources, house)
				if text, err := readText(filepath.Join(t.root, filepath.FromSlash(house))); err == nil { // else the build tells of it
					loaded.WriteString(text)
				}
			}
		}
		unused := map[string]bool{}
		// a folder that cannot be read is told of by unknown
		_ = fs.WalkDir(os.DirFS(t.root), t.houseDir, func(file string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() || !strings.HasSuffix(file, ".md") || taken[file] {
				return nil
			}
			unused[file] = true
			if path.Base(file) != "README.md" && !strings.Contains(loaded.String(), file) { // that one is meant for people
				notes = append(notes, fmt.Sprintf("warning: no generated file takes %s, so its text is loaded nowhere: give it the name of an Elixir rule file that is generated here, or name it as `house` of one in [overrides] of %s. Rules of your own can stand in a file of their own in %s", file, projconfig.Name, outDir))
			}
			return nil
		})
		t.own = slices.DeleteFunc(t.own, func(r ownrules.Rule) bool { return unused[r.File] })
		t.replaced = ownrules.Replaced(t.own)
	}
	for _, r := range t.own {
		if !slices.Contains(sources, r.File) {
			sources = append(sources, r.File)
		}
	}
	return notes, sources
}

// withoutComment is the body of a playbook file without the HTML comment it may start with.
func withoutComment(body string) string {
	rest, isComment := strings.CutPrefix(strings.TrimSpace(body), "<!--")
	if !isComment {
		return body
	}
	if _, after, closed := strings.Cut(rest, "-->"); closed {
		return after
	}
	return body
}

// edit returns text after the edits of source.
func (t *texts) edit(source, text string) (string, error) {
	for _, e := range t.req.Edits {
		if !names(e, source) {
			continue
		}
		t.edited[e.Source] = true
		var err error
		if text, err = e.Apply(text); err != nil {
			return "", errf("%v", err)
		}
	}
	return text, nil
}

// names reports whether e is for source; a file of the stack also goes by its path below the
// stack's folder.
func names(e rulerequest.Edit, source string) bool {
	return e.Source == source || "stacks/elixir/"+e.Source == source
}

// checkEdits refuses an edit of a source that no file took.
func (t *texts) checkEdits() error {
	if t.req == nil {
		return nil
	}
	if i := slices.IndexFunc(t.req.Edits, func(e rulerequest.Edit) bool { return !t.edited[e.Source] }); i >= 0 {
		return errf("%v", t.req.Edits[i].Unused())
	}
	return nil
}
