package lintsetup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
	"github.com/google/go-cmp/cmp"
)

// finding is one message of Clippy or the compiler: its lint and the place, as "file:line".
type finding struct{ Lint, Place string }

// clippy runs Clippy in dir over every target and returns the findings, each once, sorted. It
// fails the test on an error, on a lint name nobody knows and on a message about clippy.toml.
func clippy(t *testing.T, dir string) []finding {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cargo", "clippy", "--offline", "--all-targets", "--message-format=json")
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("cargo clippy: %v\n%s\n%s", err, stderr.String(), stdout.String())
	}
	var got []finding
	for line := range bytes.Lines(stdout.Bytes()) {
		var m struct {
			Reason  string
			Message struct {
				Level    string
				Rendered string
				Code     struct{ Code string }
				Spans    []struct {
					File    string `json:"file_name"`
					Line    int    `json:"line_start"`
					Primary bool   `json:"is_primary"`
				}
			}
		}
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatalf("cargo clippy: %v", err)
		}
		if m.Reason != "compiler-message" {
			continue
		}
		code := m.Message.Code.Code
		if m.Message.Level == "error" || code == "E0602" || code == "unknown_lints" ||
			strings.Contains(m.Message.Rendered, "clippy.toml:") {
			t.Fatalf("cargo clippy: %s", m.Message.Rendered)
		}
		for _, span := range m.Message.Spans {
			if code != "" && span.Primary {
				got = append(got, finding{code, fmt.Sprintf("%s:%d", filepath.ToSlash(span.File), span.Line)})
			}
		}
	}
	sortFindings(got)
	return slices.Compact(got)
}

func sortFindings(f []finding) {
	slices.SortFunc(f, func(a, b finding) int { return strings.Compare(a.Place+" "+a.Lint, b.Place+" "+b.Lint) })
}

// lineOf is the place of the only line of body that holds mark.
func lineOf(t *testing.T, file, body, mark string) string {
	t.Helper()
	if strings.Count(body, mark) != 1 {
		t.Fatalf("%s: %q is not there once", file, mark)
	}
	before, _, _ := strings.Cut(body, mark)
	return fmt.Sprintf("%s:%d", file, strings.Count(before, "\n")+1)
}

// only are the findings of these lints.
func only(got []finding, lintNames ...string) []finding {
	return slices.DeleteFunc(slices.Clone(got), func(f finding) bool { return !slices.Contains(lintNames, f.Lint) })
}

const scratchPackage = "[package]\nname = \"p\"\nversion = \"0.1.0\"\nedition = \"2024\"\n"

// realTables: each table, with the README's clippy.toml, in a package of its own.
func realTables(t *testing.T) {
	const code = `//! A scratch crate.

/// Reads a number.
pub fn number(s: &str) -> u8 {
    s.parse().unwrap()
}

/// Reads under a lock and joins a thread.
pub fn shared(m: &std::sync::Mutex<u8>) -> u8 {
    let locked = *m.lock().unwrap();
    let joined = std::thread::spawn(|| 1).join().unwrap();
    locked + joined
}

/// Appends a number.
pub fn append(out: &mut String, n: u8) {
    out.push_str(&format!("{n}"));
}

#[cfg(test)]
mod tests {
    #[test]
    fn reads() {
        assert_eq!("1".parse::<u8>().unwrap(), super::number("1"));
    }
}
`
	for _, heading := range []string{libraryTable, binaryTable} {
		t.Run(heading, func(t *testing.T) {
			dir := build(t, map[string]string{
				"Cargo.toml":  scratchPackage + readmeBlock(t, heading, "toml"),
				"clippy.toml": readmeBlock(t, clippyConf, "toml"),
				"src/lib.rs":  code,
			})
			want := []finding{{"clippy::unwrap_used", lineOf(t, "src/lib.rs", code, "s.parse().unwrap()")}}
			if diff := cmp.Diff(want, clippy(t, dir)); diff != "" {
				t.Errorf("findings (-want +got):\n%s", diff)
			}
		})
	}
}

