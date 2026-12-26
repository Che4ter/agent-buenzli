package lintsetup

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/Che4ter/agent-buenzli/core/go/mdscan"
	"github.com/google/go-cmp/cmp"
)

// The headings of the stack README above the blocks that the tests read.
const (
	libraryTable  = "Table 1: library"
	binaryTable   = "Table 2: binary"
	clippyConf    = "clippy.toml"
	besideBinary  = "A library beside a binary"
	serviceLine   = "A service"
	publishedLine = "A published crate"
	parserLine    = "A module that parses outside data"
	testLines     = "Tests"
	banEverywhere = "Long-running programs and libraries"
	banAsync      = "Module `async`"
	banHTTP       = "Module `http-client`"
	suppression   = "Suppressing a lint"
	noUnsafeLine  = "No unsafe"
	bansPerModule = "Bans per module"
	datedBlock    = "Existing code: the dated block"
	gate          = "The gate"
	setupItems    = "Setup items"
	denyToml      = "deny.toml"
	migration     = "Migration"
	lintProfile   = "Lint profile"
	crateLines    = "Lines at the top of a crate"
)

// The lints of the two tables. A lint that is not here is in neither table, and one that is here
// stands in both, unless it is in libraryOnly.
var (
	// libraryOnly are the lints of the library table that the binary table leaves out.
	libraryOnly = []string{
		"clippy.exit", "clippy.print_stderr", "clippy.print_stdout",
		"rust.missing_debug_implementations", "rust.unreachable_pub",
	}
	groupLevels = map[string]string{
		"correctness": "deny", "suspicious": "warn", "style": "warn",
		"complexity": "warn", "perf": "warn", "pedantic": "warn",
	}
	onByName = []string{
		"allow_attributes", "allow_attributes_without_reason", "dbg_macro", "expect_used",
		"let_underscore_must_use", "redundant_clone", "todo", "undocumented_unsafe_blocks",
		"unused_result_ok", "unwrap_used", "use_self",
	}
	offByName = []string{
		"cast_possible_truncation", "cast_possible_wrap", "cast_precision_loss", "cast_sign_loss",
		"default_trait_access", "doc_markdown", "enum_glob_use", "explicit_into_iter_loop",
		"explicit_iter_loop", "float_cmp", "format_push_string", "if_not_else", "ignored_unit_patterns",
		"implicit_hasher", "items_after_statements", "large_stack_arrays", "map_unwrap_or", "match_same_arms",
		"match_wildcard_for_single_variants", "missing_errors_doc", "missing_panics_doc",
		"must_use_candidate", "needless_for_each", "needless_pass_by_value",
		"needless_raw_string_hashes", "range_plus_one", "redundant_closure_for_method_calls", "redundant_else",
		"ref_as_ptr", "semicolon_if_nothing_returned", "similar_names", "single_match_else",
		"struct_excessive_bools", "unnecessary_wraps", "unreadable_literal",
		"used_underscore_binding", "wildcard_imports",
	}
	// notSet are lints that a table names in a comment only: it leaves them off too.
	notSet = []string{
		"assertions_on_result_states", "cargo_common_metadata", "cfg_not_test", "indexing_slicing",
		"map_err_ignore", "missing_docs", "string_slice",
	}
)

// wantTables are the two tables as lints reads them.
func wantTables() (library, binary map[string]string) {
	binary = map[string]string{"rust.unsafe_code": "deny"}
	for name, level := range groupLevels {
		binary["clippy."+name] = level + " group"
	}
	for _, name := range onByName {
		binary["clippy."+name] = "warn"
	}
	for _, name := range offByName {
		binary["clippy."+name] = "allow"
	}
	library = maps.Clone(binary)
	for _, name := range libraryOnly {
		library[name] = "warn"
	}
	return library, binary
}

