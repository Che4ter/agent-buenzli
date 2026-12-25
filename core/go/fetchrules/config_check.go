package fetchrules

import (
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

var (
	topKeys         = []string{"repo", "ref", "stacks", "core", "otp_app", "modules", "overrides", "code", "elixir", "spec", "docs", "refresh"}
	specKeys        = []string{"specs", "plans", "gate_allow", "ui", "choice", "format"}
	docsKeys        = []string{"choice", "format"}
	refreshKeys     = []string{"auto"}
	elixirKeys      = []string{"house_dir", "edits_file", "files"}
	elixirFileKeys  = []string{"name", "sources", "paths", "house"}
	pathsShorthands = []string{":oban_workers"}

	nameRe       = regexp.MustCompile(`^[a-z0-9_-]+$`)
	appNameRe    = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	outNameRe    = regexp.MustCompile(`^[a-z0-9_-]+\.md$`)
	elixirFileRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*\.md$`)
)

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

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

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
		parts[i] = pyRepr(s)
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
	core, err := checkCore(cfg)
	if err != nil {
		return err
	}
	elixir := slices.Contains(stacks, "elixir")
	if elixir {
		err = checkElixirTopKeys(cfg, core)
	} else {
		err = checkRepoAndRef(cfg)
	}
	if err != nil {
		return err
	}
	if err := checkModules(cfg, keys, stacks); err != nil {
		return err
	}
	if err := checkOverrides(cfg, keys); err != nil {
		return err
	}
	if err := checkCode(cfg, keys, stacks); err != nil {
		return err
	}
	if elixir {
		if err := checkElixirTable(cfg, keys, stacks); err != nil {
			return err
		}
		if err := checkOverrideCollisions(cfg); err != nil {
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
		return nil, errf("%s: `stacks` must be a list of strings (an empty list means core rules only)", ConfigName)
	}
	for _, s := range stacks {
		if !nameRe.MatchString(s) {
			return nil, errf("%s: invalid stack name %s", ConfigName, pyRepr(s))
		}
	}
	return stacks, nil
}

// checkCore checks `core` and returns its value (true when absent).
func checkCore(cfg map[string]any) (bool, error) {
	v, ok := cfg["core"]
	if !ok {
		return true, nil
	}
	b, isBool := v.(bool)
	if !isBool {
		return false, errf("%s: `core` must be true or false", ConfigName)
	}
	return b, nil
}

// checkElixirTopKeys checks the top-level keys of a config that lists "elixir": no `repo` or
// `ref`, and an `otp_app` when the core rules are on or the key is set.
func checkElixirTopKeys(cfg map[string]any, core bool) error {
	for _, key := range []string{"repo", "ref"} {
		if _, ok := cfg[key]; ok {
			return errf("%s: `%s` is refused when \"elixir\" is listed: mix.lock pins the playbook sha (the dependency checkout); remove it", ConfigName, key)
		}
	}
	otpRaw, has := cfg["otp_app"]
	otp, isStr := otpRaw.(string)
	if (core || has) && !(isStr && appNameRe.MatchString(otp)) {
		return errf("%s: \"elixir\" with core rules needs `otp_app = \"<otp_app>\"` (a lowercase letter, then lowercase letters, digits and _): it replaces `my_app` in the core globs", ConfigName)
	}
	return nil
}

// checkRepoAndRef checks the top-level keys of a config without "elixir": `repo` and `ref` set,
// no `otp_app` and no [elixir] table.
func checkRepoAndRef(cfg map[string]any) error {
	for _, key := range []string{"repo", "ref"} {
		s, ok := nonEmptyString(cfg[key])
		if !ok {
			return errf("%s: `%s` must be a non-empty string", ConfigName, key)
		}
		if strings.HasPrefix(s, "-") {
			return errf("%s: `%s` must not start with '-'", ConfigName, key)
		}
	}
	if _, ok := cfg["otp_app"]; ok {
		return errf("%s: `otp_app` is allowed only with \"elixir\" in `stacks`", ConfigName)
	}
	if _, ok := cfg["elixir"]; ok {
		return errf("%s: [elixir] is allowed only with \"elixir\" in `stacks`", ConfigName)
	}
	return nil
}

