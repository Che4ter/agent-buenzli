package clippycommit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// fixture is the lines of testdata/name: what Clippy 1.100.1, or the release in the name, printed
// for a workspace in /w written for these tests, with the fields that are not read left out.
func fixture(t testing.TB, name string) [][]byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
}

func decode(lines [][]byte) result {
	var d decoder
	for _, l := range lines {
		d.Line(l)
	}
	return d.result()
}

// span is one span of a message, as cargo writes it.
func span(file string, first, last, col int, expansion map[string]any) map[string]any {
	s := map[string]any{"file_name": file, "line_start": first, "line_end": last, "column_start": col, "is_primary": true}
	if expansion != nil {
		s["expansion"] = map[string]any{"span": expansion}
	}
	return s
}

// message is a compiler-message line of the library of package p; code "" is no code.
func message(t testing.TB, level, code, text string, spans ...map[string]any) []byte {
	t.Helper()
	m := map[string]any{"level": level, "message": text, "spans": spans}
	if code != "" {
		m["code"] = map[string]any{"code": code}
	}
	return jsonLine(t, map[string]any{"reason": "compiler-message", "package_id": "p",
		"target": map[string]any{"kind": []string{"lib"}, "src_path": "/w/src/lib.rs"}, "message": m})
}

func jsonLine(t testing.TB, v any) []byte {
	t.Helper()
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// one is a finding at one place.
func one(file string, first, last, col int, lint, text string) finding {
	return finding{Places: []place{{file, first, last, col}}, Lint: lint, Text: text}
}

func wantFindings(t *testing.T, got result, want []finding) {
	t.Helper()
	if diff := cmp.Diff(want, got.findings, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("findings (-want +got):\n%s", diff)
	}
}

// seenNames is the targets of which a build ended.
func seenNames(r result) []string {
	var out []string
	for k := range r.seen {
		out = append(out, strings.TrimPrefix(k.pkg, "path+file://")+" "+k.src)
	}
	slices.Sort(out)
	return out
}

const (
	unwrapOption = "used `unwrap()` on an `Option` value"
	unwrapSome   = "used `unwrap()` on `Some` value"
	unwrapNone   = "used `unwrap()` on `None` value"
)

func TestDecodeFinding(t *testing.T) {
	got := decode(fixture(t, "workspace.jsonl"))
	const used, literal = "clippy::unwrap_used", "clippy::unnecessary_literal_unwrap"
	wantFindings(t, got, []finding{
		one("a/build.rs", 1, 1, 42, literal, unwrapSome),
		one("a/build.rs", 1, 1, 42, used, unwrapOption),
		one("a/examples/ex.rs", 1, 1, 13, literal, unwrapSome),
		one("a/examples/ex.rs", 1, 1, 13, used, unwrapOption),
		one("a/src/lib.rs", 2, 2, 33, used, unwrapOption),
		{Places: []place{{"a/src/lib.rs", 4, 4, 1}, {"a/src/lib.rs", 6, 6, 1}, {"a/src/lib.rs", 7, 7, 1}, {"a/src/lib.rs", 10, 10, 1},
			{"a/src/lib.rs", 11, 11, 1}, {"a/src/lib.rs", 14, 14, 1}, {"a/src/lib.rs", 19, 19, 1}},
			Lint: "clippy::items_after_test_module", Text: "items after a test module"},
		one("a/src/lib.rs", 4, 4, 38, literal, unwrapSome),
		one("a/src/lib.rs", 4, 4, 38, used, unwrapOption),
		one("a/src/lib.rs", 15, 17, 5, used, unwrapOption),
		one("a/src/lib.rs", 20, 20, 10, literal, unwrapSome),
		one("a/src/lib.rs", 20, 20, 10, used, unwrapOption),
		one("a/src/main.rs", 3, 3, 39, literal, unwrapNone),
		one("a/src/main.rs", 3, 3, 39, used, unwrapOption),
		one("a/src/shared.rs", 1, 1, 33, used, unwrapOption),
		one("a/tests/it.rs", 1, 1, 19, literal, unwrapSome),
		one("a/tests/it.rs", 1, 1, 19, used, unwrapOption),
		one("b/src/main.rs", 1, 1, 42, literal, unwrapSome),
		one("b/src/main.rs", 1, 1, 42, used, unwrapOption),
	})
	if !got.finished || !got.success || got.cut || got.unread || len(got.broken) != 0 || len(got.denied) != 0 {
		t.Errorf("result = finished %v success %v cut %v unread %v broken %v denied %v, want a clean finished run",
			got.finished, got.success, got.cut, got.unread, got.broken, got.denied)
	}
}

// The library and its test build, and a module that the library and a binary both hold, report a
// finding once.
func TestDecodeDoubles(t *testing.T) {
	line := message(t, "warning", "clippy::unwrap_used", unwrapOption, span("src/shared.rs", 1, 1, 33, nil))
	other := message(t, "warning", "clippy::unwrap_used", unwrapOption, span("src/shared.rs", 1, 1, 50, nil))
	another := message(t, "warning", "unused", "unused", span("src/shared.rs", 1, 1, 33, nil))
	got := decode([][]byte{line, line, other, another, line})
	wantFindings(t, got, []finding{
		one("src/shared.rs", 1, 1, 33, "clippy::unwrap_used", unwrapOption),
		one("src/shared.rs", 1, 1, 33, "unused", "unused"),
		one("src/shared.rs", 1, 1, 50, "clippy::unwrap_used", unwrapOption),
	})
}

// Findings that differ only in a later place are two.
func TestDecodeSameFirstPlace(t *testing.T) {
	first := span("src/a.rs", 1, 1, 1, nil)
	got := decode([][]byte{
		message(t, "warning", "l", "a", first, span("src/a.rs", 2, 2, 1, nil)),
		message(t, "warning", "l", "a", first, span("src/a.rs", 3, 3, 1, nil)),
	})
	wantFindings(t, got, []finding{
		{Places: []place{{"src/a.rs", 1, 1, 1}, {"src/a.rs", 2, 2, 1}}, Lint: "l", Text: "a"},
		{Places: []place{{"src/a.rs", 1, 1, 1}, {"src/a.rs", 3, 3, 1}}, Lint: "l", Text: "a"},
	})
}

// The configuration file of Clippy on Windows, a server's folder, and names that stay.
func TestSlashed(t *testing.T) {
	for in, want := range map[string]string{
		"//?/C:/w/clippy.toml":         "C:/w/clippy.toml",
		"//?/UNC/server/w/clippy.toml": "/?/UNC/server/w/clippy.toml",
		"/w/./clippy.toml":             "/w/clippy.toml",
		"src/lib.rs":                   "src/lib.rs",
		"<x macros>":                   "<x macros>",
	} {
		if got := slashed(in); got != want {
			t.Errorf("slashed(%q) = %q, want %q", in, got, want)
		}
	}
}

// Only the two lints about the documentation of the crate as a whole count as their first line.
func TestDecodeCrateDocsOnly(t *testing.T) {
	got := decode([][]byte{
		message(t, "warning", "missing_docs", "missing documentation for a function", span("src/a.rs", 1, 3, 1, nil)),
		message(t, "warning", "other", "missing documentation for the crate", span("src/b.rs", 1, 3, 1, nil)),
	})
	wantFindings(t, got, []finding{
		one("src/a.rs", 1, 3, 1, "missing_docs", "missing documentation for a function"),
		one("src/b.rs", 1, 3, 1, "other", "missing documentation for the crate"),
	})
}

// stoppedFindings is what the workspace of stopped*.jsonl reports: a lint denied in dep, in solo
// and in the member outside the workspace's folder, whose paths are absolute.
var stoppedFindings = []finding{
	one("/w/out/src/lib.rs", 1, 1, 36, "unused_variables", "unused variable: `z`"),
	one("/w/out/src/lib.rs", 1, 1, 43, "unsafe_code", "usage of an `unsafe` block"),
	one("/w/out/src/lib.rs", 1, 1, 53, "clippy::not_unsafe_ptr_arg_deref", "this public function might dereference a raw pointer but is not marked `unsafe`"),
	one("dep/src/lib.rs", 1, 1, 33, "clippy::unwrap_used", unwrapOption),
	one("solo/src/lib.rs", 1, 1, 33, "clippy::unwrap_used", unwrapOption),
}

// The syntax error has no code. The older release also prints a summary of each failed target as
// an error without a code, which is not a compile error.
func TestDecodeCompileError(t *testing.T) {
	for _, name := range []string{"stopped.jsonl", "stopped_1.80.jsonl"} {
		t.Run(name, func(t *testing.T) {
			got := decode(fixture(t, name))
			wantFindings(t, got, stoppedFindings)
			want := map[string]finding{"path+file:///w/root/syn#0.1.0": one("syn/src/lib.rs", 1, 1, 13, "", "this file contains an unclosed delimiter")}
			if !cmp.Equal(got.broken, want) {
				t.Errorf("broken = %v, want %v", got.broken, want)
			}
			if !got.finished || got.success || got.unread {
				t.Errorf("finished %v success %v unread %v, want a finished, failed, read run", got.finished, got.success, got.unread)
			}
		})
	}
	t.Run("error with a code", func(t *testing.T) {
		got := decode(fixture(t, "macros.jsonl"))
		want := map[string]finding{"path+file:///w#0.1.0": {
			Places: []place{{"src/lib.rs", 13, 13, 26}, {"src/lib.rs", 22, 22, 5}}, Lint: "E0308", Text: "mismatched types"}}
		if !cmp.Equal(got.broken, want) {
			t.Errorf("broken = %v, want %v", got.broken, want)
		}
		if len(got.denied) != 0 {
			t.Errorf("denied = %v, want none", got.denied)
		}
	})
	first := one("src/a.rs", 3, 3, 1, "E0425", "not found")
	later := message(t, "error", "E0425", "not found", span("src/b.rs", 1, 1, 1, nil))
	earlier := message(t, "error", "E0425", "not found", span("src/a.rs", 3, 3, 1, nil))
	nowhere := message(t, "error", "", "linking with `cc` failed")
	for _, tc := range []struct {
		name  string
		lines [][]byte
		want  finding
	}{
		{"the first place wins", [][]byte{later, earlier}, first},
		{"in either order", [][]byte{earlier, later}, first},
		{"a place wins over none", [][]byte{nowhere, earlier, nowhere}, first},
		{"an error without a place", [][]byte{nowhere}, finding{Text: "linking with `cc` failed"}},
		{"a crash of the compiler", [][]byte{message(t, "error: internal compiler error", "", "it broke")}, finding{Text: "it broke"}},
		{"a crash that names a lint", [][]byte{message(t, "error: internal compiler error", "l", "it broke")}, finding{Lint: "l", Text: "it broke"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := decode(tc.lines)
			if want := map[string]finding{"p": tc.want}; !cmp.Equal(got.broken, want) {
				t.Errorf("broken = %v, want %v", got.broken, want)
			}
			if len(got.findings) != 0 || got.unread {
				t.Errorf("findings = %v, unread %v, want none", got.findings, got.unread)
			}
		})
	}
}

func TestDecodeDeniedLint(t *testing.T) {
	for _, name := range []string{"stopped.jsonl", "stopped_1.80.jsonl"} {
		t.Run(name, func(t *testing.T) {
			got := decode(fixture(t, name))
			want := map[string]bool{"path+file:///w/root/dep#0.1.0": true, "path+file:///w/root/solo#0.1.0": true, "path+file:///w/out#0.1.0": true}
			if !maps.Equal(got.denied, want) {
				t.Errorf("denied = %v, want %v", got.denied, want)
			}
		})
	}
}

func TestDecodeUnknownLint(t *testing.T) {
	for _, level := range []string{"warning", "note", "help", "failure-note"} {
		t.Run(level, func(t *testing.T) {
			got := decode([][]byte{message(t, level, "E0602", "unknown lint: `x`"), message(t, level, "E0602", "unknown lint: `y`", span("Cargo.toml", 1, 1, 1, nil))})
			if len(got.findings) != 0 || len(got.broken) != 0 || len(got.denied) != 0 || got.unread {
				t.Errorf("result = %+v, want nothing", got)
			}
		})
	}
	t.Run("summary of warnings", func(t *testing.T) {
		got := decode([][]byte{message(t, "warning", "", "2 warnings emitted")})
		if len(got.findings) != 0 || got.unread {
			t.Errorf("result = %+v, want nothing", got)
		}
	})
}

func TestDecodeExpansion(t *testing.T) {
	const std = "/rustc/abc/library/alloc/src/macros.rs"
	user := span("src/lib.rs", 25, 25, 18, nil)
	for _, tc := range []struct {
		name string
		span map[string]any
		want finding
	}{
		{"the standard library's macro: the call", span(std, 116, 116, 13, user), one("src/lib.rs", 25, 25, 18, "l", "m")},
		{"nested", span(std, 116, 116, 13, span(std, 7, 7, 1, user)), one("src/lib.rs", 25, 25, 18, "l", "m")},
		{"a name that is no path", span("<format macro>", 1, 1, 1, user), one("src/lib.rs", 25, 25, 18, "l", "m")},
		{"a macro of the workspace: the macro and the call", span("src/mac.rs", 6, 6, 17, user), finding{Places: []place{{"src/mac.rs", 6, 6, 17}, {"src/lib.rs", 25, 25, 18}}, Lint: "l", Text: "m"}},
		{"outside the workspace, no macro", span("/w/out/src/lib.rs", 2, 3, 4, nil), one("/w/out/src/lib.rs", 2, 3, 4, "l", "m")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantFindings(t, decode([][]byte{message(t, "warning", "l", "m", tc.span)}), []finding{tc.want})
		})
	}
	t.Run("real macros", func(t *testing.T) {
		wantFindings(t, decode(fixture(t, "macros.jsonl")), []finding{
			one("src/inc.rs", 1, 1, 20, "unused_variables", "unused variable: `q`"),
			{Places: []place{{"src/lib.rs", 6, 6, 17}, {"src/lib.rs", 18, 20, 1}}, Lint: "unused_variables", Text: "unused variable: `unused`"},
			one("src/lib.rs", 32, 32, 14, "unused_macros", "unused macro definition: `nested`"),
			one("src/lib.rs", 33, 33, 14, "unused_macros", "unused macro definition: `inner_m`"),
		})
	})
	t.Run("every primary span", func(t *testing.T) {
		label := span("src/a.rs", 1, 1, 1, nil)
		label["is_primary"] = false
		got := decode([][]byte{message(t, "warning", "l", "m", label, span("src/b.rs", 2, 2, 2, nil), span("src/c.rs", 3, 3, 3, nil))})
		wantFindings(t, got, []finding{{Places: []place{{"src/b.rs", 2, 2, 2}, {"src/c.rs", 3, 3, 3}}, Lint: "l", Text: "m"}})
	})
}