// realTestLines: the two lines of each crate root below tests/ and benches/, and the second one in
// the crate root, of a workspace member.
func realTestLines(t *testing.T) {
	lines := readmeBlock(t, testLines, "rust")
	_, second, ok := strings.Cut(lines, "\n")
	if !ok {
		t.Fatalf("test lines: %q, want two lines", lines)
	}
	const lib = `//! A scratch crate.

/// Fails or not.
///
/// # Errors
///
/// Never.
pub fn save() -> Result<(), std::fmt::Error> {
    Ok(())
}

#[cfg(test)]
mod tests {
    #[test]
    fn saves() {
        let _ = super::save();
        super::save().ok();
    }
}
`
	const it = `fn number() -> u8 {
    "1".parse().unwrap()
}

#[test]
fn saves() {
    let _ = p::save();
    assert_eq!(number(), 1);
}
`
	ws := func(libTop, itTop string) (dir string, want []finding) {
		libBody, itBody := libTop+lib, itTop+it
		files := map[string]string{
			"Cargo.toml": "[workspace]\nmembers = [\"crates/p\"]\nresolver = \"3\"\n" +
				strings.ReplaceAll(readmeBlock(t, libraryTable, "toml"), "[lints.", "[workspace.lints."),
			"clippy.toml": readmeBlock(t, clippyConf, "toml"),
			// A bench with its own main keeps it under the two lines.
			"crates/p/Cargo.toml": scratchPackage + "[lints]\nworkspace = true\n" +
				"[[bench]]\nname = \"own\"\nharness = false\n",
			"crates/p/src/lib.rs":     libBody,
			"crates/p/benches/own.rs": itTop + "fn main() {}\n",
		}
		want = []finding{
			{"clippy::let_underscore_must_use", lineOf(t, "crates/p/src/lib.rs", libBody, "let _ = super::save();")},
			{"clippy::unused_result_ok", lineOf(t, "crates/p/src/lib.rs", libBody, "super::save().ok();")},
		}
		for _, file := range []string{"crates/p/tests/it.rs", "crates/p/tests/x/main.rs", "crates/p/benches/b.rs"} {
			files[file] = itBody
			want = append(want,
				finding{"clippy::let_underscore_must_use", lineOf(t, file, itBody, "let _ = p::save();")},
				finding{"clippy::unwrap_used", lineOf(t, file, itBody, `"1".parse().unwrap()`)})
		}
		return build(t, files), want
	}
	lints := []string{"clippy::let_underscore_must_use", "clippy::unused_result_ok", "clippy::unwrap_used"}

	dir, _ := ws(second, lines)
	if got := only(clippy(t, dir), lints...); len(got) != 0 {
		t.Errorf("with the lines: %v", got)
	}
	dir, want := ws("", "")
	sortFindings(want)
	if diff := cmp.Diff(want, only(clippy(t, dir), lints...)); diff != "" {
		t.Errorf("without the lines (-want +got):\n%s", diff)
	}
}

