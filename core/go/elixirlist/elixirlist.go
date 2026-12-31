// Package elixirlist reads the buenzli.toml of an Elixir project that lists each of its rule files
// in [[elixir.files]], the form up to version 0.14. Package projconfig refuses that list. Every
// function here also takes a config without it, so a caller that has to understand both asks only here.
package elixirlist

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// key is the list in the [elixir] table.
const key = "files"

// File is one [[elixir.files]] table.
type File struct {
	Name    string
	Sources []string
	Paths   []string
	House   *string // nil when not set
}

// Config is a validated buenzli.toml and its list; Files is nil for a config without one.
type Config struct {
	*projconfig.Config
	Files []File
}

// An Error is the refusal of the list; its text names the file, the entry and what is allowed.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

// Kind is errkind.Refused: the message says what was refused.
func (e *Error) Kind() errkind.Kind { return errkind.Refused }

func errf(format string, a ...any) *Error {
	return &Error{projconfig.Name + ": " + fmt.Sprintf(format, a...)}
}

var (
	fileKeys = []string{"house", "name", "paths", "sources"}
	fileName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*\.md$`)
)

// Load reads and validates <root>/buenzli.toml as projconfig.Load does, with its errors, and
// the list too.
func Load(root string) (*Config, error) {
	pc, err := projconfig.Open(root)
	if err != nil {
		return nil, err
	}
	return Validate(pc)
}

// LoadConverted is projconfig.Load, but a config that still has the list is refused with the
// command that converts it.
func LoadConverted(root string) (*projconfig.Config, error) {
	pc, err := projconfig.Open(root)
	if err != nil {
		return nil, err
	}
	if _, _, found := pc.WithoutElixirKey(key); found {
		return nil, errf("this version no longer reads [[elixir.files]]: run `mix buenzli.rules_sync --convert`, it rewrites the file and prints what it kept")
	}
	return pc.Validate()
}

// LoadBefore is Load for who asks what a config with the list needs of the project: each entry stands
// as an override with its upstream texts and its globs, so one reader serves both forms.
func LoadBefore(root string) (*projconfig.Config, error) {
	cfg, err := Load(root)
	if err != nil {
		return nil, err
	}
	out := *cfg.Config
	out.Overrides = maps.Clone(out.Overrides)
	if out.Overrides == nil {
		out.Overrides = map[string]projconfig.Override{}
	}
	out.OverrideNames = slices.Clone(out.OverrideNames)
	for _, f := range cfg.Files {
		upstream := slices.DeleteFunc(slices.Clone(f.Sources), func(s string) bool { return !strings.Contains(s, ":") })
		out.OverrideNames = append(out.OverrideNames, f.Name)
		out.Overrides[f.Name] = projconfig.Override{Upstream: upstream, Paths: f.Paths, HasPaths: true}
	}
	return &out, nil
}

// ConvertByHand is the step of a move by hand that brings the config along.
const ConvertByHand = "run `mix buenzli.rules_sync --convert` (it brings a " + projconfig.Name + " written before 0.15 to the new form)"

// NeedsList reports whether the release pin reads the Elixir files only from the list. A pin that is
// no version, and the version of this binary, which reads the short form, do not.
func NeedsList(pin string) bool {
	_, err := versions.Parse(pin)
	return err == nil && !versions.AtLeastMinor(pin, 0, 15) && strings.TrimPrefix(pin, "v") != version.String()
}

// Validate is projconfig.Parsed.Validate for a config with or without the list. A refusal is a
// *projconfig.Error, or an *Error for the list.
func Validate(pc *projconfig.Parsed) (*Config, error) {
	list, rest, found := pc.WithoutElixirKey(key)
	cfg, err := rest.Validate()
	if err != nil {
		return nil, err
	}
	if !found {
		return &Config{Config: cfg}, nil
	}
	files, err := checkFiles(list, cfg)
	if err != nil {
		return nil, err
	}
	if cfg.Core && cfg.OTPApp == nil {
		return nil, errf("[[elixir.files]] with core rules needs `otp_app = \"<otp_app>\"`: it replaces `my_app` in the core globs")
	}
	return &Config{Config: cfg, Files: files}, nil
}

