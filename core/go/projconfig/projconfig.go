// Package projconfig reads a project's buenzli.toml: the one reader, for the rule generator, the
// hooks, the setup check and the commands. Load validates the whole file; Read parses it once and
// leaves it to the caller which table to validate (Validate, Spec, Choices, RefreshAuto) or to take
// the values as they are written (Written).
//
// The refusals are the messages of fetch-rules 0.4.0, byte for byte, down to the Python form of a
// quoted value (core/go/pycompat); consumers' scripts pin them.
package projconfig

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
)

// Names of the config contract: the config file names and the key sets.
const (
	// Name is the one rule config of a project, at the project root.
	Name      = "buenzli.toml"
	oldConfig = ".claude/buenzli.toml"
	migrate   = "the 0.4.0 entry of CHANGELOG.md"
)

// An Error is the refusal of a buenzli.toml; its text names the file, the key and what is allowed.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

// Kind is errkind.Refused: the message says what was refused.
func (e *Error) Kind() errkind.Kind { return errkind.Refused }

func errf(format string, a ...any) *Error { return &Error{fmt.Sprintf(format, a...)} }

// Override is one `[overrides."<file>"]` table.
type Override struct {
	Paths    []string // in place of the playbook's globs
	HasPaths bool
	AddPaths []string // beside the playbook's globs; never set together with Paths
	Skip     bool     // whether `skip` has any value but false, zero or an empty one; it wins over every other key
	// Upstream names the texts of other packages that come before the playbook's own, each as
	// "<package>:<name>"; House is the overlay in place of the one with the file's name ("" for that
	// one). Only a config that lists "elixir" has them, and only for a file of that stack.
	Upstream []string
	House    string
}

// ElixirTable is the validated `[elixir]` table with the defaults filled.
type ElixirTable struct {
	HouseDir  string
	EditsFile string
	// HouseDirSet is whether buenzli.toml wrote `house_dir`: a written one must exist, the default may not.
	HouseDirSet bool
	// EditsFileSet is whether buenzli.toml wrote `edits_file`: a written one must exist, the default may not.
	EditsFileSet bool
}

// SpecTable is the validated `[spec]` table: the globs of `buenzli spec-check` and the spec hook.
// A key that is not set stays nil (the reader applies its default).
type SpecTable struct {
	Specs, Plans, GateAllow []string
	UI                      *bool // `ui`; nil when not set; read it through HasUI
	Choice                  Choice
}

// HasUI reports whether the project has a UI: true unless the table sets `ui = false` (a nil table
// or an unset key is a UI). Without one, core-spec.md is written with its no-ui text (SelectUI) and
// spec-check asks for SPEC-10 in place of SPEC-01.
func (st *SpecTable) HasUI() bool { return st == nil || st.UI == nil || *st.UI }

// Choice is the recorded answer of one offer (`choice` and `format` of [docs] or [spec]); Set is
// false when the table or both keys are absent.
type Choice struct {
	Value  string // "own" or "playbook"
	Format int    // a positive integer
	Set    bool
}

// Choices is the recorded answers of the docs and the spec offer.
type Choices struct{ Docs, Spec Choice }

// Config is a validated buenzli.toml.
type Config struct {
	Repo, Ref string // empty when "elixir" is listed
	Stacks    []string
	Core      bool
	OTPApp    *string // nil when not set; only with "elixir" listed
	Modules   map[string][]string
	// OverrideNames is the document order of the override tables.
	OverrideNames []string
	Overrides     map[string]Override
	// Code maps a stack to the package-folder globs of [code] (nil when the table is absent);
	// CodeNames is the document order of its keys.
	Code      map[string][]string
	CodeNames []string
	Elixir    *ElixirTable // set only when "elixir" is listed
	Spec      *SpecTable   // set only when the [spec] table is present
}

// Load reads and validates <root>/buenzli.toml. Every refusal is an *Error; a file that cannot be
// read as a file or is not UTF-8 is an error for which IsReadFailure is true.
func Load(root string) (*Config, error) {
	pc, err := Open(root)
	if err != nil {
		return nil, err
	}
	return pc.Validate()
}