// realCrateLines: the lines a crate root or a module adds to the tables.
func realCrateLines(t *testing.T) {
	const lib = `//! A scratch crate.

/// Public in a private module.
mod inner {
    pub fn reached_by_nobody() {}
}

/// Prints and ends the process.
pub struct Loud;

impl Loud {
    /// Prints.
    pub fn say() {
        inner::reached_by_nobody();
        println!("out");
        eprintln!("err");
    }

    /// Ends the process from a method: clippy::exit says nothing here.
    pub fn leave() {
        std::process::exit(2);
    }
}

impl Drop for Loud {
    fn drop(&mut self) {
        std::process::exit(3);
    }
}

/// Ends the process. Clippy reports this in a free function.
pub fn quit() {
    std::process::exit(1);
}
`
	const main = `fn main() {
    println!("out");
}
`
	line := readmeBlock(t, besideBinary, "rust")
	lints := []string{
		"unreachable_pub", "missing_debug_implementations", "clippy::print_stdout", "clippy::print_stderr", "clippy::exit",
	}
	pkg := func(libTop, mainTop string) []finding {
		return only(clippy(t, build(t, map[string]string{
			"Cargo.toml":  scratchPackage + readmeBlock(t, binaryTable, "toml"),
			"clippy.toml": readmeBlock(t, clippyConf, "toml"),
			"src/lib.rs":  libTop + lib,
			"src/main.rs": mainTop + main,
		})), lints...)
	}
	reported := func(got []finding) []string {
		var names []string
		for _, f := range got {
			file, _, _ := strings.Cut(f.Place, ":")
			names = append(names, file+" "+f.Lint)
		}
		slices.Sort(names)
		return names
	}
	want := []string{
		"src/lib.rs clippy::exit", "src/lib.rs clippy::print_stderr", "src/lib.rs clippy::print_stdout",
		"src/lib.rs missing_debug_implementations", "src/lib.rs unreachable_pub",
	}
	if diff := cmp.Diff(want, reported(pkg(line, ""))); diff != "" {
		t.Errorf("a library beside a binary (-want +got):\n%s", diff)
	}
	if got := pkg("", ""); len(got) != 0 {
		t.Errorf("without the line: %v", got)
	}
	want = []string{"src/main.rs clippy::print_stdout"}
	if diff := cmp.Diff(want, reported(pkg("", readmeBlock(t, serviceLine, "rust")))); diff != "" {
		t.Errorf("a service (-want +got):\n%s", diff)
	}

	const published = `
pub fn parse(s: &str) -> Result<u8, std::num::ParseIntError> {
    s.parse()
}
`
	const parser = `
/// The first byte, cut.
pub fn first(b: &[u8], n: u64) -> u8 {
    b[0] + n as u8
}
`
	for _, tc := range []struct {
		heading, body string
		want          []string
	}{
		{publishedLine, published, []string{"clippy::cargo_common_metadata", "clippy::missing_errors_doc", "missing_docs"}},
		{parserLine, parser, []string{"clippy::cast_possible_truncation", "clippy::indexing_slicing"}},
	} {
		lintsOf := func(top string) []string {
			var names []string
			for _, f := range clippy(t, build(t, map[string]string{
				"Cargo.toml":  scratchPackage + readmeBlock(t, libraryTable, "toml"),
				"clippy.toml": readmeBlock(t, clippyConf, "toml"),
				"src/lib.rs":  top + "//! A scratch crate.\n" + tc.body,
			})) {
				names = append(names, f.Lint)
			}
			// cargo_common_metadata names no line of the source.
			slices.Sort(names)
			return slices.Compact(names)
		}
		if diff := cmp.Diff(tc.want, lintsOf(readmeBlock(t, tc.heading, "rust"))); diff != "" {
			t.Errorf("%s (-want +got):\n%s", tc.heading, diff)
		}
		if got := lintsOf(""); len(got) != 0 {
			t.Errorf("%s without the line: %v", tc.heading, got)
		}
	}
}

// realNoUnsafe: the table denies unsafe_code, which a reasoned expect lifts; under the line of
// "No unsafe" it does not.
func realNoUnsafe(t *testing.T) {
	const lib = `//! A scratch crate.

/// Reads a byte through a pointer.
#[expect(unsafe_code, reason = "a reference is a valid pointer")]
pub fn read(byte: &u8) -> u8 {
    // SAFETY: the pointer comes from a reference.
    unsafe { std::ptr::read(byte) }
}
`
	for _, tc := range []struct {
		name, line string
		want       []string
	}{
		{"without the line", "", nil},
		{"with the line", readmeBlock(t, noUnsafeLine, "rust"), []string{"E0453", "unsafe_code"}},
	} {
		dir := build(t, map[string]string{
			"Cargo.toml":  scratchPackage + readmeBlock(t, binaryTable, "toml"),
			"clippy.toml": readmeBlock(t, clippyConf, "toml"),
			"src/lib.rs":  tc.line + lib,
		})
		if diff := cmp.Diff(tc.want, errorCodes(t, dir)); diff != "" {
			t.Errorf("%s (-want +got):\n%s", tc.name, diff)
		}
	}
}