// Names returns the names of the entries of the list as they are written, "" for an entry without
// one; none for an absent file. It validates nothing.
func Names(pc *projconfig.Parsed) []string {
	value, _, _ := pc.WithoutElixirKey(key)
	list, _ := value.([]any)
	var names []string
	for _, entry := range list {
		table, _ := entry.(map[string]any)
		name, _ := table["name"].(string)
		names = append(names, name)
	}
	return names
}

// checkFiles checks the list of a config whose other parts are valid, and returns it typed.
func checkFiles(value any, cfg *projconfig.Config) ([]File, error) {
	list, isList := value.([]any)
	if !isList {
		return nil, errf("[elixir] `files` must be [[elixir.files]] tables")
	}
	if len(cfg.Modules["elixir"]) > 0 {
		return nil, errf("[modules] elixir and [[elixir.files]] do not go together: the list names the modules too")
	}
	var others []string
	for _, stack := range cfg.Stacks {
		if stack != "elixir" {
			others = append(others, stack)
		}
	}
	files := make([]File, 0, len(list))
	seen := map[string]bool{}
	for i, entry := range list {
		table, isTable := entry.(map[string]any)
		if !isTable {
			return nil, errf("[elixir] `files` must be [[elixir.files]] tables")
		}
		f, err := checkFile(i, table, others)
		if err != nil {
			return nil, err
		}
		if seen[f.Name] {
			return nil, errf("[[elixir.files]] %s: duplicate name", pycompat.Repr(f.Name))
		}
		seen[f.Name] = true
		files = append(files, f)
	}
	for _, name := range cfg.OverrideNames {
		o := cfg.Overrides[name]
		if seen[name] {
			return nil, errf("[overrides.\"%s\"] names an [[elixir.files]] file: set its `paths` in [[elixir.files]] (the mix task writes it)", name)
		}
		if o.AddPaths != nil || o.Upstream != nil || o.House != "" {
			return nil, errf("[overrides.\"%s\"] allows only `paths` and `skip` beside [[elixir.files]]", name)
		}
	}
	return files, nil
}

// checkFile checks the entry at index i: its name (others are the listed stacks whose output names
// it must not take), its keys, `sources`, `paths` and `house`.
func checkFile(i int, table map[string]any, others []string) (File, error) {
	name, isString := table["name"].(string)
	if !isString || !fileName.MatchString(name) {
		return File{}, errf("[[elixir.files]] #%d: `name` must be a file name such as liveview.md (a-z, 0-9, then also _ . -, ending .md), got %s", i+1, pycompat.Repr(table["name"]))
	}
	refused := func(format string, a ...any) (File, error) {
		return File{}, errf("[[elixir.files]] %s: %s", pycompat.Repr(name), fmt.Sprintf(format, a...))
	}
	for _, prefix := range append([]string{"core"}, others...) {
		if strings.HasPrefix(name, prefix+"-") {
			return refused("the name collides with the %s-*.md files that fetch-rules writes; pick another name", prefix)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(table)) {
		if !slices.Contains(fileKeys, k) {
			return refused("unknown key %s; allowed: %s", pycompat.Repr(k), strings.Join(fileKeys, ", "))
		}
	}
	f := File{Name: name}
	var ok bool
	if f.Sources, ok = stringList(table["sources"]); !ok || len(f.Sources) == 0 {
		return refused("`sources` must be a non-empty list of strings")
	}
	if v, set := table["paths"]; set {
		if f.Paths, ok = stringList(v); !ok {
			return refused("`paths` must be a list of strings")
		}
	}
	for _, p := range f.Paths {
		if strings.HasPrefix(p, ":") && p != projconfig.ObanWorkers {
			return refused("unknown `paths` shorthand %s; the only shorthand is %s", pycompat.Repr(p), projconfig.ObanWorkers)
		}
	}
	if v, set := table["house"]; set {
		house, isString := v.(string)
		if !isString {
			return refused("`house` must be a string")
		}
		f.House = &house
	}
	return f, nil
}

// stringList is v as a list of strings; ok is false for anything else.
func stringList(v any) (out []string, ok bool) {
	list, isList := v.([]any)
	for _, x := range list {
		s, isString := x.(string)
		if !isString {
			return nil, false
		}
		out = append(out, s)
	}
	return out, isList
}