// readDoc is a file of the stack, by its path below the stack's folder.
func readDoc(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// readmeSection is the section of the stack README with this heading, up to the next heading of
// any level: its text outside the fenced blocks, and the blocks of the given language.
func readmeSection(t *testing.T, heading, lang string) (text string, blocks []string) {
	t.Helper()
	var (
		block, prose strings.Builder
		in, fence    bool
		info         string
		headings     int
	)
	for line := range strings.Lines(readDoc(t, "README.md")) {
		bare := strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(bare, "```"):
			if fence {
				if in && info == lang {
					blocks = append(blocks, block.String())
				}
				block.Reset()
			} else {
				info = strings.TrimPrefix(bare, "```")
			}
			fence = !fence
		case fence:
			block.WriteString(line)
		case strings.HasPrefix(bare, "#"):
			in = strings.TrimLeft(bare, "# ") == heading
			if in {
				headings++
			}
		case in:
			prose.WriteString(line)
		}
	}
	if headings != 1 {
		t.Fatalf("README.md, heading %q: found %d times, want once", heading, headings)
	}
	return prose.String(), blocks
}

// readmeBlock is the one fenced block of the given language in the section with this heading.
func readmeBlock(t *testing.T, heading, lang string) string {
	t.Helper()
	_, blocks := readmeSection(t, heading, lang)
	if len(blocks) != 1 {
		t.Fatalf("README.md, heading %q: %d %s blocks, want one", heading, len(blocks), lang)
	}
	return blocks[0]
}

func decode(t *testing.T, what, text string) map[string]any {
	t.Helper()
	var m map[string]any
	if _, err := toml.Decode(text, &m); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	return m
}

// lints are the entries of a lint table block as "tool.name" to "level" or "level priority N".
func lints(t *testing.T, heading string) map[string]string {
	t.Helper()
	tables := table(decode(t, heading, readmeBlock(t, heading, "toml")), "lints")
	got := map[string]string{}
	for tool := range tables {
		for name, value := range table(tables, tool) {
			switch v := value.(type) {
			case string:
				got[tool+"."+name] = v
			case map[string]any:
				level, _ := v["level"].(string)
				priority, ok := v["priority"].(int64)
				if !ok || priority != -1 || len(v) != 2 {
					t.Errorf("%s: group %s is %v, want a level and priority -1", heading, name, v)
				}
				got[tool+"."+name] = level + " group"
			default:
				t.Errorf("%s: %s.%s is %v", heading, tool, name, v)
			}
		}
	}
	return got
}

