package fetchrules

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// Names of the config contract (the 0.4.0 Python script's CONFIG, OLD_CONFIG and key sets).
const (
	// ConfigName is the one rule config of a project, at the project root.
	ConfigName = "buenzli.toml"
	oldConfig  = ".claude/buenzli.toml"
	migrate    = "the 0.4.0 entry of CHANGELOG.md"
)

var (
	topKeys         = []string{"repo", "ref", "stacks", "core", "otp_app", "modules", "overrides", "elixir", "spec", "docs"}
	specKeys        = []string{"specs", "plans", "gate_allow", "choice", "format"}
	docsKeys        = []string{"choice", "format"}
	elixirKeys      = []string{"house_dir", "edits_file", "files"}
	elixirFileKeys  = []string{"name", "sources", "paths", "house"}
	pathsShorthands = []string{":oban_workers"}

	nameRe       = regexp.MustCompile(`^[a-z0-9_-]+$`)
	appNameRe    = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	outNameRe    = regexp.MustCompile(`^[a-z0-9_-]+\.md$`)
	elixirFileRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*\.md$`)
)

// Error is a config, fetch or usage error (exit 2).
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func errf(format string, a ...any) *Error { return &Error{fmt.Sprintf(format, a...)} }

// Override is one `[overrides."<file>"]` table. Skip stays the raw TOML value: 0.4.0 tests its
// truthiness only (see Truthy).
type Override struct {
	Paths    []string
	HasPaths bool
	Skip     any
	HasSkip  bool
}

// ElixirFile is one `[[elixir.files]]` table of a validated config.
type ElixirFile struct {
	Name    string
	Sources []string
	Paths   []string
	House   *string
}

// ElixirTable is the validated `[elixir]` table with the defaults filled.
type ElixirTable struct {
	HouseDir  string
	EditsFile string
	Files     []ElixirFile
}

// SpecTable is the validated `[spec]` table: the globs of `buenzli spec-check` and the spec hook.
// A key that is not set stays nil (the reader applies its default).
type SpecTable struct {
	Specs, Plans, GateAllow []string
	Choice                  Choice
}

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
	OtpApp    *string
	Modules   map[string][]string
	// OverrideNames is the document order of the override tables (the 0.4.0 dict order).
	OverrideNames []string
	Overrides     map[string]Override
	Elixir        *ElixirTable // set only when "elixir" is listed
	Spec          *SpecTable   // set only when the [spec] table is present
}

// Load reads and validates <root>/buenzli.toml, raising *Error for every refusal and for any
// condition 0.4.0 reported as an unexpected exception (a panic carries it for Main).
func Load(root string) (*Config, error) {
	if _, err := os.Lstat(filepath.Join(root, oldConfig)); err == nil {
		return nil, errf("%s is no longer read: the config is %s at the project root (%s describes the move)", oldConfig, ConfigName, migrate)
	}
	data, err := readConfigFile(root)
	if err != nil {
		return nil, err
	}
	pc, err := ParseConfig(data, filepath.Join(root, ConfigName))
	if err != nil {
		return nil, err
	}
	return pc.Validate()
}

// LoadSpec reads <root>/buenzli.toml with the same reader as Load but validates only the `[spec]`
// table (and the top-level keys): the spec phase needs no rule config, and a refusal that concerns
// the rule files (a module name, a stack, a stale .claude/buenzli.toml) never reaches it. An absent
// file or an absent table is (nil, nil). It is ReadConfig, then ParsedConfig.Spec.
func LoadSpec(root string) (*SpecTable, error) {
	pc, err := ReadConfig(root)
	if err != nil {
		return nil, err
	}
	return pc.Spec()
}

// ParsedConfig is a buenzli.toml parsed once, its top-level keys checked once. Validate, Spec and
// Choices each validate their part from the one parse. A nil *ParsedConfig is an absent file: no
// tables, no answers.
type ParsedConfig struct {
	raw    map[string]any
	keys   []toml.Key
	topErr error // the top-level key check, done once by ParseConfig
}

// ReadConfig reads and parses <root>/buenzli.toml; an absent file is (nil, nil). Reading and
// decoding fail as Load does (an *Error, or a panic for what 0.4.0 let escape).
func ReadConfig(root string) (*ParsedConfig, error) {
	if _, err := os.Lstat(filepath.Join(root, ConfigName)); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	data, err := readConfigFile(root)
	if err != nil {
		return nil, err
	}
	return ParseConfig(data, filepath.Join(root, ConfigName))
}

// ParseConfig decodes the text of a buenzli.toml and checks its top-level keys, once. A text that
// does not parse is an *Error; invalid UTF-8 panics with what 0.4.0 let escape (Main answers it).
// The key check's refusal is kept and returned by Validate, Spec and Choices alike, so a lenient
// reader (the setup check) still sees the parsed tables. path names where the bytes came from; it
// is not kept, since the refusals keep the 0.4.0 prefix "buenzli.toml: ".
func ParseConfig(data []byte, path string) (*ParsedConfig, error) {
	if !utf8.Valid(data) {
		panic(&pyDecodeError{data: data})
	}
	if strings.HasPrefix(string(data), "\ufeff") {
		// tomllib refuses a leading BOM; BurntSushi strips it silently.
		return nil, errf("%s: Invalid statement (at line 1, column 1)", ConfigName)
	}
	var raw map[string]any
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, errf("%s: %s", ConfigName, tomlDetail(err))
	}
	norm(raw)
	if raw == nil {
		raw = map[string]any{}
	}
	return &ParsedConfig{raw: raw, keys: md.Keys(), topErr: topKeysErr(raw)}, nil
}

// Raw is the decoded table, for a lenient reader that reads single values itself (nil for an
// absent file). It is the parser's map: do not change it.
func (pc *ParsedConfig) Raw() map[string]any {
	if pc == nil {
		return nil
	}
	return pc.raw
}

// Validate is the full validation of Load on the parsed text; a nil config (an absent file) is
// Load's "not found" refusal.
func (pc *ParsedConfig) Validate() (*Config, error) {
	if pc == nil {
		return nil, errf("%s not found", ConfigName)
	}
	if pc.topErr != nil {
		return nil, pc.topErr
	}
	return validate(pc.raw, pc.keys)
}

// Spec validates only the [spec] table (nil when absent).
func (pc *ParsedConfig) Spec() (*SpecTable, error) {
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
	return specTable(v)
}

// Choices validates only the [docs] and [spec] answers.
func (pc *ParsedConfig) Choices() (Choices, error) {
	var out Choices
	if pc == nil {
		return out, nil
	}
	if pc.topErr != nil {
		return out, pc.topErr
	}
	var err error
	if v, ok := pc.raw["docs"]; ok {
		if out.Docs, err = docsChoice(v); err != nil {
			return Choices{}, err
		}
	}
	if v, ok := pc.raw["spec"]; ok {
		t, err := specTable(v)
		if err != nil {
			return Choices{}, err
		}
		out.Spec = t.Choice
	}
	return out, nil
}

// topKeysErr is the one top-level key check: the removed `core_stack` with its migration hint,
// then any other unknown key.
func topKeysErr(cfg map[string]any) error {
	if _, ok := cfg["core_stack"]; ok {
		return errf("%s: `core_stack` was removed in 0.4.0: list \"elixir\" in `stacks` with `otp_app` and run `mix buenzli.rules_sync`, which writes the core rules too (%s describes the conversion)", ConfigName, migrate)
	}
	if unknown := unknownKeys(cfg, topKeys); len(unknown) > 0 {
		return errf("%s: unknown key(s) %s; allowed: %s", ConfigName, reprList(unknown), sortedAllowed(topKeys))
	}
	return nil
}

// docsChoice validates the [docs] table.
func docsChoice(raw any) (Choice, error) {
	table, ok := raw.(map[string]any)
	if !ok {
		return Choice{}, errf("%s: `docs` must be the [docs] table", ConfigName)
	}
	if unknown := unknownKeys(table, docsKeys); len(unknown) > 0 {
		return Choice{}, errf("%s: [docs]: unknown key(s) %s; allowed: %s", ConfigName, reprList(unknown), sortedAllowed(docsKeys))
	}
	return choiceKeys("docs", table)
}

// choiceKeys reads `choice` and `format` of a table whose unknown keys were already refused.
// `choice` alone is an answer without a format version; `format` alone records no answer and is
// refused (owner ruling: a config error naming the missing key, like the other invalid answers).
func choiceKeys(name string, table map[string]any) (Choice, error) {
	var c Choice
	if v, ok := table["choice"]; ok {
		s, isStr := v.(string)
		if !isStr || (s != "own" && s != "playbook") {
			return Choice{}, errf("%s: [%s] `choice` must be \"own\" or \"playbook\", got %s", ConfigName, name, reprValue(v, nil))
		}
		c.Value, c.Set = s, true
	}
	if v, ok := table["format"]; ok {
		n, isInt := v.(int64)
		if !isInt || n < 1 || n > math.MaxInt32 {
			return Choice{}, errf("%s: [%s] `format` must be a positive integer, got %s", ConfigName, name, reprValue(v, nil))
		}
		if !c.Set {
			return Choice{}, errf("%s: [%s] `format` is set without `choice`: add [%s] choice = \"own\" or \"playbook\", or remove `format`", ConfigName, name, name)
		}
		c.Format = int(n)
	}
	return c, nil
}

// readConfigFile reads <root>/buenzli.toml (a missing file is an *Error; any other failure panics
// with what 0.4.0 let escape).
func readConfigFile(root string) ([]byte, error) {
	path := filepath.Join(root, ConfigName)
	data, err := fileio.Read(path, MaxReadBytes)
	var big *fileio.TooLargeError
	switch {
	case err == nil:
		return data, nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, errf("%s not found under %s", ConfigName, root)
	case errors.As(err, &big):
		return nil, errf("%s is larger than %d bytes", ConfigName, MaxReadBytes)
	case errors.Is(err, fileio.ErrNotRegular):
		if info, serr := os.Stat(path); serr == nil && info.IsDir() {
			panic(&pyOSError{path: path, err: syscall.EISDIR}) // as 0.4.0 answered a folder
		}
		return nil, errf("%s is not a regular file", ConfigName)
	}
	panic(&pyOSError{path: path, err: err})
}

// MaxReadBytes caps every project or cache file fetch-rules reads (INPUT-03): buenzli.toml, the
// rule sources, the written rule files and glob table, and the cache stamps. A FIFO or a device
// is never opened for a blocking read (core/go/fileio).
const MaxReadBytes = 1024 * 1024

// tomlDetail is the parser's text. tomllib and BurntSushi word it differently; only the 0.4.0
// prefix "buenzli.toml: " is kept byte-equal.
func tomlDetail(err error) string {
	return strings.TrimSpace(err.Error())
}

// pyOSError and pyDecodeError carry what 0.4.0 let escape as an exception: Main prints them as
// "unexpected <Name>: <text>".
type pyOSError struct {
	path, path2 string // path2 is the second path of a rename or link
	err         error
}

type pyDecodeError struct{ data []byte }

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

// order returns the direct children of the table at prefix in document order (what a Python dict
// iterates in). A key set the decoder lists without a recorded position follows, sorted.
func order(keys []toml.Key, prefix []string, table map[string]any) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range keys {
		if len(k) <= len(prefix) {
			continue
		}
		match := true
		for i, p := range prefix {
			if k[i] != p {
				match = false
				break
			}
		}
		if !match || seen[k[len(prefix)]] {
			continue
		}
		if _, ok := table[k[len(prefix)]]; ok {
			seen[k[len(prefix)]] = true
			out = append(out, k[len(prefix)])
		}
	}
	var rest []string
	for k := range table {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// unknownKeys is sorted(set(table) - allowed), the walk 0.4.0 does (never toml's Undecoded).
func unknownKeys(table map[string]any, allowed []string) []string {
	var out []string
	for k := range table {
		if !slices.Contains(allowed, k) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func reprList(items []string) string {
	parts := make([]string, len(items))
	for i, s := range items {
		parts[i] = pyRepr(s)
	}
	return strings.Join(parts, ", ")
}

func sortedAllowed(allowed []string) string {
	s := append([]string(nil), allowed...)
	sort.Strings(s)
	return strings.Join(s, ", ")
}

func stringList(v any) ([]string, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, len(list))
	for i, x := range list {
		s, ok := x.(string)
		if !ok {
			return nil, false
		}
		out[i] = s
	}
	return out, true
}

func nonEmptyString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok && s != ""
}

// validate is the full check of a parsed config whose top-level keys topKeysErr accepted.
func validate(cfg map[string]any, keys []toml.Key) (*Config, error) {
	stacks, ok := stringList(cfg["stacks"])
	if !ok {
		return nil, errf("%s: `stacks` must be a list of strings (an empty list means core rules only)", ConfigName)
	}
	for _, s := range stacks {
		if !nameRe.MatchString(s) {
			return nil, errf("%s: invalid stack name %s", ConfigName, pyRepr(s))
		}
	}
	out := &Config{Stacks: stacks, Core: true}
	if v, ok := cfg["core"]; ok {
		b, isBool := v.(bool)
		if !isBool {
			return nil, errf("%s: `core` must be true or false", ConfigName)
		}
		out.Core = b
	}
	elixir := slices.Contains(stacks, "elixir")
	if elixir {
		for _, key := range []string{"repo", "ref"} {
			if _, ok := cfg[key]; ok {
				return nil, errf("%s: `%s` is refused when \"elixir\" is listed: mix.lock pins the playbook sha (the dependency checkout); remove it", ConfigName, key)
			}
		}
		otpRaw, has := cfg["otp_app"]
		otp, isStr := otpRaw.(string)
		if (out.Core || has) && !(isStr && appNameRe.MatchString(otp)) {
			return nil, errf("%s: \"elixir\" with core rules needs `otp_app = \"<otp_app>\"` (a lowercase letter, then lowercase letters, digits and _): it replaces `my_app` in the core globs", ConfigName)
		}
		if has {
			out.OtpApp = &otp
		}
	} else {
		for _, key := range []string{"repo", "ref"} {
			s, ok := nonEmptyString(cfg[key])
			if !ok {
				return nil, errf("%s: `%s` must be a non-empty string", ConfigName, key)
			}
			if strings.HasPrefix(s, "-") {
				return nil, errf("%s: `%s` must not start with '-'", ConfigName, key)
			}
			if key == "repo" {
				out.Repo = s
			} else {
				out.Ref = s
			}
		}
		if _, ok := cfg["otp_app"]; ok {
			return nil, errf("%s: `otp_app` is allowed only with \"elixir\" in `stacks`", ConfigName)
		}
		if _, ok := cfg["elixir"]; ok {
			return nil, errf("%s: [elixir] is allowed only with \"elixir\" in `stacks`", ConfigName)
		}
	}

	modules := map[string]any{}
	if v, ok := cfg["modules"]; ok {
		m, isMap := v.(map[string]any)
		if !isMap {
			return nil, errf("%s: [modules] maps a listed stack to a list of module names", ConfigName)
		}
		modules = m
	}
	if _, ok := modules["elixir"]; ok {
		return nil, errf("%s: [modules] takes no `elixir` key: the Elixir rule files are listed in [[elixir.files]]", ConfigName)
	}
	for k, v := range modules {
		if _, isList := v.([]any); !slices.Contains(stacks, k) || !isList {
			return nil, errf("%s: [modules] maps a listed stack to a list of module names", ConfigName)
		}
	}
	out.Modules = map[string][]string{}
	for _, stack := range order(keys, []string{"modules"}, modules) {
		var names []string
		for _, m := range modules[stack].([]any) {
			s, isStr := m.(string)
			if !isStr || !nameRe.MatchString(s) {
				return nil, errf("%s: invalid module name %s for stack %s (a-z, 0-9, _ and -)", ConfigName, reprValue(m, keys), pyRepr(stack))
			}
			names = append(names, s)
		}
		out.Modules[stack] = names
	}

	overrides := map[string]any{}
	if v, ok := cfg["overrides"]; ok {
		m, isMap := v.(map[string]any)
		if !isMap {
			return nil, errf("%s: [overrides] maps an output name to a table", ConfigName)
		}
		overrides = m
	}
	out.Overrides = map[string]Override{}
	out.OverrideNames = order(keys, []string{"overrides"}, overrides)
	for _, name := range out.OverrideNames {
		if !outNameRe.MatchString(name) {
			return nil, errf("%s: invalid override name %s (an output name such as android-testing.md)", ConfigName, pyRepr(name))
		}
		table, isMap := overrides[name].(map[string]any)
		if !isMap || len(unknownKeys(table, []string{"paths", "skip"})) > 0 {
			return nil, errf("%s: [overrides.\"%s\"] allows only `paths` and `skip`", ConfigName, name)
		}
		var ov Override
		if p, ok := table["paths"]; ok {
			list, isList := stringList(p)
			if !isList {
				return nil, errf("%s: [overrides.\"%s\"] paths must be a list of strings", ConfigName, name)
			}
			ov.Paths, ov.HasPaths = list, true
		}
		ov.Skip, ov.HasSkip = table["skip"]
		out.Overrides[name] = ov
	}
	if elixir {
		table, err := elixirTable(cfg["elixir"], cfg, keys, stacks)
		if err != nil {
			return nil, err
		}
		out.Elixir = table
		for _, f := range table.Files {
			if _, ok := out.Overrides[f.Name]; ok {
				return nil, errf("%s: [overrides.\"%s\"] names an [[elixir.files]] file: set its `paths` in [[elixir.files]] (the mix task writes it)", ConfigName, f.Name)
			}
		}
	}
	if raw, ok := cfg["spec"]; ok {
		table, err := specTable(raw)
		if err != nil {
			return nil, err
		}
		out.Spec = table
	}
	if raw, ok := cfg["docs"]; ok {
		if _, err := docsChoice(raw); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func specTable(raw any) (*SpecTable, error) {
	table, ok := raw.(map[string]any)
	if !ok {
		return nil, errf("%s: `spec` must be the [spec] table", ConfigName)
	}
	if unknown := unknownKeys(table, specKeys); len(unknown) > 0 {
		return nil, errf("%s: [spec]: unknown key(s) %s; allowed: %s", ConfigName, reprList(unknown), sortedAllowed(specKeys))
	}
	out := &SpecTable{}
	for _, d := range []struct {
		key string
		dst *[]string
	}{{"specs", &out.Specs}, {"plans", &out.Plans}, {"gate_allow", &out.GateAllow}} {
		v, ok := table[d.key]
		if !ok {
			continue
		}
		list, isList := stringList(v)
		if isList {
			for _, s := range list {
				if s == "" {
					isList = false
				}
			}
		}
		if !isList || len(list) == 0 {
			return nil, errf("%s: [spec] `%s` must be a non-empty list of strings", ConfigName, d.key)
		}
		*d.dst = list
	}
	c, err := choiceKeys("spec", table)
	if err != nil {
		return nil, err
	}
	out.Choice = c
	return out, nil
}

func elixirTable(raw any, cfg map[string]any, keys []toml.Key, stacks []string) (*ElixirTable, error) {
	table := map[string]any{}
	if _, present := cfg["elixir"]; present {
		m, ok := raw.(map[string]any)
		if !ok {
			return nil, errf("%s: `elixir` must be the [elixir] table", ConfigName)
		}
		table = m
	}
	if unknown := unknownKeys(table, elixirKeys); len(unknown) > 0 {
		return nil, errf("%s: [elixir]: unknown key(s) %s; allowed: %s", ConfigName, reprList(unknown), sortedAllowed(elixirKeys))
	}
	out := &ElixirTable{}
	for _, d := range []struct {
		key, def string
		dst      *string
	}{{"house_dir", "rules/house", &out.HouseDir}, {"edits_file", "rules/upstream_edits.exs", &out.EditsFile}} {
		v, ok := table[d.key]
		if !ok {
			v = d.def
		}
		s, ok := nonEmptyString(v)
		if !ok {
			return nil, errf("%s: [elixir] `%s` must be a non-empty string", ConfigName, d.key)
		}
		*d.dst = s
	}
	if hasSpace(out.HouseDir) || isAbs(out.HouseDir) || firstSegmentIsParent(out.HouseDir) {
		return nil, errf("%s: [elixir] `house_dir` must be a relative path inside the project, without whitespace (got %s; the header names it)", ConfigName, pyRepr(out.HouseDir))
	}
	var files []map[string]any
	if v, ok := table["files"]; ok {
		list, isList := v.([]any)
		if !isList {
			return nil, errf("%s: [elixir] `files` must be [[elixir.files]] tables", ConfigName)
		}
		for _, f := range list {
			m, isMap := f.(map[string]any)
			if !isMap {
				return nil, errf("%s: [elixir] `files` must be [[elixir.files]] tables", ConfigName)
			}
			files = append(files, m)
		}
	}
	var others []string
	for _, s := range stacks {
		if s != "elixir" {
			others = append(others, s)
		}
	}
	seen := map[string]bool{}
	for i, f := range files {
		nameRaw := f["name"]
		name, isStr := nameRaw.(string)
		where := fmt.Sprintf("[[elixir.files]] #%d", i+1)
		if !isStr || !elixirFileRe.MatchString(name) {
			return nil, errf("%s: %s: `name` must be a file name such as liveview.md (a-z, 0-9, then also _ . -, ending .md), got %s", ConfigName, where, reprValue(nameRaw, keys))
		}
		where = "[[elixir.files]] " + pyRepr(name)
		for _, p := range append([]string{"core"}, others...) {
			if strings.HasPrefix(name, p+"-") {
				return nil, errf("%s: %s: the name collides with the %s-*.md files that fetch-rules writes; pick another name", ConfigName, where, p)
			}
		}
		if seen[name] {
			return nil, errf("%s: %s: duplicate name", ConfigName, where)
		}
		seen[name] = true
		if unknown := unknownKeys(f, elixirFileKeys); len(unknown) > 0 {
			return nil, errf("%s: %s: unknown key(s) %s; allowed: %s", ConfigName, where, reprList(unknown), sortedAllowed(elixirFileKeys))
		}
		sources, ok := stringList(f["sources"])
		if !ok || len(sources) == 0 {
			return nil, errf("%s: %s: `sources` must be a non-empty list of strings", ConfigName, where)
		}
		paths := []string{}
		if v, ok := f["paths"]; ok {
			paths, ok = stringList(v)
			if !ok {
				return nil, errf("%s: %s: `paths` must be a list of strings", ConfigName, where)
			}
		}
		for _, p := range paths {
			if strings.HasPrefix(p, ":") && !slices.Contains(pathsShorthands, p) {
				return nil, errf("%s: %s: unknown `paths` shorthand %s; the only shorthand is %s", ConfigName, where, pyRepr(p), strings.Join(pathsShorthands, ", "))
			}
		}
		var house *string
		if v, ok := f["house"]; ok {
			s, isStr := v.(string)
			if !isStr {
				return nil, errf("%s: %s: `house` must be a string", ConfigName, where)
			}
			house = &s
		}
		out.Files = append(out.Files, ElixirFile{Name: name, Sources: sources, Paths: paths, House: house})
	}
	return out, nil
}

// hasSpace is Python's re.search(r"\s", s) on a str: a character str.isspace counts.
func hasSpace(s string) bool { return strings.ContainsFunc(s, pycompat.IsPySpace) }

// isAbs is os.path.isabs as 0.4.0 sees it on POSIX; a drive path is absolute too, so the refusal
// holds on Windows.
func isAbs(p string) bool { return strings.HasPrefix(p, "/") || filepath.IsAbs(p) }

// firstSegmentIsParent is os.path.normpath(p).split("/")[0] == "..".
func firstSegmentIsParent(p string) bool {
	var stack []string
	for _, seg := range strings.Split(p, "/") {
		switch {
		case seg == "" || seg == ".":
		case seg == ".." && len(stack) > 0 && stack[len(stack)-1] != "..":
			stack = stack[:len(stack)-1]
		default:
			stack = append(stack, seg)
		}
	}
	return len(stack) > 0 && stack[0] == ".."
}

// Truthy is Python's truth value of a decoded TOML value.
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

// pyRepr is Python's repr of a decoded TOML value (a string quoted as repr quotes it); a table's
// keys come out sorted.
func pyRepr(v any) string { return reprValue(v, nil) }

// reprValue is pyRepr with the keys of a table in document order: a key is placed by the first
// position of its name in the decoder's key list (a table's own order is not kept past the decoder).
func reprValue(v any, keys []toml.Key) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case bool:
		if t {
			return "True"
		}
		return "False"
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return pyFloat(t)
	case string:
		return pyReprStr(t)
	case time.Time:
		return pyDatetime(t)
	case []any:
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = reprValue(x, keys)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		pos := map[string]int{}
		for i, k := range keys {
			if len(k) > 0 {
				if _, seen := pos[k[len(k)-1]]; !seen {
					pos[k[len(k)-1]] = i
				}
			}
		}
		names := sortedKeys(t)
		sort.SliceStable(names, func(i, j int) bool {
			pi, okI := pos[names[i]]
			pj, okJ := pos[names[j]]
			return okI && (!okJ || pi < pj)
		})
		parts := make([]string, 0, len(names))
		for _, k := range names {
			parts = append(parts, pyReprStr(k)+": "+reprValue(t[k], keys))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprint(v)
}

// pyDatetime is repr of what tomllib returns for a TOML date, time or date-time. BurntSushi decodes
// all four into time.Time and names the local kinds in the location.
func pyDatetime(t time.Time) string {
	us := t.Nanosecond() / 1000
	clock := func() string {
		args := []string{strconv.Itoa(t.Hour()), strconv.Itoa(t.Minute())}
		switch {
		case us != 0:
			args = append(args, strconv.Itoa(t.Second()), strconv.Itoa(us))
		case t.Second() != 0:
			args = append(args, strconv.Itoa(t.Second()))
		}
		return strings.Join(args, ", ")
	}
	date := fmt.Sprintf("%d, %d, %d", t.Year(), int(t.Month()), t.Day())
	switch t.Location().String() {
	case "date-local":
		return "datetime.date(" + date + ")"
	case "time-local":
		return "datetime.time(" + clock() + ")"
	case "datetime-local":
		return "datetime.datetime(" + date + ", " + clock() + ")"
	}
	_, off := t.Zone()
	tz := "datetime.timezone.utc"
	if off != 0 {
		delta := fmt.Sprintf("seconds=%d", off)
		if off < 0 {
			delta = fmt.Sprintf("days=-1, seconds=%d", 86400+off)
		}
		tz = "datetime.timezone(datetime.timedelta(" + delta + "))"
	}
	return "datetime.datetime(" + date + ", " + clock() + ", tzinfo=" + tz + ")"
}

func pyFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	s := strconv.FormatFloat(f, 'e', -1, 64) // shortest digits, then Python's layout rule
	mant, expS, _ := strings.Cut(s, "e")
	exp, _ := strconv.Atoi(expS)
	if exp < -4 || exp >= 16 {
		sign := "+"
		if exp < 0 {
			sign, exp = "-", -exp
		}
		return fmt.Sprintf("%se%s%02d", mant, sign, exp)
	}
	s = strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsAny(s, ".") {
		s += ".0"
	}
	return s
}