// errorCodes are the codes of the errors Clippy reports in dir, each once, sorted.
func errorCodes(t *testing.T, dir string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cargo", "clippy", "--offline", "--message-format=json")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()
	var codes []string
	for line := range bytes.Lines(out) {
		var m struct {
			Message struct {
				Level string
				Code  struct{ Code string }
			}
		}
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatalf("cargo clippy: %v", err)
		}
		if m.Message.Level == "error" && m.Message.Code.Code != "" {
			codes = append(codes, m.Message.Code.Code)
		}
	}
	if runErr != nil && len(codes) == 0 {
		t.Fatalf("cargo clippy: %v\n%s", runErr, stderr.String())
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}

// realParserTests: a unit test in a module that parses outside data may index and cast.
func realParserTests(t *testing.T) {
	const tests = `//! A scratch crate.

#[cfg(test)]
mod tests {
    #[test]
    fn indexes_and_casts() {
        let bytes: &[u8] = &[1, 2];
        assert_eq!(bytes[0], 1);
        let filled: Vec<u8> = (0..300_u64).map(|n| (n % 7) as u8).collect();
        assert_eq!(filled.len(), 300);
    }
}
`
	dir := build(t, map[string]string{
		"Cargo.toml":  scratchPackage + readmeBlock(t, libraryTable, "toml"),
		"clippy.toml": readmeBlock(t, clippyConf, "toml"),
		"src/lib.rs":  readmeBlock(t, parserLine, "rust") + tests,
	})
	if got := clippy(t, dir); len(got) != 0 {
		t.Errorf("a test that indexes and casts: %v", got)
	}
}

// realSuppression: the forms of the README compile with the library table and leave nothing.
func realSuppression(t *testing.T) {
	dir := build(t, map[string]string{
		"Cargo.toml":  scratchPackage + readmeBlock(t, libraryTable, "toml"),
		"clippy.toml": readmeBlock(t, clippyConf, "toml"),
		"src/lib.rs":  readmeBlock(t, suppression, "rust"),
	})
	if got := clippy(t, dir); len(got) != 0 {
		t.Errorf("the forms leave findings: %v", got)
	}
}

// Stand-ins for the crates whose items the README bans: the same paths, so that Clippy resolves an
// entry here as in the real crate. A test cannot download the crates themselves.
var standIns = map[string]string{
	"tokio": `pub mod sync {
    pub mod mpsc {
        pub fn unbounded_channel() {}
    }
}
`,
	// The guards drop something, as the real ones do: else nothing is held across the await.
	"tracing": `pub mod span {
    pub struct Entered;
    pub struct EnteredSpan;
    impl Drop for Entered {
        fn drop(&mut self) {}
    }
    impl Drop for EnteredSpan {
        fn drop(&mut self) {}
    }
}
`,
	"reqwest": `pub fn get() {}
` + reqwestTypes + `pub mod blocking {
    pub fn get() {}
` + reqwestTypes + `}
`,
	"rustls": `pub struct ClientConfig;
impl ClientConfig {
    pub fn dangerous(&mut self) {}
}
pub struct ConfigBuilder;
impl ConfigBuilder {
    pub fn dangerous(&mut self) {}
}
`,
}

// bareReqwest is reqwest without its optional features: no json, no charset, no TLS and no
// blocking client.
const bareReqwest = `pub fn get() {}
pub struct Response;
impl Response {
    pub fn bytes(self) {}
    pub fn text(self) {}
}
pub struct Client;
impl Client {
    pub fn new() -> Self {
        Self
    }
}
pub struct ClientBuilder;
`