func TestReadmeTables(t *testing.T) {
	library, binary := wantTables()
	for heading, want := range map[string]map[string]string{libraryTable: library, binaryTable: binary} {
		if diff := cmp.Diff(want, lints(t, heading)); diff != "" {
			t.Errorf("%s (-want +got):\n%s", heading, diff)
		}
	}

	want := map[string]any{
		"allow-unwrap-in-tests": true, "allow-expect-in-tests": true, "allow-dbg-in-tests": true,
		"allow-print-in-tests": true, "allow-indexing-slicing-in-tests": true, "allow-unwrap-types": []any{"std::sync::LockResult", "std::thread::Result"},
		"too-many-lines-threshold": int64(150), "avoid-breaking-exported-api": false,
	}
	if diff := cmp.Diff(want, decode(t, clippyConf, readmeBlock(t, clippyConf, "toml"))); diff != "" {
		t.Errorf("clippy.toml (-want +got):\n%s", diff)
	}

	const testLine = "#![cfg_attr(test, allow(clippy::let_underscore_must_use, clippy::unused_result_ok, " +
		"reason = \"tests drop values on purpose\"))]\n"
	for heading, want := range map[string]string{
		besideBinary: "#![warn(unreachable_pub, missing_debug_implementations, clippy::print_stdout, " +
			"clippy::print_stderr, clippy::exit)]\n",
		serviceLine:   "#![warn(clippy::print_stdout, clippy::print_stderr)]\n",
		publishedLine: "#![warn(missing_docs, clippy::missing_errors_doc, clippy::cargo_common_metadata)]\n",
		parserLine: "#![cfg_attr(not(test), warn(clippy::indexing_slicing, " +
			"clippy::cast_possible_truncation))]\n",
		noUnsafeLine: "#![forbid(unsafe_code)]\n",
		testLines:    "#![cfg(test)]\n" + testLine,
	} {
		if diff := cmp.Diff(want, readmeBlock(t, heading, "rust")); diff != "" {
			t.Errorf("%s (-want +got):\n%s", heading, diff)
		}
	}

	const gateLines = `cargo fmt --check
CARGO_BUILD_WARNINGS=deny cargo clippy --workspace --all-targets
CARGO_BUILD_WARNINGS=deny cargo test --workspace
CARGO_BUILD_WARNINGS=deny cargo doc --workspace --no-deps
`
	if diff := cmp.Diff(gateLines, readmeBlock(t, gate, "sh")); diff != "" {
		t.Errorf("the gate (-want +got):\n%s", diff)
	}

	age := map[string]any{"registry": map[string]any{"global-min-publish-age": "3 days"}}
	if diff := cmp.Diff(age, decode(t, setupItems, readmeBlock(t, setupItems, "toml"))); diff != "" {
		t.Errorf(".cargo/config.toml (-want +got):\n%s", diff)
	}

	deny := map[string]any{
		"bans": map[string]any{"deny": []map[string]any{
			{"crate": "openssl-sys", "reason": "TLS through rustls only"},
			{"crate": "native-tls", "reason": "TLS through rustls only"},
		}},
		"licenses": map[string]any{
			"allow":   []any{"MIT", "Apache-2.0"},
			"private": map[string]any{"ignore": true},
		},
	}
	got := decode(t, denyToml, readmeBlock(t, denyToml, "toml"))
	// An array of inline tables decodes as []any, one of [[tables]] as []map[string]any.
	if bans, ok := got["bans"].(map[string]any); ok {
		list, _ := bans["deny"].([]any)
		var entries []map[string]any
		for _, e := range list {
			m, _ := e.(map[string]any)
			entries = append(entries, m)
		}
		if entries != nil {
			bans["deny"] = entries
		}
	}
	if diff := cmp.Diff(deny, got); diff != "" {
		t.Errorf("deny.toml (-want +got):\n%s", diff)
	}

	// Instructions that no block holds.
	for _, tc := range []struct{ heading, sentence string }{
		{testLines, "Each crate root below `tests/` or `benches/` (`x.rs` or `x/main.rs`) starts with both lines."},
		{gate, "In CI, Clippy, test and doc also take `--locked` (SUPPLY-01)."},
		{gate, "add `cargo test --workspace --doc` if the workspace has a library."},
		{lintProfile, "An example is no binary here: with table 1, one that prints has " +
			"`#[expect(clippy::print_stdout, reason = \"…\")]` on its `main`. " +
			"A bench needs none: its test lines (below) cover it."},
		{crateLines, "After copying them run `cargo fmt`, else the gate's first command fails."},
		{setupItems, "the test lines and, with table 1, the `expect` of a printing example. Then run `cargo fmt`."},
		{setupItems, "(one that an inner line turns on leaves that line too)"},
		{setupItems, "`cargo update -p <crate> --precise <version> " +
			"--config 'resolver.incompatible-publish-age=\"allow\"'`"},
		// A lint of the line at the top of lib.rs cannot be switched off by the dated block.
		{datedBlock, "A lint that an inner line at the top of a crate turns on leaves that line too"},
		{migration, "rewrite every citation of a dropped id to `DROPPED-<id>` or remove it"},
	} {
		if text, _ := readmeSection(t, tc.heading, ""); !strings.Contains(text, tc.sentence) {
			t.Errorf("%s: the sentence is not there: %s", tc.heading, tc.sentence)
		}
	}

	// The line of the README is the line of the rule.
	line := strings.TrimSpace(readmeBlock(t, besideBinary, "rust"))
	if !strings.Contains(readDoc(t, "modules/cli.md"), "`"+line+"`") {
		t.Errorf("modules/cli.md does not hold the line %s", line)
	}
}

