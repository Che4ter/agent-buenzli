package refresh

import (
	"cmp"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/ruleids"
)

// Replaced is a rule that own rules of the project replace, and that is not what it was when they
// were written.
type Replaced struct {
	ID  string   // as the own rule writes it
	Now string   // what the refresh did to it, or that no rule has this id
	By  []string // the own rules, each as "<id> in <file>"
}

// ownRule is a rule line of the project that replaces others.
type ownRule struct {
	ID, File string // the file is slash-separated and relative to the project
	Replaces []string
}

// ownRules returns the rule lines of the project at root that replace others: those of the .md files
// below .claude/rules that no generator wrote, then those of the house overlays that the files of an
// Elixir project take. Links in the rules folder are not read.
func ownRules(root string) ([]ownRule, error) {
	var own []ownRule
	add := func(file string) error {
		data, err := fileio.Read(filepath.Join(root, filepath.FromSlash(file)), fetchrules.MaxReadBytes)
		if err != nil {
			return err
		}
		text := string(data)
		if header, _ := mdscan.GeneratedHeader(text); header != "" || mdscan.OlderGeneratorHeader(text) {
			return nil
		}
		for _, l := range ruleids.Parse(text) {
			if replaces := l.Replaces(); replaces != nil {
				own = append(own, ownRule{ID: l.ID, File: file, Replaces: replaces})
			}
		}
		return nil
	}
	const rules = ".claude/rules"
	if fileio.IsDir(filepath.Join(root, filepath.FromSlash(rules))) {
		err := fs.WalkDir(os.DirFS(root), rules, func(file string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() || !strings.HasSuffix(file, ".md") {
				return err
			}
			return add(file)
		})
		if err != nil {
			return nil, err
		}
	}
	overlays, err := houseOverlays(root)
	if err != nil {
		return nil, err
	}
	for _, file := range overlays {
		if err := add(file); err != nil && !fileio.IsNotExist(err, filepath.Join(root, filepath.FromSlash(file))) {
			return nil, err
		}
	}
	return own, nil
}

// houseOverlays returns the overlay of each rule file that the buenzli.toml at root configures for
// Elixir, slash-separated and relative to root; not each has to exist. Without that file, or with
// another stack, there is none.
func houseOverlays(root string) ([]string, error) {
	parsed, err := projconfig.Read(root)
	if err != nil || parsed == nil {
		return nil, err
	}
	cfg, err := parsed.Validate()
	if err != nil || cfg.Elixir == nil {
		return nil, err
	}
	var files []string
	for _, f := range cfg.Elixir.Files {
		name := f.Name
		if f.House != nil {
			name = *f.House
		}
		if file := path.Join(cfg.Elixir.HouseDir, name); !slices.Contains(files, file) {
			files = append(files, file)
		}
	}
	return files, nil
}

// replacedRules returns the rules that own replaces and that differ between before and after, or are
// in neither, by id.
func replacedRules(own []ownRule, before, after map[string]string) []Replaced {
	var out []Replaced
	for _, rule := range own {
		by := rule.ID + " in " + rule.File
		for _, id := range rule.Replaces {
			if i := slices.IndexFunc(out, func(r Replaced) bool { return r.ID == id }); i >= 0 {
				if !slices.Contains(out[i].By, by) {
					out[i].By = append(out[i].By, by)
				}
			} else if now := replacedNow(id, before, after); now != "" {
				out = append(out, Replaced{ID: id, Now: now, By: []string{by}})
			}
		}
	}
	slices.SortFunc(out, func(a, b Replaced) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// replacedNow says what became of the rule id, "" for one that is as it was, or new.
func replacedNow(id string, before, after map[string]string) string {
	old, was := before[id]
	text, is := after[id]
	switch {
	case !was && !is:
		return "unknown: in no rule file here, before or after"
	case !is:
		return "gone"
	case !was || old == text:
		return ""
	case strings.HasPrefix(text, "Retired:"):
		return "retired"
	}
	return "changed"
}
