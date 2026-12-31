package projconfig

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// ObanWorkers is the one glob list entry that is no glob: it stands for the worker files the Mix task
// finds. Only a config that lists "elixir" can use it.
const ObanWorkers = ":oban_workers"

var (
	topKeys         = []string{"repo", "ref", "stacks", "core", "otp_app", "modules", "overrides", "code", "elixir", "spec", "docs", "refresh"}
	specKeys        = []string{"specs", "plans", "gate_allow", "ui", "choice", "format"}
	docsKeys        = []string{"choice", "format"}
	refreshKeys     = []string{"auto"}
	elixirKeys      = []string{"house_dir", "edits_file"}
	overrideKeys    = []string{"paths", "add_paths", "skip"}
	elixirOverrides = []string{"upstream", "house"} // the further keys of an override of an Elixir file

	nameRe     = regexp.MustCompile(`^[a-z0-9_-]+$`)
	appNameRe  = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	outNameRe  = regexp.MustCompile(`^[a-z0-9_-][a-z0-9_.-]*\.md$`)
	upstreamRe = regexp.MustCompile(`^[a-z][a-z0-9_]*:[A-Za-z0-9_-][A-Za-z0-9_.-]*(/[A-Za-z0-9_-][A-Za-z0-9_.-]*)*$`)
)

// topKeysErr is the one top-level key check: the removed `core_stack` with its migration hint,
// then any other unknown key.
func topKeysErr(cfg map[string]any) error {
	if _, ok := cfg["core_stack"]; ok {
		return errf("%s: `core_stack` was removed in 0.4.0: list \"elixir\" in `stacks` and run `mix buenzli.rules_sync`, which writes the core rules too (%s describes the conversion)", Name, migrate)
	}
	if unknown := unknownKeys(cfg, topKeys); len(unknown) > 0 {
		return errf("%s: unknown key(s) %s; allowed: %s", Name, reprList(unknown), sortedAllowed(topKeys))
	}
	return nil
}

// order returns the direct children of the table at prefix in document order (the order the file lists them in). A key set the decoder lists without a recorded position follows, sorted.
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
	slices.Sort(rest)
	return append(out, rest...)
}

// names are the last names of keys, in their order.
func names(keys []toml.Key) []string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if len(k) > 0 {
			out = append(out, k[len(k)-1])
		}
	}
	return out
}

// ValidStack reports whether name can stand in `stacks`: lowercase letters, digits, - and _.
func ValidStack(name string) bool { return nameRe.MatchString(name) }