// rustFence opens a block of Rust code, also one with attributes such as rust,ignore, in a list
// item or indented.
var rustFence = regexp.MustCompile("^[ \t]*(?:(?:[-+*]|[0-9]+[.)]) +)?(?:```+|~~~+)[ \t]*(?:rust|rs)\\b")

// TestRustBlocksAreCompiled: every Rust block of the stack is one that a real test compiles:
// realCrateLines (the lines of a crate), realNoUnsafe, realTestLines, realBanOwners and
// realSuppression. A new
// block needs a real test and its place here.
func TestRustBlocksAreCompiled(t *testing.T) {
	var got []string
	stack := filepath.Join("..", "..")
	err := filepath.WalkDir(stack, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
			return err
		}
		rel, err := filepath.Rel(stack, path)
		if err != nil {
			return err
		}
		var fence mdscan.Fence
		heading := ""
		for line := range strings.Lines(readDoc(t, filepath.ToSlash(rel))) {
			bare := strings.TrimRight(line, "\r\n")
			if rustFence.MatchString(bare) {
				got = append(got, filepath.ToSlash(rel)+": "+heading)
			}
			if !fence.Step(bare) && strings.HasPrefix(bare, "#") {
				heading = strings.TrimLeft(bare, "# ")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, heading := range []string{
		besideBinary, serviceLine, publishedLine, parserLine, noUnsafeLine, testLines, bansPerModule, suppression,
	} {
		want = append(want, "README.md: "+heading)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Rust blocks and their real tests (-want +got):\n%s", diff)
	}
}

// TestReadmeMigrationList: the commands of the migration name every lint that a table leaves off.
func TestReadmeMigrationList(t *testing.T) {
	_, blocks := readmeSection(t, migration, "sh")
	var patterns [][]string
	for _, block := range blocks {
		for _, m := range regexp.MustCompile(`git grep -nwE '([^']*)'`).FindAllStringSubmatch(block, -1) {
			patterns = append(patterns, strings.Split(m[1], "|"))
		}
	}
	if len(patterns) != 2 {
		t.Fatalf("%d searches for lint names, want one for both tables and one for table 2", len(patterns))
	}
	slices.Sort(patterns[0])
	if diff := cmp.Diff(slices.Sorted(slices.Values(slices.Concat(offByName, notSet))), patterns[0]); diff != "" {
		t.Errorf("lints that both tables leave off (-want +got):\n%s", diff)
	}
	// The five of the library table. "exit" alone would find every call of process::exit.
	table2 := []string{
		"clippy::(exit", "print_stderr", "print_stdout)", "missing_debug_implementations", "unreachable_pub",
	}
	if diff := cmp.Diff(table2, patterns[1]); diff != "" {
		t.Errorf("lints that only table 2 leaves off (-want +got):\n%s", diff)
	}
}

// banSections are the headings of the sections of a Markdown text that hold a fenced block of
// bans, each once, in order.
func banSections(doc string) []string {
	var (
		got     []string
		fence   mdscan.Fence
		heading string
	)
	for line := range strings.Lines(doc) {
		bare := strings.TrimRight(line, "\r\n")
		switch {
		case !fence.Step(bare):
			if strings.HasPrefix(bare, "#") {
				heading = strings.TrimLeft(bare, "# ")
			}
		case strings.Contains(bare, "disallowed-") || strings.Contains(bare, "await-holding-invalid-types"):
			got = append(got, heading)
		}
	}
	return slices.Compact(got)
}

// TestBanSectionsAreListed: every section of the README with a block of bans is in banHeadings,
// the list that the tests of the bans read.
func TestBanSectionsAreListed(t *testing.T) {
	if diff := cmp.Diff(banHeadings, banSections(readDoc(t, "README.md"))); diff != "" {
		t.Errorf("sections with a block of bans (-banHeadings +README):\n%s", diff)
	}
}

func TestBanSections(t *testing.T) {
	for _, tc := range []struct {
		name, doc string
		want      []string
	}{
		{"methods", "## A\n```toml\ndisallowed-methods = [\n]\n```\n", []string{"A"}},
		{"types only", "## A\n```toml\nawait-holding-invalid-types = [\n]\n```\n", []string{"A"}},
		{"after a comment in the block", "## A\n```toml\n# B\ndisallowed-macros = []\n```\n", []string{"A"}},
		{"prose", "## A\nSet disallowed-methods or await-holding-invalid-types.\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if diff := cmp.Diff(tc.want, banSections(tc.doc)); diff != "" {
				t.Errorf("banSections(%q) (-want +got):\n%s", tc.doc, diff)
			}
		})
	}
}