func TestDecodeCrateSpan(t *testing.T) {
	for name, tc := range map[string]struct{ file, lint string }{
		"rustc":  {"cratedocs.jsonl", "missing_docs"},
		"clippy": {"cratedocs_1.80.jsonl", "clippy::missing_docs_in_private_items"},
	} {
		t.Run(name, func(t *testing.T) {
			got := decode(fixture(t, tc.file))
			i := slices.IndexFunc(got.findings, func(f finding) bool {
				return f.Lint == tc.lint && f.Text == "missing documentation for the crate"
			})
			if i < 0 {
				t.Fatalf("findings = %v, want one of %s for the crate", got.findings, tc.lint)
			}
			if at, _ := got.findings[i].main(); at.First != 1 || at.Last != 1 {
				t.Errorf("the crate's finding is lines %d to %d, want line 1 only", at.First, at.Last)
			}
			// Another lint over the lines from the first on keeps them.
			if !slices.ContainsFunc(got.findings, func(f finding) bool {
				at, _ := f.main()
				return f.Lint == "clippy::large_enum_variant" && at.First == 1 && at.Last == 4
			}) {
				t.Errorf("findings = %v, want large_enum_variant on lines 1 to 4", got.findings)
			}
		})
	}
}

func TestDecodeBuildScriptOnly(t *testing.T) {
	artifact := jsonLine(t, map[string]any{"reason": "compiler-artifact", "package_id": "p",
		"target": map[string]any{"kind": []string{"custom-build"}, "src_path": "/w/build.rs"}})
	failed := jsonLine(t, map[string]any{"reason": "compiler-message", "package_id": "p",
		"target":  map[string]any{"kind": []string{"custom-build"}, "src_path": "/w/build.rs"},
		"message": map[string]any{"level": "error", "message": "no", "spans": []any{}}})
	got := decode([][]byte{artifact, failed})
	if len(got.seen) != 0 {
		t.Errorf("seen = %v, want none", got.seen)
	}
	if _, ok := got.broken["p"]; !ok {
		t.Errorf("broken = %v, want the package of the build script", got.broken)
	}
}