// unknownKeys is the keys of table that are not in allowed, sorted (not the parser's Undecoded).
func unknownKeys(table map[string]any, allowed []string) []string {
	var out []string
	for k := range table {
		if !slices.Contains(allowed, k) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func reprList(items []string) string {
	parts := make([]string, len(items))
	for i, s := range items {
		parts[i] = pycompat.Repr(s)
	}
	return strings.Join(parts, ", ")
}

func sortedAllowed(allowed []string) string {
	s := append([]string(nil), allowed...)
	slices.Sort(s)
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

// validate is the full check of a parsed config whose top-level keys topKeysErr accepted. It
// checks the tables in a fixed order and returns the first refusal; it builds nothing (the result
// is decoded from the text after it accepted the map, see decodeConfig), so the order of its
// steps alone decides which of two faults is reported.
func validate(cfg map[string]any, keys []toml.Key) error {
	stacks, err := checkStacks(cfg)
	if err != nil {
		return err
	}
	if err := checkCore(cfg); err != nil {
		return err
	}
	elixir := slices.Contains(stacks, "elixir")
	if elixir {
		err = checkElixirTopKeys(cfg)
	} else {
		err = checkRepoAndRef(cfg)
	}
	if err != nil {
		return err
	}
	if err := checkModules(cfg, keys, stacks); err != nil {
		return err
	}
	if err := checkOverrides(cfg, keys, stacks); err != nil {
		return err
	}
	if err := checkCode(cfg, keys, stacks); err != nil {
		return err
	}
	if elixir {
		if err := checkElixirTable(cfg); err != nil {
			return err
		}
	}
	if raw, ok := cfg["spec"]; ok {
		if err := checkSpec(raw); err != nil {
			return err
		}
	}
	if raw, ok := cfg["docs"]; ok {
		if err := checkDocs(raw); err != nil {
			return err
		}
	}
	if raw, ok := cfg["refresh"]; ok {
		if err := checkRefresh(raw); err != nil {
			return err
		}
	}
	return nil
}

// checkStacks checks `stacks`: a list of stack names.
func checkStacks(cfg map[string]any) ([]string, error) {
	stacks, ok := stringList(cfg["stacks"])
	if !ok {
		return nil, errf("%s: `stacks` must be a list of strings (an empty list means core rules only)", Name)
	}
	for _, s := range stacks {
		if !nameRe.MatchString(s) {
			return nil, errf("%s: invalid stack name %s", Name, pycompat.Repr(s))
		}
	}
	return stacks, nil
}

// checkCore checks `core`: true, false or absent.
func checkCore(cfg map[string]any) error {
	if v, ok := cfg["core"]; ok {
		if _, isBool := v.(bool); !isBool {
			return errf("%s: `core` must be true or false", Name)
		}
	}
	return nil
}

// checkElixirTopKeys checks the top-level keys of a config that lists "elixir": no `repo` or
// `ref`, and an `otp_app` that can name a folder below lib/.
func checkElixirTopKeys(cfg map[string]any) error {
	for _, key := range []string{"repo", "ref"} {
		if _, ok := cfg[key]; ok {
			return errf("%s: `%s` is refused when \"elixir\" is listed: mix.lock pins the playbook sha (the dependency checkout); remove it", Name, key)
		}
	}
	if v, has := cfg["otp_app"]; has {
		if otp, isStr := v.(string); !isStr || !appNameRe.MatchString(otp) {
			return errf("%s: `otp_app` must be the name of the app's folder below lib/ (a lowercase letter, then lowercase letters, digits and _); without the key it is the app's name in mix.exs", Name)
		}
	}
	return nil
}

// checkRepoAndRef checks the top-level keys of a config without "elixir": `repo` and `ref` set,
// no `otp_app` and no [elixir] table.
func checkRepoAndRef(cfg map[string]any) error {
	for _, key := range []string{"repo", "ref"} {
		s, ok := nonEmptyString(cfg[key])
		if !ok {
			return errf("%s: `%s` must be a non-empty string", Name, key)
		}
		if strings.HasPrefix(s, "-") {
			return errf("%s: `%s` must not start with '-'", Name, key)
		}
	}
	if _, ok := cfg["otp_app"]; ok {
		return errf("%s: `otp_app` is allowed only with \"elixir\" in `stacks`", Name)
	}
	if _, ok := cfg["elixir"]; ok {
		return errf("%s: [elixir] is allowed only with \"elixir\" in `stacks`", Name)
	}
	return nil
}

// checkModules checks [modules]: a listed stack to a list of module names, the stacks in document
// order.
func checkModules(cfg map[string]any, keys []toml.Key, stacks []string) error {
	modules := map[string]any{}
	if v, ok := cfg["modules"]; ok {
		m, isMap := v.(map[string]any)
		if !isMap {
			return errf("%s: [modules] maps a listed stack to a list of module names", Name)
		}
		modules = m
	}
	for k, v := range modules {
		if _, isList := v.([]any); !slices.Contains(stacks, k) || !isList {
			return errf("%s: [modules] maps a listed stack to a list of module names", Name)
		}
	}
	for _, stack := range order(keys, []string{"modules"}, modules) {
		for _, m := range modules[stack].([]any) {
			if s, isStr := m.(string); !isStr || !nameRe.MatchString(s) {
				return errf("%s: invalid module name %s for stack %s (a-z, 0-9, _ and -)", Name, pycompat.Repr(m, names(keys)...), pycompat.Repr(stack))
			}
		}
	}
	return nil
}

// overrideTables is the [overrides] table of a config whose overrides checkOverrides accepted
// (empty when absent).
func overrideTables(cfg map[string]any) map[string]any {
	m, _ := cfg["overrides"].(map[string]any)
	return m
}

// checkOverrides checks [overrides]: output names to tables, in document order.
func checkOverrides(cfg map[string]any, keys []toml.Key, stacks []string) error {
	overrides := map[string]any{}
	if v, ok := cfg["overrides"]; ok {
		m, isMap := v.(map[string]any)
		if !isMap {
			return errf("%s: [overrides] maps an output name to a table", Name)
		}
		overrides = m
	}
	for _, name := range order(keys, []string{"overrides"}, overrides) {
		if !outNameRe.MatchString(name) {
			return errf("%s: invalid override name %s (an output name such as android-testing.md)", Name, pycompat.Repr(name))
		}
		if err := checkOverride(name, overrides[name], stacks); err != nil {
			return err
		}
	}
	return nil
}

// checkOverride checks the table of one override: its keys, then each value.
func checkOverride(name string, raw any, stacks []string) error {
	where := fmt.Sprintf("%s: [overrides.\"%s\"]", Name, name)
	allowed := overrideKeys
	if isElixirOutput(name, stacks) {
		allowed = slices.Concat(overrideKeys, elixirOverrides)
	}
	table, isMap := raw.(map[string]any)
	if !isMap || len(unknownKeys(table, allowed)) > 0 {
		return errf("%s allows only %s", where, backticked(allowed))
	}
	if p, ok := table["paths"]; ok {
		if _, isList := stringList(p); !isList {
			return errf("%s paths must be a list of strings", where)
		}
		if _, both := table["add_paths"]; both {
			return errf("%s sets both `paths` and `add_paths`: `paths` replaces the playbook's globs, `add_paths` adds to them; keep one", where)
		}
	}
	for _, key := range []string{"add_paths", "upstream"} {
		v, ok := table[key]
		if !ok {
			continue
		}
		if list, isList := stringList(v); !isList || len(list) == 0 || slices.Contains(list, "") {
			return errf("%s %s must be a non-empty list of non-empty strings", where, key)
		}
	}
	if slices.Contains(stacks, "elixir") {
		for _, key := range []string{"paths", "add_paths"} {
			globs, _ := stringList(table[key])
			for _, g := range globs {
				if strings.HasPrefix(g, ":") && g != ObanWorkers {
					return errf("%s unknown `%s` shorthand %s; the only shorthand is %s", where, key, pycompat.Repr(g), ObanWorkers)
				}
			}
		}
	}
	upstream, _ := stringList(table["upstream"])
	for _, source := range upstream {
		if !upstreamRe.MatchString(source) {
			return errf("%s upstream %s must be \"<package>:<name>\", the file usage-rules/<name>.md of that package", where, pycompat.Repr(source))
		}
	}
	if v, ok := table["house"]; ok {
		if house, isStr := nonEmptyString(v); !isStr || !insideFolder(house) {
			return errf("%s house must be the name of a file in the house folder, without whitespace", where)
		}
	}
	return nil
}

// isElixirOutput reports whether an override of name can be of an Elixir rule file: "elixir" is
// listed, and name has not the prefix of the core files or of another listed stack.
func isElixirOutput(name string, stacks []string) bool {
	return slices.Contains(stacks, "elixir") && !strings.HasPrefix(name, "core-") &&
		!slices.ContainsFunc(stacks, func(s string) bool { return s != "elixir" && strings.HasPrefix(name, s+"-") })
}

// backticked is names as the end of a sentence: "`a`, `b` and `c`".
func backticked(names []string) string {
	last := len(names) - 1
	return "`" + strings.Join(names[:last], "`, `") + "` and `" + names[last] + "`"
}

// checkCode checks [code]: a listed stack (not elixir) to a non-empty list of non-empty globs, the
// stacks in document order. The globs are checked as the `paths` of an override are: strings.
func checkCode(cfg map[string]any, keys []toml.Key, stacks []string) error {
	v, ok := cfg["code"]
	if !ok {
		return nil
	}
	code, isMap := v.(map[string]any)
	if !isMap {
		return errf("%s: [code] maps a listed stack to a list of package-folder globs", Name)
	}
	if len(code) == 0 {
		return errf("%s: [code] is empty: add <stack> = [...] or remove the table", Name)
	}
	for _, stack := range order(keys, []string{"code"}, code) {
		if stack == "elixir" {
			return errf("%s: [code] elixir is not supported: set `add_paths` in [overrides.\"<file>\"]", Name)
		}
		if !nameRe.MatchString(stack) {
			return errf("%s: invalid [code] key %s (a stack name: a-z, 0-9, _ and -)", Name, pycompat.Repr(stack))
		}
		if !slices.Contains(stacks, stack) {
			return errf("%s: [code] names a stack not in stacks: %s", Name, stack)
		}
		globs, isList := stringList(code[stack])
		if !isList || len(globs) == 0 || slices.Contains(globs, "") {
			return errf("%s: [code] %s must be a non-empty list of non-empty glob strings", Name, stack)
		}
	}
	return nil
}

// checkSpec checks the [spec] table: its keys, the three glob lists, `ui` and the recorded answer.
func checkSpec(raw any) error {
	table, ok := raw.(map[string]any)
	if !ok {
		return errf("%s: `spec` must be the [spec] table", Name)
	}
	if unknown := unknownKeys(table, specKeys); len(unknown) > 0 {
		return errf("%s: [spec]: unknown key(s) %s; allowed: %s", Name, reprList(unknown), sortedAllowed(specKeys))
	}
	for _, key := range []string{"specs", "plans", "gate_allow"} {
		v, ok := table[key]
		if !ok {
			continue
		}
		list, isList := stringList(v)
		if !isList || len(list) == 0 || slices.Contains(list, "") {
			return errf("%s: [spec] `%s` must be a non-empty list of strings", Name, key)
		}
	}
	if v, ok := table["ui"]; ok {
		if _, isBool := v.(bool); !isBool {
			return errf("%s: [spec]: ui must be true or false", Name)
		}
	}
	return checkChoice("spec", table)
}

// checkDocs checks the [docs] table: its keys and the recorded answer.
func checkDocs(raw any) error {
	table, ok := raw.(map[string]any)
	if !ok {
		return errf("%s: `docs` must be the [docs] table", Name)
	}
	if unknown := unknownKeys(table, docsKeys); len(unknown) > 0 {
		return errf("%s: [docs]: unknown key(s) %s; allowed: %s", Name, reprList(unknown), sortedAllowed(docsKeys))
	}
	return checkChoice("docs", table)
}

// checkRefresh checks the [refresh] table: its one key `auto`.
func checkRefresh(raw any) error {
	table, ok := raw.(map[string]any)
	if !ok {
		return errf("%s: `refresh` must be the [refresh] table", Name)
	}
	if unknown := unknownKeys(table, refreshKeys); len(unknown) > 0 {
		return errf("%s: [refresh]: unknown key(s) %s; allowed: %s", Name, reprList(unknown), sortedAllowed(refreshKeys))
	}
	if v, ok := table["auto"]; ok {
		if _, isBool := v.(bool); !isBool {
			return errf("%s: [refresh]: auto must be true or false", Name)
		}
	}
	return nil
}

// checkChoice checks `choice` and `format` of a table whose unknown keys were already refused.
// `choice` alone is an answer without a format version; `format` alone records no answer and is
// refused (owner ruling: a config error naming the missing key, like the other invalid answers).
func checkChoice(name string, table map[string]any) error {
	v, hasChoice := table["choice"]
	if hasChoice {
		if s, isStr := v.(string); !isStr || (s != "own" && s != "playbook") {
			return errf("%s: [%s] `choice` must be \"own\" or \"playbook\", got %s", Name, name, pycompat.Repr(v))
		}
	}
	if v, ok := table["format"]; ok {
		if n, isInt := v.(int64); !isInt || n < 1 || n > math.MaxInt32 {
			return errf("%s: [%s] `format` must be a positive integer, got %s", Name, name, pycompat.Repr(v))
		}
		if !hasChoice {
			return errf("%s: [%s] `format` is set without `choice`: add [%s] choice = \"own\" or \"playbook\", or remove `format`", Name, name, name)
		}
	}
	return nil
}

// checkElixirTable checks the [elixir] table of a config that lists "elixir" (absent: the
// defaults): its keys, then the two folder keys.
func checkElixirTable(cfg map[string]any) error {
	table := map[string]any{}
	if raw, present := cfg["elixir"]; present {
		m, ok := raw.(map[string]any)
		if !ok {
			return errf("%s: `elixir` must be the [elixir] table", Name)
		}
		table = m
	}
	if unknown := unknownKeys(table, elixirKeys); len(unknown) > 0 {
		return errf("%s: [elixir]: unknown key(s) %s; allowed: %s", Name, reprList(unknown), sortedAllowed(elixirKeys))
	}
	return checkElixirFolders(table)
}

// checkElixirFolders checks `house_dir` and `edits_file` (a default stands in for an absent key):
// non-empty strings, and the house folder a relative path inside the project.
func checkElixirFolders(table map[string]any) error {
	for _, key := range []string{"house_dir", "edits_file"} {
		v, ok := table[key]
		if !ok {
			v = elixirDefaults[key]
		}
		if _, ok := nonEmptyString(v); !ok {
			return errf("%s: [elixir] `%s` must be a non-empty string", Name, key)
		}
	}
	house, ok := table["house_dir"].(string)
	if !ok {
		house = elixirDefaults["house_dir"]
	}
	if !insideFolder(house) {
		return errf("%s: [elixir] `house_dir` must be a relative path inside the project, without whitespace (got %s; the header names it)", Name, pycompat.Repr(house))
	}
	return nil
}

// insideFolder reports whether the relative path p stays below the folder it starts from and can
// stand in the header of a generated file, which takes no whitespace.
func insideFolder(p string) bool {
	return !strings.ContainsFunc(p, pycompat.IsPySpace) && !fileio.IsRooted(p) && !firstSegmentIsParent(p)
}

// firstSegmentIsParent reports whether the first segment of the cleaned path p is "..".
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

// codeTable is the [code] table of a config whose code checkCode accepted (nil when absent).
func codeTable(cfg map[string]any) map[string]any {
	m, _ := cfg["code"].(map[string]any)
	return m
}