const reqwestTypes = `pub struct Response;
impl Response {
    pub fn bytes(self) {}
    pub fn text(self) {}
    pub fn text_with_charset(self) {}
    pub fn json(self) {}
    pub fn copy_to(self) {}
}
pub struct Client;
impl Client {
    pub fn new() -> Self {
        Self
    }
}
pub struct ClientBuilder;
impl ClientBuilder {
    pub fn tls_danger_accept_invalid_certs(self) {}
    pub fn tls_danger_accept_invalid_hostnames(self) {}
    pub fn danger_accept_invalid_certs(self) {}
    pub fn danger_accept_invalid_hostnames(self) {}
}
`

// banHeadings are the sections of the README that hold a block of bans.
var banHeadings = []string{banEverywhere, banAsync, banHTTP}

// banArrays merges the blocks of bans into one array per key, as the README says to, and counts
// the entries it wrote.
func banArrays(t *testing.T) (arrays string, entries int) {
	t.Helper()
	lines := map[string]string{}
	for _, heading := range banHeadings {
		key := ""
		for line := range strings.Lines(readmeBlock(t, heading, "toml")) {
			switch {
			case strings.HasSuffix(line, "= [\n"):
				key, _, _ = strings.Cut(line, " ")
			case strings.HasPrefix(line, "  {"):
				lines[key] += line
				entries++
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(lines)) {
		arrays += key + " = [\n" + lines[key] + "]\n"
	}
	return arrays, entries
}

// realBans: every entry of the blocks of bans, merged into one clippy.toml, reports its use.
func realBans(t *testing.T) {
	methods, types := []string{}, []string{}
	for _, heading := range banHeadings {
		got, _ := bans(t, heading)
		for key, paths := range got {
			if key == "disallowed-methods" {
				methods = append(methods, paths...)
			} else {
				types = append(types, paths...)
			}
		}
	}
	arrays, _ := banArrays(t)
	conf := readmeBlock(t, clippyConf, "toml") + arrays

	var code strings.Builder
	code.WriteString("//! Calls what is banned.\n")
	var want []finding
	for i, p := range methods {
		var call string
		switch {
		case p == "std::mem::forget":
			call = p + "(String::new());"
		case p == "std::boxed::Box::leak":
			call = p + "(Box::new(1_u8));"
		case strings.Contains(p, "Response::") || strings.Contains(p, "ClientBuilder::"):
			call = p + "(" + p[:strings.LastIndex(p, "::")] + ");"
		case strings.HasSuffix(p, "::dangerous"):
			call = p + "(&mut " + p[:strings.LastIndex(p, "::")] + ");"
		default:
			call = p + "();"
		}
		fmt.Fprintf(&code, "/// Call %d.\npub fn call%d() { %s }\n", i, i, call)
		want = append(want, finding{"clippy::disallowed_methods", fmt.Sprintf("src/lib.rs:%d", 2*i+3)})
	}
	next := 2*len(methods) + 2
	for i, p := range types {
		fmt.Fprintf(&code, "/// Guard %d.\npub async fn guard%d() {\n    let _guard = %s;\n    std::future::ready(()).await;\n}\n", i, i, p)
		want = append(want, finding{"clippy::await_holding_invalid_type", fmt.Sprintf("src/lib.rs:%d", next+5*i+2)})
	}

	got := only(clippy(t, build(t, withStandIns(conf, code.String(), standIns))),
		"clippy::disallowed_methods", "clippy::await_holding_invalid_type")
	got = slices.DeleteFunc(got, func(f finding) bool { return !strings.HasPrefix(f.Place, "src/") })
	sortFindings(want)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("banned uses (-want +got):\n%s", diff)
	}

	// The same file in a project whose reqwest lacks features: clippy fails the test on any message
	// about clippy.toml.
	bare := maps.Clone(standIns)
	bare["reqwest"] = bareReqwest
	uses := "//! Uses every crate, so that Clippy loads it.\n"
	for i, name := range slices.Sorted(maps.Keys(bare)) {
		uses += fmt.Sprintf("pub use %s as _crate%d;\n", name, i)
	}
	clippy(t, build(t, withStandIns(conf, uses, bare)))
}

// withStandIns is a package with this clippy.toml and lib.rs that depends on these crates.
func withStandIns(conf, lib string, crates map[string]string) map[string]string {
	manifest := scratchPackage + "[dependencies]\n"
	files := map[string]string{"clippy.toml": conf, "src/lib.rs": lib}
	for name, src := range crates {
		manifest += name + " = { path = \"stand-ins/" + name + "\" }\n"
		files["stand-ins/"+name+"/Cargo.toml"] = strings.Replace(scratchPackage, `"p"`, `"`+name+`"`, 1)
		files["stand-ins/"+name+"/src/lib.rs"] = src
	}
	files["Cargo.toml"] = manifest
	return files
}

// denied runs Clippy in dir with warnings denied and returns its exit code.
func denied(t *testing.T, dir string, args ...string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cargo", append([]string{"clippy", "--offline"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "CARGO_BUILD_WARNINGS=deny")
	var failed *exec.ExitError
	if err := cmd.Run(); errors.As(err, &failed) {
		return failed.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return 0
}

// realBanOwners: the README's test of the owners of a ban lints clean under the library table and
// fails for the lift of a second module, which Clippy accepts.
func realBanOwners(t *testing.T) {
	const lift = `
use std::time::SystemTime;

/// Reads the clock.
#[must_use]
#[expect(clippy::disallowed_methods, reason = "reads the clock for the crate")]
pub fn now() -> SystemTime {
    SystemTime::now()
}
`
	const ban = `disallowed-methods = [{ path = "std::time::SystemTime::now", reason = "read in clock only" }]` + "\n"
	crate := func(lib, other string) string {
		return build(t, map[string]string{
			"Cargo.toml":      scratchPackage + readmeBlock(t, libraryTable, "toml"),
			"clippy.toml":     readmeBlock(t, clippyConf, "toml") + ban,
			"src/lib.rs":      lib,
			"src/clock.rs":    "//! The clock.\n" + lift,
			"src/deep/two.rs": other,
			"tests/owners.rs": readmeBlock(t, bansPerModule, "rust"),
		})
	}
	const lib = "//! A scratch crate.\npub mod clock;\n"
	const both = lib + "#[path = \"deep/two.rs\"]\npub mod two;\n"
	for _, tc := range []struct {
		name, dir string
		pass      bool
	}{
		{"the owner alone", crate(lib, "//! Not lifted.\n"), true},
		{"a second lift", crate(both, "//! Lifts too.\n"+lift), false},
		{"a lift by the group", crate(both, "//! Lifts too.\n"+strings.Replace(lift, "clippy::disallowed_methods", "clippy::style", 1)), false},
	} {
		if got := clippy(t, tc.dir); len(got) != 0 {
			t.Errorf("%s: clippy: %v", tc.name, got)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "cargo", "test", "--offline", "--test", "owners")
		cmd.Dir = tc.dir
		out, err := cmd.CombinedOutput()
		if tc.pass != (err == nil) || (!tc.pass && !strings.Contains(string(out), "src/deep/two.rs")) {
			t.Errorf("%s: cargo test: %v, want pass = %v\n%s", tc.name, err, tc.pass, out)
		}
	}
}

// realBesideLibrary: a library beside a binary with old findings, set up as the README says. The
// table's allow does not beat the line at the top of lib.rs.
func realBesideLibrary(t *testing.T) {
	const lib = `//! A scratch crate.

/// Prints.
pub fn old() {
    println!("old");
}
`
	line := readmeBlock(t, besideBinary, "rust")
	table := strings.ReplaceAll(readmeBlock(t, binaryTable, "toml"), "[lints.", "[workspace.lints.")
	dated := table + readmeBlock(t, datedBlock, "toml") + "print_stdout = \"allow\"                  # 1 finding\n"
	dated = strings.Replace(dated, "\nunwrap_used = ", "\n# unwrap_used = ", 1)
	for _, tc := range []struct {
		name, line string
		want       int
	}{
		{"the whole line", line, 101},
		{"the line without the lint of the block", strings.Replace(line, "clippy::print_stdout, ", "", 1), 0},
	} {
		dir := build(t, map[string]string{
			"Cargo.toml":           "[workspace]\nmembers = [\"crates/p\"]\nresolver = \"3\"\n" + dated,
			"clippy.toml":          readmeBlock(t, clippyConf, "toml"),
			"crates/p/Cargo.toml":  scratchPackage + "[lints]\nworkspace = true\n",
			"crates/p/src/lib.rs":  tc.line + lib,
			"crates/p/src/main.rs": "fn main() {\n    p::old();\n}\n",
		})
		if got := denied(t, dir, "--workspace", "--all-targets"); got != tc.want {
			t.Errorf("%s: exit %d, want %d", tc.name, got, tc.want)
		}
	}
}

// realExamples: with table 1 an example that prints needs the expect on its main. A bench has the
// README's test lines, which cover its printing: an expect there as well is unfulfilled.
func realExamples(t *testing.T) {
	const printing = `fn main() {
    println!("shown");
}
`
	const expect = "#[expect(clippy::print_stdout, reason = \"an example shows its result\")]\n"
	lines := readmeBlock(t, testLines, "rust")
	files := func(exampleTop, benchTop string) map[string]string {
		return map[string]string{
			"Cargo.toml": scratchPackage + "[[bench]]\nname = \"speed\"\nharness = false\n" +
				readmeBlock(t, libraryTable, "toml"),
			"clippy.toml":      readmeBlock(t, clippyConf, "toml"),
			"src/lib.rs":       "//! A scratch crate.\n",
			"examples/show.rs": exampleTop + printing,
			"benches/speed.rs": lines + benchTop + printing,
		}
	}
	want := []finding{{"clippy::print_stdout", "examples/show.rs:2"}}
	if diff := cmp.Diff(want, clippy(t, build(t, files("", "")))); diff != "" {
		t.Errorf("without the expect (-want +got):\n%s", diff)
	}
	if got := clippy(t, build(t, files(expect, ""))); len(got) != 0 {
		t.Errorf("with the expect on the example: %v", got)
	}
	// The expect stands below the two test lines.
	dir := build(t, files(expect, expect))
	want = []finding{{"unfulfilled_lint_expectations", "benches/speed.rs:3"}}
	if diff := cmp.Diff(want, clippy(t, dir)); diff != "" {
		t.Errorf("with the expect on the bench too (-want +got):\n%s", diff)
	}
	if got := denied(t, dir, "--all-targets"); got != 101 {
		t.Errorf("the gate with the expect on the bench too: exit %d, want 101", got)
	}
}

// realGate: under denied warnings the normal message format fails on a finding, the JSON one does
// not, and a lint named twice in the table is refused.
func realGate(t *testing.T) {
	code := "//! A scratch crate.\n\n/// Reads a number.\npub fn number(s: &str) -> u8 {\n    s.parse().unwrap()\n}\n"
	manifest := scratchPackage + readmeBlock(t, libraryTable, "toml")
	exit := func(manifest string, args ...string) int {
		t.Helper()
		return denied(t, build(t, map[string]string{"Cargo.toml": manifest, "src/lib.rs": code}), args...)
	}
	if got := exit(manifest); got != 101 {
		t.Errorf("cargo clippy: exit %d, want 101", got)
	}
	if got := exit(manifest, "--message-format=json"); got != 0 {
		t.Errorf("cargo clippy --message-format=json: exit %d, want 0", got)
	}
	// The dated block moves a lint from its line; a copy of the line is refused.
	block := readmeBlock(t, datedBlock, "toml")
	if got := exit(manifest + block); got != 101 {
		t.Errorf("a lint named twice: exit %d, want 101", got)
	}
	moved := strings.Replace(manifest, "\nunwrap_used = ", "\n# unwrap_used = ", 1) + block
	if got := exit(moved); got != 0 {
		t.Errorf("the lint moved to the dated block: exit %d, want 0", got)
	}
}

// TestRealReadmeTables runs what the stack README tells a project to copy.
func TestRealReadmeTables(t *testing.T) {
	rusttest.NeedTools(t, "cargo", "cargo-clippy")
	for _, tc := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"tables", realTables},
		{"test lines", realTestLines},
		{"crate lines", realCrateLines},
		{"no unsafe", realNoUnsafe},
		{"tests of a parser", realParserTests},
		{"suppression", realSuppression},
		{"bans", realBans},
		{"owners of a ban", realBanOwners},
		{"gate", realGate},
		{"a library beside a binary", realBesideLibrary},
		{"examples and benches", realExamples},
	} {
		t.Run(tc.name, tc.run)
	}
}