// Open is Load without the validation: the file has to be there, at its place, and to parse.
func Open(root string) (*Parsed, error) {
	if _, err := os.Lstat(filepath.Join(root, oldConfig)); err == nil {
		return nil, errf("%s is no longer read: the config is %s at the project root (%s describes the move)", oldConfig, Name, migrate)
	}
	data, err := readConfigFile(root)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// LoadSpec reads <root>/buenzli.toml with the same reader as Load but validates only the `[spec]`
// table (and the top-level keys): the spec phase needs no rule config, and a refusal that concerns
// the rule files (a module name, a stack, a stale .claude/buenzli.toml) never reaches it. An absent
// file or an absent table is (nil, nil). It is Read, then Parsed.Spec.
func LoadSpec(root string) (*SpecTable, error) {
	pc, err := Read(root)
	if err != nil {
		return nil, err
	}
	return pc.Spec()
}

// Parsed is a buenzli.toml parsed once, its top-level keys checked once. Validate, Spec and
// Choices each validate their part from the one parse. A nil *Parsed is an absent file: no
// tables, no answers.
type Parsed struct {
	text   string // the parsed text, decoded into the result types once its tables are checked
	raw    map[string]any
	keys   []toml.Key
	topErr error // the top-level key check, done once by Parse
}

// Read reads and parses <root>/buenzli.toml; an absent file is (nil, nil). Reading and
// decoding fail as Load does.
func Read(root string) (*Parsed, error) {
	path := filepath.Join(root, Name)
	if _, err := os.Lstat(path); fileio.IsNotExist(err, path) {
		return nil, nil
	}
	data, err := readConfigFile(root)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse decodes the text of a buenzli.toml and checks its top-level keys, once. A text that
// does not parse is an *Error; invalid UTF-8 is an error for which IsReadFailure is true.
// The key check's refusal is kept and returned by Validate, Spec, Choices and RefreshAuto alike, so
// that Written still tells what stands in the file.
func Parse(data []byte) (*Parsed, error) {
	if !utf8.Valid(data) {
		return nil, &pycompat.DecodeError{Data: data}
	}
	if strings.HasPrefix(string(data), "\ufeff") {
		// a leading BOM is refused although the TOML parser would strip it; kept byte-identical with 0.4.0 output, tests pin it
		return nil, errf("%s: Invalid statement (at line 1, column 1)", Name)
	}
	var raw map[string]any
	md, err := tomlfile.Decode(string(data), &raw)
	if err != nil {
		return nil, errf("%s: %s", Name, strings.TrimSpace(err.Error()))
	}
	norm(raw)
	if raw == nil {
		raw = map[string]any{}
	}
	return &Parsed{text: string(data), raw: raw, keys: md.Keys(), topErr: topKeysErr(raw)}, nil
}

// WithoutElixirKey returns the value of key in the [elixir] table and the config without that key;
// found is false, and rest is pc, where the table does not have it. It is for the reader of a key that
// this package refuses.
func (pc *Parsed) WithoutElixirKey(key string) (value any, rest *Parsed, found bool) {
	if pc == nil {
		return nil, pc, false
	}
	table, _ := pc.raw["elixir"].(map[string]any)
	value, found = table[key]
	if !found {
		return nil, pc, false
	}
	table = maps.Clone(table)
	delete(table, key)
	without := *pc
	without.raw = maps.Clone(pc.raw)
	without.raw["elixir"] = table
	return value, &without, true
}

// Validate is the full validation of Load on the parsed text; a nil config (an absent file) is
// Load's "not found" refusal.
func (pc *Parsed) Validate() (*Config, error) {
	if pc == nil {
		return nil, errf("%s not found", Name)
	}
	if pc.topErr != nil {
		return nil, pc.topErr
	}
	if err := validate(pc.raw, pc.keys); err != nil {
		return nil, err
	}
	return pc.decodeConfig()
}

// Spec validates only the [spec] table (nil when absent).
func (pc *Parsed) Spec() (*SpecTable, error) {
	if pc == nil {
		return nil, nil
	}
	if pc.topErr != nil {
		return nil, pc.topErr
	}
	v, ok := pc.raw["spec"]
	if !ok {
		return nil, nil
	}
	if err := checkSpec(v); err != nil {
		return nil, err
	}
	var f struct {
		Spec specFile `toml:"spec"`
	}
	if err := pc.decode(&f); err != nil {
		return nil, err
	}
	return specResult(&f.Spec), nil
}

// RefreshAuto is `auto` of the [refresh] table, validating that table only; false without it.
func (pc *Parsed) RefreshAuto() (bool, error) {
	if pc == nil {
		return false, nil
	}
	if pc.topErr != nil {
		return false, pc.topErr
	}
	v, ok := pc.raw["refresh"]
	if !ok {
		return false, nil
	}
	if err := checkRefresh(v); err != nil {
		return false, err
	}
	table, _ := v.(map[string]any) // a table: checkRefresh accepted it
	auto, _ := table["auto"].(bool)
	return auto, nil
}

// Choices validates only the [docs] and [spec] answers.
func (pc *Parsed) Choices() (Choices, error) {
	if pc == nil {
		return Choices{}, nil
	}
	if pc.topErr != nil {
		return Choices{}, pc.topErr
	}
	if v, ok := pc.raw["docs"]; ok {
		if err := checkDocs(v); err != nil {
			return Choices{}, err
		}
	}
	if v, ok := pc.raw["spec"]; ok {
		if err := checkSpec(v); err != nil {
			return Choices{}, err
		}
	}
	var f struct {
		Docs docsFile `toml:"docs"`
		Spec specFile `toml:"spec"`
	}
	if err := pc.decode(&f); err != nil {
		return Choices{}, err
	}
	return Choices{Docs: choiceResult(f.Docs.Choice, f.Docs.Format), Spec: choiceResult(f.Spec.Choice, f.Spec.Format)}, nil
}

// readConfigFile reads <root>/buenzli.toml: a missing, oversized or irregular file is an *Error; a
// folder and any other read failure is an *pycompat.OSError.
func readConfigFile(root string) ([]byte, error) {
	path := filepath.Join(root, Name)
	data, err := fileio.Read(path, MaxBytes)
	var big *fileio.TooLargeError
	switch {
	case err == nil:
		return data, nil
	case fileio.IsNotExist(err, path):
		return nil, errf("%s not found under %s", Name, root)
	case errors.As(err, &big):
		return nil, errf("%s is larger than %d bytes", Name, MaxBytes)
	case errors.Is(err, fileio.ErrNotRegular):
		if info, serr := os.Stat(path); serr == nil && info.IsDir() {
			return nil, &pycompat.OSError{Path: path, Err: syscall.EISDIR} // a folder answers like a failed open (kept byte-identical with 0.4.0 output; tests pin it)
		}
		return nil, errf("%s is not a regular file", Name)
	}
	return nil, &pycompat.OSError{Path: path, Err: err}
}

// MaxBytes caps the read of a buenzli.toml (rule INPUT-03). A FIFO or a device is never opened for a
// blocking read (core/go/fileio).
const MaxBytes = 1024 * 1024

// IsReadFailure reports whether err says that a file could not be read or its bytes could not be
// decoded (a config that is a folder or unreadable, a text that is not UTF-8), as opposed to a
// refusal of its content (an *Error).
func IsReadFailure(err error) bool {
	var call *pycompat.OSError
	var decode *pycompat.DecodeError
	return errors.As(err, &call) || errors.As(err, &decode)
}

// norm rewrites BurntSushi's []map[string]any (array of tables) to []any, in place.
func norm(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = norm(x)
		}
		return t
	case []map[string]any:
		out := make([]any, len(t))
		for i, m := range t {
			out[i] = norm(m)
		}
		return out
	case []any:
		for i, x := range t {
			t[i] = norm(x)
		}
		return t
	}
	return v
}