// pyReprStr is repr(str): single quotes unless the text holds a ' and no ", backslash, \n \r \t,
// other non-printable characters as \xNN, \uNNNN or \UNNNNNNNN.
func pyReprStr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range s {
		switch {
		case r == rune(quote) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == ' ' || (r > ' ' && unicode.IsPrint(r)):
			b.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}

// pyExceptionText names the Python exception 0.4.0 let escape and its text, for the
// "unexpected <Name>: <text>" answer.
func pyExceptionText(v any) (name, text string, ok bool) {
	switch t := v.(type) {
	case *pyOSError:
		var errno syscall.Errno
		if !errors.As(t.err, &errno) {
			return "OSError", t.err.Error(), true
		}
		kind, msg, num := "OSError", errno.Error(), int(errno)
		if runtime.GOOS == "windows" && errno == 1 { // ERROR_INCORRECT_FUNCTION
			// reading a folder as a file fails so on Windows; answer as 0.4.0 does on POSIX
			if info, err := os.Stat(t.path); err == nil && info.IsDir() {
				errno = syscall.EISDIR
			}
		}
		switch errno {
		case syscall.EISDIR:
			// Python's EISDIR is 21; Go's syscall.EISDIR is an invented number on Windows
			kind, msg, num = "IsADirectoryError", "Is a directory", 21
		case syscall.ENOTDIR:
			kind, msg = "NotADirectoryError", "Not a directory"
		case syscall.EACCES:
			kind, msg = "PermissionError", "Permission denied"
		case syscall.ENOENT:
			kind, msg = "FileNotFoundError", "No such file or directory"
		case syscall.EEXIST:
			kind, msg = "FileExistsError", "File exists"
		case syscall.ENOTEMPTY:
			msg = "Directory not empty"
		}
		text := fmt.Sprintf("[Errno %d] %s: %s", num, msg, pyReprStr(t.path))
		if t.path2 != "" {
			text += " -> " + pyReprStr(t.path2)
		}
		return kind, text, true
	case *pyDecodeError:
		return "UnicodeDecodeError", "'utf-8' codec can't decode " + t.detail(), true
	}
	return "", "", false
}

// detail is the tail of Python's UnicodeDecodeError text for the first invalid sequence (read by
// pycompat.BadSequence, the one table of UTF-8 sequence rules).
func (e *pyDecodeError) detail() string {
	b := e.data
	i := 0
	for i < len(b) {
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size == 1 {
			break
		}
		i += size
	}
	n, reason := pycompat.BadSequence(b[i:])
	if n == 1 {
		return fmt.Sprintf("byte 0x%02x in position %d: %s", b[i], i, reason)
	}
	return fmt.Sprintf("bytes in position %d-%d: %s", i, i+n-1, reason)
}