// TestRealReadmeMigration runs the commands of step 1 of the migration on a small repository:
// two ids change places, a dropped id gives its number to another rule, ids under other
// prefixes hold one of ours, and a binary file holds one that stays.
func TestRealReadmeMigration(t *testing.T) {
	rusttest.NeedTools(t, "git", "awk", "sed", "xargs")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	_, blocks := readmeSection(t, migration, "sh")
	if len(blocks) != 4 {
		t.Fatalf("%d sh blocks in the migration, want the short forms, the list, the replacement and the lint search", len(blocks))
	}
	tmp := t.TempDir()
	const binary = "\x00 RS-01 RSERR-01\n"
	dir := build(t, map[string]string{
		"c.bin": binary,
		"a.md":  "RS-01 RS-02\n(RS-01,RS-02) ACME-RS-01 DROPPED-RS-03\n",
		"b.rs":  "// RS-05, RSERR-01. x_RS-01 MY-RSERR-01\n",
	})
	sh := func(script string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-e")
		// On standard input: the sh of Git for Windows reads \\ in an argument as one backslash.
		cmd.Stdin = strings.NewReader(strings.ReplaceAll(script, "/tmp/", filepath.ToSlash(tmp)+"/"))
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return string(out)
	}
	sh("git init -q && git add .")
	short := []string{
		"RS-01, 20 files", // the README names it as a false hit
		"RS-01-RS-05", "RS-01/02", "RS-03 and 04", "RSDEP-03, -08, -09", "RSDESIGN-02 to -05", "RSERR-01..04", "`RS-01`, `-02`",
	}
	full := []string{"RS-01 has 12 lines", "RS-01, RS-02", "RS-01 to RS-05", "RSERR-01. 12 lines"}
	if err := os.WriteFile(filepath.Join(dir, "short.md"), []byte(strings.Join(slices.Concat(full, short), "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sh("git add short.md")
	var want strings.Builder
	for i, line := range short {
		fmt.Fprintf(&want, "short.md:%d:%s\n", len(full)+i+1, line)
	}
	if diff := cmp.Diff(want.String(), sh(blocks[0])); diff != "" {
		t.Errorf("the short forms (-want +got):\n%s", diff)
	}
	sh("git rm -q -f short.md")
	if diff := cmp.Diff("RS-01\nRS-02\nRS-05\nRSERR-01\n", sh(blocks[1])); diff != "" {
		t.Errorf("the list of own ids (-want +got):\n%s", diff)
	}
	pairs := "RS-01\tRS-02\nRS-02\tRS-01\nRS-05\tRS-03\nRSERR-01\tRSERR-07\n"
	if err := os.WriteFile(filepath.Join(dir, "map.tsv"), []byte(pairs), 0o600); err != nil {
		t.Fatal(err)
	}
	sh(blocks[2])
	for name, want := range map[string]string{
		"a.md":  "RS-02 RS-01\n(RS-02,RS-01) ACME-RS-01 DROPPED-RS-03\n",
		"b.rs":  "// RS-03, RSERR-07. x_RS-01 MY-RSERR-01\n",
		"c.bin": binary,
	} {
		got, err := fileio.Read(filepath.Join(dir, name), 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(want, string(got)); diff != "" {
			t.Errorf("%s (-want +got):\n%s", name, diff)
		}
	}
}