// checkModules checks [modules]: a listed stack (not elixir) to a list of module names, the
// stacks in document order.
func checkModules(cfg map[string]any, keys []toml.Key, stacks []string) error {
	modules := map[string]any{}
	if v, ok := cfg["modules"]; ok {
		m, isMap := v.(map[string]any)
		if !isMap {
			return errf("%s: [modules] maps a listed stack to a list of module names", ConfigName)
		}
		modules = m
	}
	if _, ok := modules["elixir"]; ok {
		return errf("%s: [modules] takes no `elixir` key: the Elixir rule files are listed in [[elixir.files]]", ConfigName)
	}
	for k, v := range modules {
		if _, isList := v.([]any); !slices.Contains(stacks, k) || !isList {
			return errf("%s: [modules] maps a listed stack to a list of module names", ConfigName)
		}
	}
	for _, stack := range order(keys, []string{"modules"}, modules) {
		for _, m := range modules[stack].([]any) {
			if s, isStr := m.(string); !isStr || !nameRe.MatchString(s) {
				return errf("%s: invalid module name %s for stack %s (a-z, 0-9, _ and -)", ConfigName, reprValue(m, keys), pyRepr(stack))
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

// checkOverrides checks [overrides]: output names to tables of `paths` and `skip`, in document
// order.
func checkOverrides(cfg map[string]any, keys []toml.Key) error {
	overrides := map[string]any{}
	if v, ok := cfg["overrides"]; ok {
		m, isMap := v.(map[string]any)
		if !isMap {
			return errf("%s: [overrides] maps an output name to a table", ConfigName)
		}
		overrides = m
	}
	for _, name := range order(keys, []string{"overrides"}, overrides) {
		if !outNameRe.MatchString(name) {
			return errf("%s: invalid override name %s (an output name such as android-testing.md)", ConfigName, pyRepr(name))
		}
		table, isMap := overrides[name].(map[string]any)
		if !isMap || len(unknownKeys(table, []string{"paths", "skip"})) > 0 {
			return errf("%s: [overrides.\"%s\"] allows only `paths` and `skip`", ConfigName, name)
		}
		if p, ok := table["paths"]; ok {
			if _, isList := stringList(p); !isList {
				return errf("%s: [overrides.\"%s\"] paths must be a list of strings", ConfigName, name)
			}
		}
	}
	return nil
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
		return errf("%s: [code] maps a listed stack to a list of package-folder globs", ConfigName)
	}
	if len(code) == 0 {
		return errf("%s: [code] is empty: add <stack> = [...] or remove the table", ConfigName)
	}
	for _, stack := range order(keys, []string{"code"}, code) {
		if stack == "elixir" {
			return errf("%s: [code] elixir is not supported: the Elixir files take their globs from [[elixir.files]]", ConfigName)
		}
		if !nameRe.MatchString(stack) {
			return errf("%s: invalid [code] key %s (a stack name: a-z, 0-9, _ and -)", ConfigName, pyRepr(stack))
		}
		if !slices.Contains(stacks, stack) {
			return errf("%s: [code] names a stack not in stacks: %s", ConfigName, stack)
		}
		globs, isList := stringList(code[stack])
		if !isList || len(globs) == 0 || slices.Contains(globs, "") {
			return errf("%s: [code] %s must be a non-empty list of non-empty glob strings", ConfigName, stack)
		}
	}
	return nil
}

// checkOverrideCollisions refuses an override of a file that [[elixir.files]] names, in the order
// of the files; it runs after checkElixirTable accepted the files.
func checkOverrideCollisions(cfg map[string]any) error {
	overrides := overrideTables(cfg)
	elixir, _ := cfg["elixir"].(map[string]any)
	files, _ := elixir["files"].([]any)
	for _, f := range files {
		name := f.(map[string]any)["name"].(string)
		if _, ok := overrides[name]; ok {
			return errf("%s: [overrides.\"%s\"] names an [[elixir.files]] file: set its `paths` in [[elixir.files]] (the mix task writes it)", ConfigName, name)
		}
	}
	return nil
}

// checkSpec checks the [spec] table: its keys, the three glob lists, `ui` and the recorded answer.
func checkSpec(raw any) error {
	table, ok := raw.(map[string]any)
	if !ok {
		return errf("%s: `spec` must be the [spec] table", ConfigName)
	}
	if unknown := unknownKeys(table, specKeys); len(unknown) > 0 {
		return errf("%s: [spec]: unknown key(s) %s; allowed: %s", ConfigName, reprList(unknown), sortedAllowed(specKeys))
	}
	for _, key := range []string{"specs", "plans", "gate_allow"} {
		v, ok := table[key]
		if !ok {
			continue
		}
		list, isList := stringList(v)
		if !isList || len(list) == 0 || slices.Contains(list, "") {
			return errf("%s: [spec] `%s` must be a non-empty list of strings", ConfigName, key)
		}
	}
	if v, ok := table["ui"]; ok {
		if _, isBool := v.(bool); !isBool {
			return errf("%s: [spec]: ui must be true or false", ConfigName)
		}
	}
	return checkChoice("spec", table)
}

// checkDocs checks the [docs] table: its keys and the recorded answer.
func checkDocs(raw any) error {
	table, ok := raw.(map[string]any)
	if !ok {
		return errf("%s: `docs` must be the [docs] table", ConfigName)
	}
	if unknown := unknownKeys(table, docsKeys); len(unknown) > 0 {
		return errf("%s: [docs]: unknown key(s) %s; allowed: %s", ConfigName, reprList(unknown), sortedAllowed(docsKeys))
	}
	return checkChoice("docs", table)
}

// checkRefresh checks the [refresh] table: its one key `auto`.
func checkRefresh(raw any) error {
	table, ok := raw.(map[string]any)
	if !ok {
		return errf("%s: `refresh` must be the [refresh] table", ConfigName)
	}
	if unknown := unknownKeys(table, refreshKeys); len(unknown) > 0 {
		return errf("%s: [refresh]: unknown key(s) %s; allowed: %s", ConfigName, reprList(unknown), sortedAllowed(refreshKeys))
	}
	if v, ok := table["auto"]; ok {
		if _, isBool := v.(bool); !isBool {
			return errf("%s: [refresh]: auto must be true or false", ConfigName)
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
			return errf("%s: [%s] `choice` must be \"own\" or \"playbook\", got %s", ConfigName, name, reprValue(v, nil))
		}
	}
	if v, ok := table["format"]; ok {
		if n, isInt := v.(int64); !isInt || n < 1 || n > math.MaxInt32 {
			return errf("%s: [%s] `format` must be a positive integer, got %s", ConfigName, name, reprValue(v, nil))
		}
		if !hasChoice {
			return errf("%s: [%s] `format` is set without `choice`: add [%s] choice = \"own\" or \"playbook\", or remove `format`", ConfigName, name, name)
		}
	}
	return nil
}

// checkElixirTable checks the [elixir] table of a config that lists "elixir" (absent: the
// defaults): its keys, the two folder keys, then each [[elixir.files]] table in order.
func checkElixirTable(cfg map[string]any, keys []toml.Key, stacks []string) error {
	table := map[string]any{}
	if raw, present := cfg["elixir"]; present {
		m, ok := raw.(map[string]any)
		if !ok {
			return errf("%s: `elixir` must be the [elixir] table", ConfigName)
		}
		table = m
	}
	if unknown := unknownKeys(table, elixirKeys); len(unknown) > 0 {
		return errf("%s: [elixir]: unknown key(s) %s; allowed: %s", ConfigName, reprList(unknown), sortedAllowed(elixirKeys))
	}
	if err := checkElixirFolders(table); err != nil {
		return err
	}
	files, err := elixirFileTables(table)
	if err != nil {
		return err
	}
	var others []string
	for _, s := range stacks {
		if s != "elixir" {
			others = append(others, s)
		}
	}
	seen := map[string]bool{}
	for i, f := range files {
		if err := checkElixirFile(i, f, keys, others, seen); err != nil {
			return err
		}
	}
	return nil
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
			return errf("%s: [elixir] `%s` must be a non-empty string", ConfigName, key)
		}
	}
	house, ok := table["house_dir"].(string)
	if !ok {
		house = elixirDefaults["house_dir"]
	}
	if hasSpace(house) || isAbs(house) || firstSegmentIsParent(house) {
		return errf("%s: [elixir] `house_dir` must be a relative path inside the project, without whitespace (got %s; the header names it)", ConfigName, pyRepr(house))
	}
	return nil
}

// elixirFileTables is the `files` list of the [elixir] table, each element a table.
func elixirFileTables(table map[string]any) ([]map[string]any, error) {
	v, ok := table["files"]
	if !ok {
		return nil, nil
	}
	list, isList := v.([]any)
	if !isList {
		return nil, errf("%s: [elixir] `files` must be [[elixir.files]] tables", ConfigName)
	}
	files := make([]map[string]any, 0, len(list))
	for _, f := range list {
		m, isMap := f.(map[string]any)
		if !isMap {
			return nil, errf("%s: [elixir] `files` must be [[elixir.files]] tables", ConfigName)
		}
		files = append(files, m)
	}
	return files, nil
}

// checkElixirFile checks the i-th [[elixir.files]] table: its name (against the other stacks'
// output names and the names seen so far), its keys, `sources`, `paths` and `house`.
func checkElixirFile(i int, f map[string]any, keys []toml.Key, others []string, seen map[string]bool) error {
	nameRaw := f["name"]
	name, isStr := nameRaw.(string)
	if !isStr || !elixirFileRe.MatchString(name) {
		return errf("%s: [[elixir.files]] #%d: `name` must be a file name such as liveview.md (a-z, 0-9, then also _ . -, ending .md), got %s", ConfigName, i+1, reprValue(nameRaw, keys))
	}
	where := "[[elixir.files]] " + pyRepr(name)
	for _, p := range append([]string{"core"}, others...) {
		if strings.HasPrefix(name, p+"-") {
			return errf("%s: %s: the name collides with the %s-*.md files that fetch-rules writes; pick another name", ConfigName, where, p)
		}
	}
	if seen[name] {
		return errf("%s: %s: duplicate name", ConfigName, where)
	}
	seen[name] = true
	if unknown := unknownKeys(f, elixirFileKeys); len(unknown) > 0 {
		return errf("%s: %s: unknown key(s) %s; allowed: %s", ConfigName, where, reprList(unknown), sortedAllowed(elixirFileKeys))
	}
	if sources, ok := stringList(f["sources"]); !ok || len(sources) == 0 {
		return errf("%s: %s: `sources` must be a non-empty list of strings", ConfigName, where)
	}
	if v, ok := f["paths"]; ok {
		paths, ok := stringList(v)
		if !ok {
			return errf("%s: %s: `paths` must be a list of strings", ConfigName, where)
		}
		for _, p := range paths {
			if strings.HasPrefix(p, ":") && !slices.Contains(pathsShorthands, p) {
				return errf("%s: %s: unknown `paths` shorthand %s; the only shorthand is %s", ConfigName, where, pyRepr(p), strings.Join(pathsShorthands, ", "))
			}
		}
	}
	if v, ok := f["house"]; ok {
		if _, isStr := v.(string); !isStr {
			return errf("%s: %s: `house` must be a string", ConfigName, where)
		}
	}
	return nil
}

// hasSpace reports whether s holds a white-space character in the sense of pycompat.IsPySpace.
func hasSpace(s string) bool { return strings.ContainsFunc(s, pycompat.IsPySpace) }

// isAbs reports a rooted path as on POSIX; a drive path is absolute too, so the refusal
// holds on Windows.
func isAbs(p string) bool { return strings.HasPrefix(p, "/") || filepath.IsAbs(p) }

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
