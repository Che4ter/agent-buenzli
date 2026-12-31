// Package ownrules reads the rules a project writes itself and says which rules of the playbook they
// replace.
package ownrules

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/ruleids"
)

// maxReadBytes caps the read of a rule file, as fetch-rules does.
const maxReadBytes = 1024 * 1024

// Rule is a rule line of the project that replaces others.
type Rule struct {
	ID, File string // the file is slash-separated and relative to the project
	Replaces []string
}

// Of is Read for the project at root with its buenzli.toml. When that cannot be read or is refused, it
// returns the error with the rules below .claude/rules.
func Of(root string) ([]Rule, error) {
	parsed, err := projconfig.Read(root)
	var cfg *projconfig.Config
	if err == nil && parsed != nil {
		cfg, err = parsed.Validate()
	}
	if err != nil {
		cfg = nil
	}
	own, readErr := Read(root, cfg)
	if err == nil {
		err = readErr
	}
	return own, err
}

// Read returns the rule lines of the project at root that replace others: those of the .md files
// below .claude/rules that no generator wrote, then those of the overlays of an Elixir project. cfg is
// the project's config, nil for none. A retired rule replaces nothing. A link in one of the folders is
// not read. With an error, which is the first one, it returns the rules of the files it could read.
func Read(root string, cfg *projconfig.Config) ([]Rule, error) {
	const rules = ".claude/rules"
	folders := []string{rules}
	if cfg != nil && cfg.Elixir != nil {
		if house := path.Clean(cfg.Elixir.HouseDir); !strings.HasPrefix(house, rules+"/") {
			folders = append(folders, house)
		}
	}
	var own []Rule
	var first error
	for _, folder := range folders {
		if !fileio.IsDir(filepath.Join(root, filepath.FromSlash(folder))) {
			continue
		}
		err := fs.WalkDir(os.DirFS(root), folder, func(file string, d fs.DirEntry, err error) error {
			if err == nil && (!d.Type().IsRegular() || !strings.HasSuffix(file, ".md")) {
				return nil
			}
			var replacing []Rule
			if err == nil {
				replacing, err = ofFile(root, file)
			}
			if err != nil && first == nil {
				first = fmt.Errorf("%s: %w", file, err)
			}
			own = append(own, replacing...)
			return nil
		})
		if err != nil && first == nil {
			first = err
		}
	}
	return own, first
}

// ofFile returns the rule lines of file, slash-separated and relative to root, that replace others;
// none for a generated file.
func ofFile(root, file string) ([]Rule, error) {
	data, err := fileio.Read(filepath.Join(root, filepath.FromSlash(file)), maxReadBytes)
	if err != nil {
		return nil, err
	}
	text := string(data)
	if header, _ := mdscan.GeneratedHeader(text); header != "" || mdscan.OlderGeneratorHeader(text) {
		return nil, nil
	}
	var own []Rule
	for _, l := range ruleids.Parse(text) {
		if replaces := l.Replaces(); replaces != nil && !l.Retired {
			own = append(own, Rule{ID: l.ID, File: file, Replaces: replaces})
		}
	}
	return own, nil
}

// Replaced returns the ids that own replaces, each with the own rules that do, as
// "OWN-01 in `rules/own.md`", in the order of own. In a file name, "?" stands for a backtick and for a
// character that does not print.
func Replaced(own []Rule) map[string]string {
	by := map[string][]string{}
	plain := func(r rune) rune {
		if r == '`' || !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}
	for _, r := range own {
		name := r.ID + " in `" + strings.Map(plain, r.File) + "`"
		for _, id := range r.Replaces {
			if !slices.Contains(by[id], name) {
				by[id] = append(by[id], name)
			}
		}
	}
	out := make(map[string]string, len(by))
	for id, names := range by {
		out[id] = strings.Join(names, ", ")
	}
	return out
}