// bans are the entries of one block of bans: the paths by key. invalid are the paths with
// allow-invalid.
func bans(t *testing.T, heading string) (got map[string][]string, invalid []string) {
	t.Helper()
	got = map[string][]string{}
	for key, value := range decode(t, heading, readmeBlock(t, heading, "toml")) {
		entries, ok := value.([]map[string]any)
		if !ok {
			// An inline array of inline tables decodes as []any.
			list, _ := value.([]any)
			for _, e := range list {
				m, _ := e.(map[string]any)
				entries = append(entries, m)
			}
		}
		for _, e := range entries {
			path, _ := e["path"].(string)
			keys := 2
			if v, ok := e["allow-invalid"]; ok {
				if v != true {
					t.Errorf("%s: entry %v, want allow-invalid = true or none", heading, e)
				}
				invalid = append(invalid, path)
				keys++
			}
			if reason, _ := e["reason"].(string); path == "" || reason == "" || len(e) != keys {
				t.Errorf("%s: entry %v, want a path and a reason", heading, e)
			}
			got[key] = append(got[key], path)
		}
	}
	return got, invalid
}

func TestReadmeBans(t *testing.T) {
	// missing are the items that a crate of a project may not have: a feature of it is off.
	client := []string{"reqwest::get", "reqwest::Client::new", "rustls::ClientConfig::dangerous", "rustls::ConfigBuilder::dangerous"}
	missing := []string{"reqwest::Response::json", "reqwest::Response::text_with_charset"}
	client = append(client, "reqwest::Response::bytes", "reqwest::Response::text")
	for _, item := range []string{
		"get", "Client::new", "Response::bytes", "Response::text", "Response::text_with_charset",
		"Response::json", "Response::copy_to",
	} {
		missing = append(missing, "reqwest::blocking::"+item)
	}
	for _, method := range []string{
		"tls_danger_accept_invalid_certs", "tls_danger_accept_invalid_hostnames",
		"danger_accept_invalid_certs", "danger_accept_invalid_hostnames",
	} {
		missing = append(missing, "reqwest::ClientBuilder::"+method, "reqwest::blocking::ClientBuilder::"+method)
	}
	client = append(client, missing...)
	for _, tc := range []struct {
		heading string
		want    map[string][]string
		invalid []string
	}{
		{banEverywhere, map[string][]string{"disallowed-methods": {"std::boxed::Box::leak", "std::mem::forget"}}, nil},
		{banAsync, map[string][]string{
			"disallowed-methods":          {"tokio::sync::mpsc::unbounded_channel"},
			"await-holding-invalid-types": {"tracing::span::Entered", "tracing::span::EnteredSpan"},
		}, nil},
		{banHTTP, map[string][]string{"disallowed-methods": client}, missing},
	} {
		t.Run(tc.heading, func(t *testing.T) {
			got, invalid := bans(t, tc.heading)
			for _, paths := range got {
				slices.Sort(paths)
			}
			for _, paths := range tc.want {
				slices.Sort(paths)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("bans (-want +got):\n%s", diff)
			}
			slices.Sort(invalid)
			slices.Sort(tc.invalid)
			if diff := cmp.Diff(tc.invalid, invalid); diff != "" {
				t.Errorf("entries with allow-invalid (-want +got):\n%s", diff)
			}
		})
	}
}
