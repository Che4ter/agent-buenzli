package fetchrules

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/BurntSushi/toml"

	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
)

// The typed form of a buenzli.toml. It is decoded from the text only after validate (or, for a
// partial reader, the check of its tables) accepted the map, so a decoding error cannot replace a
// refusal and the refusals keep their order and words. Every table it names has
// its keys checked first, so the decoder's case-insensitive key matching never sees a key the
// validator did not allow.
type configFile struct {
	Repo      string                  `toml:"repo"`
	Ref       string                  `toml:"ref"`
	Stacks    []string                `toml:"stacks"`
	Core      *bool                   `toml:"core"`
	OTPApp    *string                 `toml:"otp_app"`
	Modules   map[string][]string     `toml:"modules"`
	Overrides map[string]overrideFile `toml:"overrides"`
	Code      map[string][]string     `toml:"code"`
	Elixir    elixirFile              `toml:"elixir"`
	Spec      *specFile               `toml:"spec"`
}

type overrideFile struct {
	Paths *[]string `toml:"paths"`
	Skip  any       `toml:"skip"`
}

type elixirFile struct {
	HouseDir  string           `toml:"house_dir"`
	EditsFile string           `toml:"edits_file"`
	Files     []elixirFileItem `toml:"files"`
}

type elixirFileItem struct {
	Name    string    `toml:"name"`
	Sources []string  `toml:"sources"`
	Paths   *[]string `toml:"paths"`
	House   *string   `toml:"house"`
}

type specFile struct {
	Specs     []string `toml:"specs"`
	Plans     []string `toml:"plans"`
	GateAllow []string `toml:"gate_allow"`
	UI        *bool    `toml:"ui"`
	Choice    string   `toml:"choice"`
	Format    int64    `toml:"format"`
}

type docsFile struct {
	Choice string `toml:"choice"`
	Format int64  `toml:"format"`
}

// elixirDefaults are the values of the [elixir] folder keys when the table leaves them out.
var elixirDefaults = map[string]string{"house_dir": "rules/house", "edits_file": "rules/upstream_edits.exs"}

// decode decodes the parsed text into v, a struct whose tables were checked. No text the checks
// accept reaches the error (the text parsed once already, and validate accepted every key and type
// the struct holds); it is kept for a check that lets a type through (a bug), reported as such and
// pinned by TestDecodeAfterTheChecksReportsADisagreement.
func (pc *ParsedConfig) decode(v any) (toml.MetaData, error) {
	md, err := tomlfile.Decode(pc.text, v)
	if err != nil {
		return md, fmt.Errorf("%s: decode after the checks accepted it: %w", ConfigName, err)
	}
	return md, nil
}

// decodeConfig is the Config of a text that validate accepted.
func (pc *ParsedConfig) decodeConfig() (*Config, error) {
	var f configFile
	md, err := pc.decode(&f)
	if err != nil {
		return nil, err
	}
	out := &Config{Repo: f.Repo, Ref: f.Ref, Stacks: f.Stacks, Core: f.Core == nil || *f.Core, OTPApp: f.OTPApp,
		Modules: map[string][]string{}, Overrides: map[string]Override{}}
	for stack, names := range f.Modules {
		if len(names) == 0 {
			names = nil // an empty list reads as no names, as before the struct decoding
		}
		out.Modules[stack] = names
	}
	out.OverrideNames = order(pc.keys, []string{"overrides"}, overrideTables(pc.raw))
	for _, name := range out.OverrideNames {
		o := f.Overrides[name]
		ov := Override{Skip: norm(o.Skip), HasSkip: md.IsDefined("overrides", name, "skip")}
		if o.Paths != nil {
			ov.Paths, ov.HasPaths = *o.Paths, true
		}
		out.Overrides[name] = ov
	}
	if len(f.Code) > 0 {
		out.Code = f.Code
		out.CodeNames = order(pc.keys, []string{"code"}, codeTable(pc.raw))
	}
	if slices.Contains(f.Stacks, "elixir") {
		out.Elixir = elixirResult(f.Elixir)
	}
	if f.Spec != nil {
		out.Spec = specResult(f.Spec)
	}
	return out, nil
}

// elixirResult is the ElixirTable of a checked [elixir] table, the defaults filled.
func elixirResult(f elixirFile) *ElixirTable {
	out := &ElixirTable{HouseDir: cmp.Or(f.HouseDir, elixirDefaults["house_dir"]), EditsFile: cmp.Or(f.EditsFile, elixirDefaults["edits_file"]), HouseDirSet: f.HouseDir != "", EditsFileSet: f.EditsFile != ""}
	for _, item := range f.Files {
		paths := []string{}
		if item.Paths != nil {
			paths = *item.Paths
		}
		out.Files = append(out.Files, ElixirFile{Name: item.Name, Sources: item.Sources, Paths: paths, House: item.House})
	}
	return out
}

// specResult is the SpecTable of a checked [spec] table.
func specResult(f *specFile) *SpecTable {
	return &SpecTable{Specs: f.Specs, Plans: f.Plans, GateAllow: f.GateAllow, UI: f.UI, Choice: choiceResult(f.Choice, f.Format)}
}

// choiceResult is the Choice of a checked `choice` and `format` (an absent choice is no answer).
func choiceResult(choice string, format int64) Choice {
	return Choice{Value: choice, Format: int(format), Set: choice != ""}
}

// Truthy is the truth value of a decoded TOML value: false, zero, "" and an empty list or table are false.
func Truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case int64:
		return t != 0
	case float64:
		return t != 0
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return true
}