func TestDecodeSeen(t *testing.T) {
	for _, tc := range []struct {
		file string
		want []string
	}{
		{"stopped.jsonl", nil}, // only a build script was built
		{"workspace.jsonl", []string{
			"/w/a#0.1.0 /w/a/examples/ex.rs", "/w/a#0.1.0 /w/a/src/lib.rs", "/w/a#0.1.0 /w/a/src/main.rs",
			"/w/a#0.1.0 /w/a/tests/it.rs", "/w/b#0.1.0 /w/b/src/main.rs"}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			if got := seenNames(decode(fixture(t, tc.file))); !slices.Equal(got, tc.want) {
				t.Errorf("seen = %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("which build", func(t *testing.T) {
		build := func(src string, test bool) []byte {
			return jsonLine(t, map[string]any{"reason": "compiler-artifact", "package_id": "p", "profile": map[string]any{"test": test},
				"target": map[string]any{"kind": []string{"lib"}, "src_path": src}})
		}
		got := decode([][]byte{build("/w/a.rs", false), build("/w/b.rs", true), message(t, "error", "l", "m"), message(t, "error", "", "m")})
		want := map[targetKey]bool{{"p", "/w/a.rs", false}: true, {"p", "/w/b.rs", true}: true}
		if !maps.Equal(got.seen, want) {
			t.Errorf("seen = %v, want %v: an error does not say which build it is of", got.seen, want)
		}
	})
	t.Run("a warning alone is no proof", func(t *testing.T) {
		got := decode([][]byte{message(t, "warning", "l", "m", span("src/lib.rs", 1, 1, 1, nil))})
		if len(got.seen) != 0 {
			t.Errorf("seen = %v, want none", got.seen)
		}
	})
}

func TestDecodeCutOff(t *testing.T) {
	lines := fixture(t, "workspace.jsonl")
	all := decode(lines)
	got := decode(append(slices.Clone(lines[:len(lines)-2]), lines[len(lines)-2][:40], lines[len(lines)-1][:20]))
	if got.finished || got.success {
		t.Errorf("finished %v success %v, want neither", got.finished, got.success)
	}
	wantFindings(t, got, all.findings)
}

// The places of real messages: lists of imports, fields and methods, a macro of the crate, names
// that go through "..", and the crate's own documentation below a comment.
func TestDecodePlaces(t *testing.T) {
	const lib = "src/lib.rs"
	two := func(a, b place, lint, text string) finding {
		return finding{Places: []place{a, b}, Lint: lint, Text: text}
	}
	wantFindings(t, decode(fixture(t, "places.jsonl")), []finding{
		one("src/deep/inc.rs", 1, 1, 4, "dead_code", "function `from_include` is never used"),
		one("src/deep/inc.rs", 1, 1, 25, "unused_variables", "unused variable: `y`"),
		one(lib, 3, 3, 1, "missing_docs", "missing documentation for the crate"),
		{Places: []place{{lib, 7, 7, 5}, {lib, 8, 8, 5}, {lib, 9, 9, 5}}, Lint: "unused_imports",
			Text: "unused imports: `collections::HashMap`, `rc::Rc`, and `sync::Arc`"},
		one(lib, 12, 12, 8, "dead_code", "struct `Pair` is never constructed"),
		two(place{lib, 13, 13, 5}, place{lib, 15, 15, 5}, "dead_code", "fields `a` and `b` are never read"),
		two(place{lib, 19, 19, 8}, place{lib, 23, 23, 8}, "dead_code", "methods `one` and `two` are never used"),
		{Places: []place{{lib, 19, 19, 8}, {lib, 20, 20, 8}, {lib, 23, 23, 8}}, Lint: "dead_code", Text: "methods `one`, `used`, and `two` are never used"},
		two(place{lib, 28, 28, 13}, place{lib, 33, 33, 5}, "unused_variables", "unused variable: `unused`"),
		one(lib, 32, 32, 15, "dead_code", "function `pick` is never used"),
		two(place{lib, 35, 35, 9}, place{lib, 37, 37, 9}, "clippy::match_same_arms", "these match arms have identical bodies"),
		one(lib, 50, 50, 13, "unused_variables", "unused variable: `only_in_tests`"),
		one("src/shared.rs", 1, 1, 15, "dead_code", "function `s` is never used"),
		one("src/shared.rs", 1, 1, 25, "unused_variables", "unused variable: `x`"),
	})
}

// Two findings that start at one place are one only when they end there too and say the same.
func TestDecodeSameStart(t *testing.T) {
	got := decode([][]byte{
		message(t, "warning", "l", "a", span("src/a.rs", 1, 1, 1, nil)), message(t, "warning", "l", "a", span("src/a.rs", 1, 3, 1, nil)),
		message(t, "warning", "l", "b", span("src/a.rs", 1, 1, 1, nil)), message(t, "warning", "l", "a", span("src/x/../a.rs", 1, 1, 1, nil)),
	})
	wantFindings(t, got, []finding{one("src/a.rs", 1, 1, 1, "l", "a"), one("src/a.rs", 1, 3, 1, "l", "a"), one("src/a.rs", 1, 1, 1, "l", "b")})
}

// An error that only counts the others is skipped; one that says something else is not.
func TestDecodeSummary(t *testing.T) {
	place := span("src/lib.rs", 1, 1, 1, nil)
	for _, tc := range []struct {
		name string
		line []byte
		want bool // it is a compile error
	}{
		{"one", message(t, "error", "", "aborting due to 1 previous error"), false},
		{"older", message(t, "error", "", "aborting due to previous error; 2 warnings emitted"), false},
		{"several", message(t, "error", "", "aborting due to 2 previous errors"), false},
		{"with a place", message(t, "error", "", "aborting due to 1 previous error", place), true},
		{"with a code", message(t, "error", "E0080", "aborting due to 1 previous error"), true},
		{"another cause", message(t, "error", "", "aborting due to a full disk"), true},
		{"a crash", message(t, "error: internal compiler error", "", "aborting due to 1 previous error"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := decode([][]byte{tc.line}).broken["p"]; got != tc.want {
				t.Errorf("broken = %v, want %v", got, tc.want)
			}
		})
	}
}

// What is not recognised is told apart from what is skipped on purpose.
func TestDecodeUnread(t *testing.T) {
	place := span("src/lib.rs", 1, 1, 1, nil)
	noLines := map[string]any{"file_name": "src/lib.rs", "is_primary": true}
	for _, tc := range []struct {
		name string
		line []byte
		want bool
	}{
		{"not JSON", []byte("hello from a macro"), false},
		{"empty", nil, false},
		{"another reason", []byte(`{"reason":"build-script-executed"}`), false},
		{"other JSON", []byte(`{"a":[1,2]}`), false},
		{"half a message", []byte(`{"reason":"compiler-message","package_id":`), true},
		{"a field of another type", []byte(`{"reason":"compiler-message","message":{"level":"warning","spans":7}}`), true},
		{"no message", []byte(`{"reason":"compiler-message"}`), true},
		{"no level", []byte(`{"reason":"compiler-message","message":{"message":"m"}}`), true},
		{"a level of its own", message(t, "fatal", "l", "m", place), true},
		{"a lint without lines", message(t, "warning", "l", "m", noLines), true},
		{"an id of any length", bytes.Replace(message(t, "warning", "l", "m", place), []byte(`"p"`), []byte(`"`+strings.Repeat("p", 5000)+`"`), 1), true},
		{"a target of any length", []byte(`{"reason":"compiler-artifact","package_id":"p","target":{"src_path":"` + strings.Repeat("a", 5000) + `"}}`), true},
		{"a path of any length", message(t, "warning", "l", "m", span(strings.Repeat("a", 5000), 1, 1, 1, nil)), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := decode([][]byte{tc.line})
			if got.unread != tc.want || len(got.findings) != 0 || got.finished {
				t.Errorf("unread %v findings %v finished %v, want unread %v and nothing else", got.unread, got.findings, got.finished, tc.want)
			}
		})
	}
	t.Run("a lint of no place", func(t *testing.T) {
		got := decode([][]byte{message(t, "warning", "clippy::multiple_crate_versions", "m")})
		if got.unread || len(got.findings) != 0 {
			t.Errorf("result = %+v, want nothing", got)
		}
	})
	t.Run("build-finished without success", func(t *testing.T) {
		if got := decode([][]byte{[]byte(`{"reason":"build-finished"}`)}); got.finished {
			t.Error("finished, want not")
		}
	})
}

func TestDecodeText(t *testing.T) {
	long := strings.Repeat("ü", 300)
	got := decode([][]byte{
		message(t, "warning", "a\x1b[31m", "first\nsecond", span("src/a.rs", 1, 1, 1, nil)),
		message(t, "warning", "b"+long, long, span("src/b.rs", 1, 1, 1, nil)),
	})
	wantFindings(t, got, []finding{
		one("src/a.rs", 1, 1, 1, "a [31m", "first"),
		one("src/b.rs", 1, 1, 1, "b"+strings.Repeat("ü", 98)+"…", strings.Repeat("ü", 199)+"…"),
	})
}

func TestDecodeCap(t *testing.T) {
	var d decoder
	for i := range maxFindings {
		d.Line(message(t, "warning", "l", "m", span("src/lib.rs", i+1, i+1, 1, nil)))
	}
	d.Line(message(t, "warning", "l", "m", span("src/lib.rs", 1, 1, 1, nil)))
	if got := d.result(); got.cut || len(got.findings) != maxFindings {
		t.Fatalf("at the cap and a double: cut %v with %d findings", got.cut, len(got.findings))
	}
	d.Line(message(t, "warning", "l", "m", span("src/lib.rs", maxFindings+1, maxFindings+1, 1, nil)))
	if got := d.result(); !got.cut || len(got.findings) != maxFindings {
		t.Errorf("past the cap: cut %v with %d findings, want true with %d", got.cut, len(got.findings), maxFindings)
	}
}

// Each list that is full says so.
func TestDecodeCapOfEach(t *testing.T) {
	line := map[string]string{
		"seen":   `{"reason":"compiler-artifact","package_id":"%d","target":{"kind":["lib"],"src_path":"/w/src/lib.rs"}}`,
		"denied": `{"reason":"compiler-message","package_id":"%d","message":{"level":"error","message":"m","code":{"code":"l"}}}`,
		"broken": `{"reason":"compiler-message","package_id":"%d","message":{"level":"error","message":"m"}}`,
	}
	for name, form := range line {
		t.Run(name, func(t *testing.T) {
			var d decoder
			for i := range maxFindings {
				d.Line(fmt.Appendf(nil, form, i))
			}
			if got := d.result(); got.cut || got.unread {
				t.Fatalf("at the cap: cut %v, unread %v, want neither", got.cut, got.unread)
			}
			d.Line(fmt.Appendf(nil, form, maxFindings))
			if got := d.result(); !got.cut {
				t.Error("past the cap: not cut")
			}
		})
	}
	t.Run("bytes", func(t *testing.T) {
		var d decoder
		long := strings.Repeat("a", maxPath-10)
		n := 0
		for ; !d.res.cut && n < maxFindings; n++ {
			d.Line(message(t, "warning", "l", "m", span(fmt.Sprintf("%05d%s", n, long), 1, 1, 1, nil)))
		}
		if kept := len(d.result().findings); !d.res.cut || kept*len(long) > maxKept {
			t.Errorf("after %d long names: cut %v with %d kept, want at most %d bytes", n, d.res.cut, kept, maxKept)
		}
	})
	t.Run("places", func(t *testing.T) {
		var spans []map[string]any
		for i := range maxPlaces + 1 {
			spans = append(spans, span("src/lib.rs", i+1, i+1, 1, nil))
		}
		if got := decode([][]byte{message(t, "warning", "l", "m", spans[:maxPlaces]...)}); got.unread {
			t.Error("at the cap: unread")
		}
		got := decode([][]byte{message(t, "warning", "l", "m", spans...)})
		if !got.unread || len(got.findings) != 1 || len(got.findings[0].Places) != maxPlaces {
			t.Errorf("past the cap: unread %v, %d findings, want it unread and the finding kept", got.unread, len(got.findings))
		}
	})
}

func FuzzDecoder(f *testing.F) {
	for _, name := range []string{"workspace.jsonl", "macros.jsonl", "stopped_1.80.jsonl", "cratedocs.jsonl"} {
		for _, l := range fixture(f, name) {
			f.Add(l)
		}
	}
	f.Add([]byte(`{"reason":"compiler-message","message":{"level":"error","spans":[{"is_primary":true,"expansion":{}}]}}`))
	f.Fuzz(func(t *testing.T, line []byte) {
		var d decoder
		d.Line(line)
		d.Line(line)
		got := d.result()
		if len(got.findings) > 1 {
			t.Errorf("one line twice gave %d findings", len(got.findings))
		}
		for _, x := range got.findings {
			if len(x.Places) == 0 || x.Lint == "" {
				t.Errorf("finding = %+v", x)
			}
			for _, at := range x.Places {
				if at.First < 1 || at.Last < at.First || at.File == "" {
					t.Errorf("place = %+v", at)
				}
			}
			if strings.ContainsAny(x.Lint+x.Text, "\n\r\x1b") {
				t.Errorf("finding = %q %q, want one line each", x.Lint, x.Text)
			}
		}
	})
}
