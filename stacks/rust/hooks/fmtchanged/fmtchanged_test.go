package fmtchanged

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/changes"
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

// The texts are what rustfmt 1.11.0 and 1.4.38, cargo 1.100.1 and rustup 1.29.4 printed, with the
// folders written as /w.
const (
	syntaxError  = "error: expected expression, found `;`\n --> <stdin>:2:13\n  |\n2 |     let x = ;\n  |             ^ expected expression\n\n"
	brokenToml   = "Could not parse TOML: TOML parse error at line 1, column 14\n  |\n1 | tab_spaces = \n  |              ^\nstring values must be quoted, expected literal string\n\n"
	noRustfmt    = "error: 'rustfmt' is not installed for the toolchain '1.100.1-x86_64-unknown-linux-gnu'.\nhelp: run `rustup component add rustfmt` to install it\n"
	noToolchain  = "error: toolchain '1.70.0-x86_64-unknown-linux-gnu' is not installed\nhelp: run `rustup toolchain install` to install it\n"
	warnings     = "Warning: Unknown configuration option `foo_bar`\nWarning: can't set `imports_granularity = Crate`, unstable features are only available in nightly channel.\n"
	overflowed   = "\nthread 'main' (1826876) has overflowed its stack\nfatal runtime error: stack overflow, aborting\n"
	unterminated = "error[E0765]: unterminated double quote string\n --> <stdin>:2:13\n  |\n2 |       let x = \"abc;\n  |  _____________^\n3 | | }\n  | |__^\n\n"
	// rustfmt 1.4.38 of Rust 1.60
	noCheckOnStdin = "The `--check` option is not supported with standard input.\n"
	notAMember     = "error: current package believes it's in a workspace when it's not:\ncurrent:   /w/ws/stray/Cargo.toml\nworkspace: /w/ws/Cargo.toml\n"
)

const manifest = "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"

// source is a file of ten lines; line 3 is the one the tests call changed.
const source = "fn a() {\n    let b = 1;\n    let c=2;\n    let d = 3;\n    let e = 4;\n    let f = 5;\n    let g = 6;\n    let h=7;\n    let i = 8;\n}\n"

// hunkAt is a rustfmt output that changes the one line n.
func hunkAt(n int) string {
	return fmt.Sprintf("Diff in <stdin>:%d:\n-x\n+y\n", n)
}

// tree writes files into a new folder and returns it with its links resolved.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// edit is a post_edit of the files below root, each with changed as the text the edit wrote.
func edit(root, changed string, files ...string) model.Event {
	ev := model.Event{Kind: model.PostEdit, Cwd: root, Root: root, SessionID: "s1"}
	for _, f := range files {
		ev.Edits = append(ev.Edits, model.EditedFile{Path: filepath.Join(root, filepath.FromSlash(f)), NewTexts: []string{changed}})
	}
	return ev
}

// fake is the run function of a test: it records the calls and answers them.
type fake struct {
	calls  []cargoproj.Call
	answer func(c cargoproj.Call) (cargoproj.Output, error)
}

func (f *fake) run(_ context.Context, c cargoproj.Call) (cargoproj.Output, error) {
	f.calls = append(f.calls, c)
	if f.answer == nil {
		return cargoproj.Output{}, nil
	}
	return f.answer(c)
}

func (f *fake) names() []string {
	var out []string
	for _, c := range f.calls {
		out = append(out, c.Name)
	}
	return out
}

func answering(code int, stdout, stderr string) *fake {
	return &fake{answer: func(cargoproj.Call) (cargoproj.Output, error) {
		return cargoproj.Output{Code: code, Stdout: []byte(stdout), Stderr: []byte(stderr)}, nil
	}}
}

func handle(t *testing.T, f *fake, ev model.Event, env model.HookEnv) []string {
	t.Helper()
	d, err := hook{Seams: cargoproj.Seams{Run: f.run}}.handle(t.Context(), ev, env)
	if err != nil || len(d.Block) != 0 {
		t.Fatalf("handle = %+v, %v; want no error and no block", d, err)
	}
	return d.Context
}

func logLines(t *testing.T) func() []map[string]any {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rust.log")
	t.Setenv(cargoproj.LogVariable, path)
	return func() []map[string]any {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		var out []map[string]any
		for line := range strings.Lines(string(data)) {
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("log line %q: %v", line, err)
			}
			out = append(out, rec)
		}
		return out
	}
}

func hasRecord(recs []map[string]any, key, value string) bool {
	return slices.ContainsFunc(recs, func(r map[string]any) bool { return r[key] == value })
}

func TestFmtEdition(t *testing.T) {
	const member = "[package]\nname = \"%s\"\nedition.workspace = true\n"
	tests := []struct {
		name, manifest, want string
	}{
		{"from the manifest", manifest, "2021"},
		{"absent", "[package]\nname = \"app\"\n", "2015"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := tree(t, map[string]string{"Cargo.toml": tc.manifest, "src/lib.rs": source})
			f := &fake{}
			handle(t, f, edit(root, "let c=2;", "src/lib.rs"), model.HookEnv{})
			if len(f.calls) != 1 {
				t.Fatalf("calls = %v, want one rustfmt", f.names())
			}
			want := []string{"--check", "--color", "never", "--edition", tc.want, "--config", "print_misformatted_file_names=false"}
			if diff := cmp.Diff(want, f.calls[0].Args); diff != "" {
				t.Errorf("rustfmt args (-want +got):\n%s", diff)
			}
		})
	}
	t.Run("inherited", func(t *testing.T) {
		root := tree(t, map[string]string{
			"Cargo.toml":   "[workspace]\nmembers = [\"a\", \"b\"]\n[workspace.package]\nedition = \"2024\"\n",
			"a/Cargo.toml": fmt.Sprintf(member, "a"), "a/src/lib.rs": source,
			"b/Cargo.toml": fmt.Sprintf(member, "b"), "b/src/lib.rs": source,
		})
		doc, err := json.Marshal(map[string]any{"workspace_root": root, "packages": []map[string]any{
			{"name": "a", "edition": "2024", "manifest_path": filepath.Join(root, "a", "Cargo.toml")},
			{"name": "b", "edition": "2018", "manifest_path": filepath.Join(root, "b", "Cargo.toml")},
		}})
		if err != nil {
			t.Fatal(err)
		}
		f := &fake{answer: func(c cargoproj.Call) (cargoproj.Output, error) {
			if c.Name == "cargo" {
				return cargoproj.Output{Stdout: doc}, nil
			}
			return cargoproj.Output{}, nil
		}}
		handle(t, f, edit(root, "let c=2;", "a/src/lib.rs", "b/src/lib.rs"), model.HookEnv{})
		if diff := cmp.Diff([]string{"cargo", "rustfmt", "rustfmt"}, f.names()); diff != "" {
			t.Fatalf("calls (-want +got):\n%s", diff)
		}
		for i, want := range []string{"2024", "2018"} {
			if got := f.calls[i+1].Args[4]; got != want {
				t.Errorf("edition of call %d = %q, want %q", i+1, got, want)
			}
		}
	})
}

func TestFmtStdinIsTheFile(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/deep/x.rs": source})
	f := &fake{}
	handle(t, f, edit(root, "let c=2;", "src/deep/x.rs"), model.HookEnv{})
	if len(f.calls) != 1 {
		t.Fatalf("calls = %v, want one", f.names())
	}
	c := f.calls[0]
	if c.Name != "rustfmt" || c.Dir != filepath.Join(root, "src", "deep") || string(c.Stdin) != source || c.MaxOut != maxOutput {
		t.Errorf("call = %s in %s, stdin %q, cap %d; want rustfmt in the file's folder with the file on stdin", c.Name, c.Dir, c.Stdin, c.MaxOut)
	}
	if slices.ContainsFunc(c.Args, func(a string) bool { return strings.Contains(a, "x.rs") }) {
		t.Errorf("args %v name the file", c.Args)
	}
}

func TestFmtOldHunkSilent(t *testing.T) {
	logs := logLines(t)
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/lib.rs": source})
	got := handle(t, answering(0, hunkAt(8), ""), edit(root, "let c=2;", "src/lib.rs"), model.HookEnv{DataDir: t.TempDir()})
	if len(got) != 0 {
		t.Errorf("handle = %q, want silence for a hunk on an unchanged line", got)
	}
	if recs := logs(); !hasRecord(recs, "outcome", "checked") {
		t.Errorf("log = %v, want a checked record", recs)
	}
}

func TestFmtHunkOnChangedLine(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/lib.rs": source})
	env := model.HookEnv{DataDir: t.TempDir()}
	// lines 2-3 change under one header, 8 is another hunk on an unchanged line
	out := "Diff in <stdin>:1:\n fn a() {\n-    let b = 1;\n-    let c=2;\n+x\n     let d = 3;\nDiff in <stdin>:8:\n-    let h=7;\n+y\n"
	f := answering(0, out, "")
	ev := edit(root, "let c=2;", "src/lib.rs")
	want := []string{header + "\n- src/lib.rs: lines 2-3 are not formatted as rustfmt formats them" + footer}
	if diff := cmp.Diff(want, handle(t, f, ev, env)); diff != "" {
		t.Errorf("first run (-want +got):\n%s", diff)
	}
	if got := handle(t, f, ev, env); len(got) != 0 {
		t.Errorf("second run = %q, want silence", got)
	}
	ev.AgentID = "agent-1"
	if diff := cmp.Diff(want, handle(t, f, ev, env)); diff != "" {
		t.Errorf("other agent (-want +got):\n%s", diff)
	}
}

func TestFmtLinesText(t *testing.T) {
	tests := []struct {
		name, changed, out, want string
	}{
		{"one line", "let c=2;", hunkAt(3), "line 3 is not formatted as rustfmt formats it"},
		{"two groups", "let c=2;\n    let d = 3;\n    let e = 4;\n    let f = 5;\n    let g = 6;\n    let h=7;", "Diff in <stdin>:2:\n a\n-b\n-c\n+d\n e\n f\n g\n-h\n+i\n",
			"lines 3-4, 8 are not formatted as rustfmt formats them"},
		{"added at the end of the file", "}\n", "Diff in <stdin>:10:\n }\n+\n", "line 10 is not formatted as rustfmt formats it"},
		{"more ranges than are listed", source, "Diff in <stdin>:1:\n" + strings.Repeat("-x\n a\n", 12), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			text := source
			if tc.want == "" {
				text = strings.Repeat("x\n", 30)
				tc.changed = text
				tc.want = "lines 1, 3, 5, 7, 9, 11, 13, 15, 17, 19, and more are not formatted as rustfmt formats them"
			}
			root := tree(t, map[string]string{"Cargo.toml": manifest, "src/lib.rs": text})
			got := handle(t, answering(0, tc.out, ""), edit(root, tc.changed, "src/lib.rs"), model.HookEnv{})
			if diff := cmp.Diff([]string{header + "\n- src/lib.rs: " + tc.want + footer}, got); diff != "" {
				t.Errorf("context (-want +got):\n%s", diff)
			}
		})
	}
}

// TestFmtPostShell: a shell call's files carry no new text: the changed lines come from git.
func TestFmtPostShell(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/lib.rs": source})
	rusttest.Git(t, root, "init", "-q")
	rusttest.Git(t, root, "add", ".")
	rusttest.Git(t, root, "commit", "-qm", "c")
	if err := os.WriteFile(filepath.Join(root, "src", "lib.rs"), []byte(strings.Replace(source, "h=7", "h=70", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	ev := model.Event{Kind: model.PostShell, Cwd: root, Root: root, Edits: []model.EditedFile{{Path: filepath.Join(root, "src", "lib.rs"), ByDiff: true}}}
	got := handle(t, answering(0, hunkAt(3)+hunkAt(8), ""), ev, model.HookEnv{})
	if diff := cmp.Diff([]string{header + "\n- src/lib.rs: line 8 is not formatted as rustfmt formats it" + footer}, got); diff != "" {
		t.Errorf("context (-want +got):\n%s", diff)
	}
}

func TestFmtOtherEvents(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/lib.rs": source})
	f := &fake{}
	ev := edit(root, "let c=2;", "src/lib.rs")
	ev.Kind = model.PreShell
	if got := handle(t, f, ev, model.HookEnv{}); len(got) != 0 || len(f.calls) != 0 {
		t.Errorf("handle(pre_shell) = %q, calls %v; want nothing", got, f.names())
	}
}

func TestFmtSyntaxErrorOncePerFile(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source, "src/b.rs": source})
	env := model.HookEnv{DataDir: t.TempDir()}
	f := answering(1, "", warnings+syntaxError)
	text := func(file string) []string {
		return []string{"Rust check skipped in the project root: rustfmt cannot parse " + file + " as edition 2021. Fix the syntax error, or edition in Cargo.toml, then the checks resume."}
	}
	steps := []struct {
		file string
		want []string
	}{{"src/a.rs", text("src/a.rs")}, {"src/a.rs", nil}, {"src/b.rs", text("src/b.rs")}}
	for _, s := range steps {
		if diff := cmp.Diff(s.want, handle(t, f, edit(root, "let c=2;", s.file), env)); diff != "" {
			t.Errorf("edit of %s (-want +got):\n%s", s.file, diff)
		}
	}
}

func TestFmtBrokenConfig(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source, "src/b.rs": source})
	env := model.HookEnv{DataDir: t.TempDir()}
	f := answering(1, "", brokenToml)
	want := []string{"Rust check skipped in the project root: rustfmt: Could not parse TOML: TOML parse error at line 1, column 14. Run the command there to see the whole error, then the checks resume."}
	got := handle(t, f, edit(root, "let c=2;", "src/a.rs", "src/b.rs"), env)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("two files (-want +got):\n%s", diff)
	}
}

func TestFmtNotCheckedOnce(t *testing.T) {
	skip := func(why, fix string) string {
		return "Rust check skipped in the project root: " + why + ". " + fix + ", then the checks resume."
	}
	const see = "Run the command there to see the whole error"
	failing := func(err error) *fake {
		return &fake{answer: func(cargoproj.Call) (cargoproj.Output, error) { return cargoproj.Output{Code: -1}, err }}
	}
	inherited := "[package]\nname = \"app\"\nedition.workspace = true\n"
	tests := []struct {
		name, manifest string
		f              *fake
		want           string
	}{
		{"no rustfmt", manifest, failing(&exec.Error{Name: "rustfmt", Err: exec.ErrNotFound}),
			skip("rustfmt is not installed", "Run rustup component add rustfmt, or install the system's rustfmt package (a custom toolchain needs its own)")},
		{"no component", manifest, answering(1, "", noRustfmt),
			skip("rustfmt is not installed", "Run rustup component add rustfmt, or install the system's rustfmt package (a custom toolchain needs its own)")},
		{"toolchain missing", manifest, answering(1, "", noToolchain),
			skip("the toolchain rust-toolchain.toml names is not installed (the hooks never download)", "Run rustup toolchain install")},
		{"manifest without an edition to read", "[package]\nedition = 2021\n", &fake{},
			skip("the edition could not be read from Cargo.toml", "Fix that file or set edition in it")},
		{"inherited, no cargo", inherited, failing(&exec.Error{Name: "cargo", Err: exec.ErrNotFound}),
			skip("cargo is not on PATH", "Put cargo on PATH")},
		{"inherited, metadata fails", inherited, answering(101, "", notAMember),
			skip("Cargo.toml is below a workspace that does not list it", "Add its folder to members or exclude of that workspace")},
		{"inherited, package not in the metadata", inherited, answering(0, `{"workspace_root":"","packages":[]}`, ""),
			skip("the edition could not be read from Cargo.toml", "Fix that file or set edition in it")},
		{"inherited, package without an edition in the metadata", inherited, &fake{answer: func(c cargoproj.Call) (cargoproj.Output, error) {
			doc := fmt.Sprintf(`{"workspace_root":"","packages":[{"name":"app","manifest_path":%q}]}`, filepath.Join(c.Dir, "Cargo.toml"))
			return cargoproj.Output{Stdout: []byte(doc)}, nil
		}}, skip("the edition could not be read from Cargo.toml", "Fix that file or set edition in it")},
		{"inherited, metadata does not parse", inherited, answering(0, "{", ""),
			skip("parse cargo metadata: unexpected end of JSON input", see)},
		{"killed by a signal", manifest, answering(-1, "", ""),
			skip("rustfmt: it failed without an error line", see)},
		{"a code rustfmt does not document", manifest, answering(2, "", warnings+overflowed),
			skip("rustfmt: thread 'main' (1826876) has overflowed its stack", see)},
		{"a code rustfmt does not document, with a hunk", manifest, answering(134, hunkAt(3), overflowed),
			skip("rustfmt: thread 'main' (1826876) has overflowed its stack", see)},
		{"an unterminated string", manifest, answering(101, "", unterminated),
			skip("rustfmt cannot parse src/a.rs as edition 2021", "Fix the syntax error, or edition in Cargo.toml")},
		{"stderr that names the input elsewhere", manifest, answering(1, "", "error: cannot read <stdin>\n"),
			skip("rustfmt: error: cannot read <stdin>", see)},
		{"a rustfmt that cannot check standard input", manifest, answering(1, "", noCheckOnStdin),
			skip("rustfmt: The `--check` option is not supported with standard input", see)},
		{"inherited, an unknown failure of cargo", inherited, answering(101, "", "error: boom\n"),
			skip("error: boom", see)},
		{"run fails", manifest, failing(errors.New("fork: resource temporarily unavailable")),
			skip("rustfmt: fork: resource temporarily unavailable", see)},
		{"output of an unknown form", manifest, answering(0, "Changes in <stdin> line 3\n-x\n+y\n", ""),
			skip("rustfmt's output has an unknown form", see)},
		{"output cut without a hunk on a changed line", manifest, &fake{answer: func(c cargoproj.Call) (cargoproj.Output, error) {
			return cargoproj.Output{Stdout: []byte(strings.Repeat("x", int(c.MaxOut))), StdoutTruncated: true}, nil
		}}, skip("rustfmt printed more than 1 MiB for src/a.rs", see)},
		{"output cut with a hunk on an unchanged line only", manifest, &fake{answer: func(c cargoproj.Call) (cargoproj.Output, error) {
			out := hunkAt(8) + strings.Repeat(" ", int(c.MaxOut))
			return cargoproj.Output{Stdout: []byte(out[:c.MaxOut]), StdoutTruncated: true}, nil
		}}, skip("rustfmt printed more than 1 MiB for src/a.rs", see)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := logLines(t)
			root := tree(t, map[string]string{"Cargo.toml": tc.manifest, "src/a.rs": source, "src/b.rs": source})
			env := model.HookEnv{DataDir: t.TempDir()}
			ev := edit(root, "let c=2;", "src/a.rs")
			if diff := cmp.Diff([]string{tc.want}, handle(t, tc.f, ev, env)); diff != "" {
				t.Errorf("first run (-want +got):\n%s", diff)
			}
			if got := handle(t, tc.f, ev, env); len(got) != 0 {
				t.Errorf("second run = %q, want silence", got)
			}
			ev.AgentID = "agent-1"
			if got := handle(t, tc.f, ev, env); len(got) != 1 {
				t.Errorf("other agent = %q, want the notice", got)
			}
			if recs := logs(); !hasRecord(recs, "outcome", "not_checked") || hasRecord(recs, "outcome", "checked") {
				t.Errorf("log = %v, want not_checked and never checked", recs)
			}
		})
	}
}

// TestFmtCutOutput: a hunk in what was read is reported; only the stream that was cut counts.
func TestFmtCutOutput(t *testing.T) {
	logs := logLines(t)
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source})
	cut := func(stdout string) *fake {
		return &fake{answer: func(cargoproj.Call) (cargoproj.Output, error) {
			return cargoproj.Output{Stdout: []byte(stdout), StdoutTruncated: true}, nil
		}}
	}
	if got := handle(t, cut(""), edit(root, "let c=2;", "src/a.rs"), model.HookEnv{}); len(got) != 0 {
		t.Errorf("cut stderr only = %q, want silence", got)
	}
	if recs := logs(); !hasRecord(recs, "outcome", "checked") {
		t.Errorf("log = %v, want checked", recs)
	}
	full := hunkAt(3) + strings.Repeat(" ", maxOutput)
	got := handle(t, cut(full[:maxOutput]), edit(root, "let c=2;", "src/a.rs"), model.HookEnv{})
	if len(got) != 1 || !strings.Contains(got[0], "line 3 is not formatted") {
		t.Errorf("cut stdout with a hunk = %q, want the finding", got)
	}
}

func TestFmtNotAProjectFile(t *testing.T) {
	root := tree(t, map[string]string{
		"plain/a.rs":             source,
		"app/Cargo.toml":         manifest,
		"app/target/debug/x.rs":  source,
		"app/notes.txt":          source,
		"ws/Cargo.toml":          "[workspace]\n",
		"ws/a.rs":                source,
		"elsewhere/Cargo.toml":   manifest,
		"elsewhere/src/a.rs":     source,
		"app/src/target/mod.rs":  source,
		"app/src/latin1/text.rs": "// \xff\n",
	})
	app := filepath.Join(root, "app")
	tests := []struct {
		name, root, file, reason string
	}{
		{"no package", root, "plain/a.rs", "no_package"},
		{"build folder", root, "app/target/debug/x.rs", "build_folder"},
		{"virtual manifest", root, "ws/a.rs", "no_package"},
		{"outside the project root", app, "elsewhere/src/a.rs", "outside"},
		{"outside the working folder", "", "elsewhere/src/a.rs", "outside"},
		{"not there", root, "app/src/gone.rs", "missing"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := logLines(t)
			f := &fake{}
			ev := edit(root, "\n", tc.file)
			ev.Root, ev.Cwd = tc.root, app
			if tc.root == root {
				ev.Cwd = root
			}
			if got := handle(t, f, ev, model.HookEnv{DataDir: t.TempDir()}); len(got) != 0 || len(f.calls) != 0 {
				t.Errorf("handle = %q, calls %v; want nothing", got, f.names())
			}
			if recs := logs(); !hasRecord(recs, "reason", tc.reason) {
				t.Errorf("log = %v, want reason %q", recs, tc.reason)
			}
		})
	}
	t.Run("not a Rust file", func(t *testing.T) {
		logs := logLines(t)
		f := &fake{}
		handle(t, f, edit(root, "let c=2;", "app/notes.txt"), model.HookEnv{})
		if recs := logs(); len(recs) != 0 || len(f.calls) != 0 {
			t.Errorf("log = %v, calls %v; want neither", recs, f.names())
		}
	})
	t.Run("a source folder named target", func(t *testing.T) {
		f := &fake{}
		handle(t, f, edit(root, "let c=2;", "app/src/target/mod.rs"), model.HookEnv{})
		if len(f.calls) != 1 {
			t.Errorf("calls = %v, want rustfmt", f.names())
		}
	})
}

// Crates that `cargo vendor` copied are not the project's: rustfmt does not run on them, and one
// log line counts them.
func TestFmtVendored(t *testing.T) {
	root := tree(t, map[string]string{
		"Cargo.toml": manifest, "src/lib.rs": source,
		"third_party/a/Cargo.toml": manifest, "third_party/a/.cargo-checksum.json": "{}", "third_party/a/src/lib.rs": source,
		"third_party/b/Cargo.toml": manifest, "third_party/b/.cargo-checksum.json": "{}", "third_party/b/src/lib.rs": source,
	})
	logs := logLines(t)
	f := &fake{}
	var lookups []string
	h := hook{
		Seams: cargoproj.Seams{Run: f.run},
		changed: func(_ context.Context, _ string, e model.EditedFile, _ time.Duration) (map[int]bool, bool, error) {
			lookups = append(lookups, e.Path)
			return map[int]bool{3: true}, false, nil
		},
	}
	ev := edit(root, "let c=2;", "third_party/a/src/lib.rs", "src/lib.rs", "third_party/b/src/lib.rs")
	if _, err := h.handle(t.Context(), ev, model.HookEnv{DataDir: t.TempDir()}); err != nil {
		t.Fatalf("handle = %v", err)
	}
	if diff := cmp.Diff([]string{filepath.Join(root, "src", "lib.rs")}, lookups); diff != "" || len(f.calls) != 1 {
		t.Errorf("calls = %v, looked up (-want +got):\n%s", f.names(), diff)
	}
	var counted []any
	for _, r := range logs() {
		if r["reason"] == "vendored" {
			counted = append(counted, r["files"])
		}
	}
	if diff := cmp.Diff([]any{2.0}, counted); diff != "" {
		t.Errorf("vendored files in the log (-want +got):\n%s", diff)
	}
	rep := explain.New()
	handle(t, f, ev, model.HookEnv{DataDir: t.TempDir(), Explain: rep})
	if got := rep.String(); !strings.Contains(got, filepath.Join("third_party", "a", "src", "lib.rs")+": skipped, vendored") {
		t.Errorf("explain = %s\nwant the vendored file skipped", got)
	}
}

// A public fork keeps the checksum file at its Git root: its own files are checked.
func TestFmtVendoredGitRoot(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, ".cargo-checksum.json": "{}", "src/lib.rs": source})
	f := &fake{}
	handle(t, f, edit(root, "let c=2;", "src/lib.rs"), model.HookEnv{DataDir: t.TempDir()})
	if len(f.calls) != 1 {
		t.Errorf("calls = %v, want one for the file of the crate at the Git root", f.names())
	}
	rep := explain.New()
	handle(t, f, edit(root, "let c=2;", "src/lib.rs"), model.HookEnv{DataDir: t.TempDir(), Explain: rep})
	if got := rep.String(); strings.Contains(got, "vendored") {
		t.Errorf("explain = %s\nwant the file not skipped as vendored", got)
	}
}

func TestFmtFailsOpen(t *testing.T) {
	logs := logLines(t)
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": "// \xff\n"})
	f := &fake{}
	if got := handle(t, f, edit(root, "x", "src/a.rs"), model.HookEnv{DataDir: t.TempDir()}); len(got) != 0 || len(f.calls) != 0 {
		t.Errorf("handle = %q, calls %v; want nothing", got, f.names())
	}
	if recs := logs(); !hasRecord(recs, "step", "changed lines") {
		t.Errorf("log = %v, want the failed lookup", recs)
	}
}

func TestFmtNoChangedLine(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source})
	f := &fake{}
	ev := edit(root, "", "src/a.rs")
	if handle(t, f, ev, model.HookEnv{}); len(f.calls) != 0 {
		t.Errorf("calls = %v, want none for a file without a changed line", f.names())
	}
}

// TestFmtSameFileTwice: two edits of one file are one check over the lines of both.
func TestFmtSameFileTwice(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source})
	ev := edit(root, "let c=2;", "src/a.rs")
	ev.Edits = append(ev.Edits, edit(root, "let h=7;", "src/a.rs").Edits...)
	f := answering(0, hunkAt(3)+hunkAt(8), "")
	got := handle(t, f, ev, model.HookEnv{})
	if len(f.calls) != 1 || len(got) != 1 || !strings.Contains(got[0], "lines 3, 8 are") {
		t.Errorf("handle = %q, calls %v; want one check of lines 3 and 8", got, f.names())
	}
}

func TestFmtBudget(t *testing.T) {
	logs := logLines(t)
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source, "src/b.rs": source, "src/c.rs": source})
	calls := 0
	h := hook{
		Seams: cargoproj.Seams{Run: func(ctx context.Context, _ cargoproj.Call) (cargoproj.Output, error) {
			calls++
			if calls == 1 {
				return cargoproj.Output{Stdout: []byte(hunkAt(3))}, nil
			}
			<-ctx.Done()
			return cargoproj.Output{Code: -1}, ctx.Err()
		},
			// the run started all but 200 ms of its 10 s ago
			Clock: func() time.Time { return time.Now().Add(-10*time.Second + 200*time.Millisecond) },
		},
	}
	env := model.HookEnv{DataDir: t.TempDir()}
	ev := edit(root, "let c=2;", "src/a.rs", "src/b.rs", "src/c.rs")
	d, err := h.handle(t.Context(), ev, env)
	want := []string{"Not checked (time): 2 changed Rust files in the project root.\n" +
		header + "\n- src/a.rs: line 3 is not formatted as rustfmt formats it" + footer}
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, d.Context); diff != "" {
		t.Errorf("context (-want +got):\n%s", diff)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want none after the deadline", calls)
	}
	if recs := logs(); !hasRecord(recs, "outcome", "timeout") {
		t.Errorf("log = %v, want a timeout record", recs)
	}
}

func TestFmtBudgetOption(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source})
	h := hook{Seams: cargoproj.Seams{Run: func(ctx context.Context, _ cargoproj.Call) (cargoproj.Output, error) {
		<-ctx.Done()
		return cargoproj.Output{Code: -1}, ctx.Err()
	}}}
	env := model.HookEnv{DataDir: t.TempDir(), Options: model.NewOptions(map[string]any{"budget_ms": json.Number("50")})}
	for range 2 { // told at every run
		start := time.Now()
		d, err := h.handle(t.Context(), edit(root, "let c=2;", "src/a.rs"), env)
		if want := []string{"Not checked (time): 1 changed Rust file in the project root."}; err != nil || !cmp.Equal(d.Context, want) {
			t.Errorf("handle = %q, %v, want %q", d.Context, err, want)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("handle took %v, want it stopped near 50 ms", took)
		}
	}
}

// TestFmtMetadataTimeout: a cargo metadata that runs out of time is not asked again in the run.
func TestFmtMetadataTimeout(t *testing.T) {
	const inherited = "[package]\nname = \"app\"\nedition.workspace = true\n"
	root := tree(t, map[string]string{"Cargo.toml": inherited, "src/a.rs": source, "src/b.rs": source})
	f := &fake{answer: func(cargoproj.Call) (cargoproj.Output, error) {
		return cargoproj.Output{Code: -1}, context.DeadlineExceeded
	}}
	got := handle(t, f, edit(root, "let c=2;", "src/a.rs", "src/b.rs"), model.HookEnv{DataDir: t.TempDir()})
	want := []string{"Not checked (time): 2 changed Rust files in the project root."}
	if diff := cmp.Diff(want, got); diff != "" || len(f.calls) != 1 {
		t.Errorf("calls %v; context (-want +got):\n%s", f.names(), diff)
	}
}

func TestFmtWhereAndPaths(t *testing.T) {
	root := tree(t, map[string]string{"crates/app/Cargo.toml": manifest, "crates/app/src/a.rs": source})
	ev := edit(root, "let c=2;", "crates/app/src/a.rs")
	f := answering(1, "", noToolchain)
	got := handle(t, f, ev, model.HookEnv{})
	if len(got) != 1 || !strings.HasPrefix(got[0], "Rust check skipped in crates/app: ") {
		t.Errorf("notice = %q, want it to name crates/app", got)
	}
	ev.Cwd = filepath.Join(root, "crates", "app")
	got = handle(t, answering(0, hunkAt(3), ""), ev, model.HookEnv{})
	if len(got) != 1 || !strings.Contains(got[0], "\n- src/a.rs: line 3") {
		t.Errorf("finding = %q, want the path seen from the working folder", got)
	}
}

func TestFmtCutFindingsComeLater(t *testing.T) {
	files := map[string]string{"Cargo.toml": manifest}
	var names []string
	for i := range maxFiles + 2 {
		name := fmt.Sprintf("src/f%02d.rs", i)
		files[name] = source
		names = append(names, name)
	}
	root := tree(t, files)
	env := model.HookEnv{DataDir: t.TempDir()}
	ev := edit(root, "let c=2;", names...)
	f := answering(0, hunkAt(3), "")
	first := handle(t, f, ev, env)
	if len(first) != 1 || strings.Count(first[0], "\n- ") != maxFiles || !strings.Contains(first[0], "\n… and 2 more\n") {
		t.Fatalf("first run = %q, want %d files and 2 more", first, maxFiles)
	}
	second := handle(t, f, ev, env)
	if len(second) != 1 || strings.Count(second[0], "\n- ") != 2 || !strings.Contains(second[0], "f12.rs") || !strings.Contains(second[0], "f13.rs") {
		t.Errorf("second run = %q, want the 2 cut before", second)
	}
}

// TestFmtBudgetOfTheHarness: only what fits in the room is recorded.
func TestFmtBudgetOfTheHarness(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source, "src/b.rs": source, "src/c.rs": source})
	ev := edit(root, "let c=2;", "src/a.rs", "src/b.rs", "src/c.rs")
	b := model.Budget{Unit: model.Bytes, Max: 10000}
	line := "\n- src/a.rs: line 3 is not formatted as rustfmt formats it"
	one := b.Len(header) + b.Len(line) + b.Len("\n… and NN more") + b.Len(footer)
	for _, tc := range []struct {
		name  string
		room  int
		shown int
	}{{"one line and the count", one, 1}, {"two lines without the count", one + b.Len(line) - b.Len("\n… and NN more"), 1}, {"no line", b.Len(header), 0}} {
		t.Run(tc.name, func(t *testing.T) {
			env := model.HookEnv{DataDir: t.TempDir(), Budget: b, Room: tc.room}
			f := answering(0, hunkAt(3), "")
			got := handle(t, f, ev, env)
			if tc.shown == 0 {
				if len(got) != 0 {
					t.Errorf("handle = %q, want nothing", got)
				}
			} else if want := header + line + "\n… and 2 more" + footer; len(got) != 1 || got[0] != want || b.Len(got[0]) > tc.room {
				t.Errorf("handle = %q, want %q", got, want)
			}
			env.Room = 10000
			if rest := handle(t, f, ev, env); len(rest) != 1 || strings.Count(rest[0], "\n- ") != 3-tc.shown {
				t.Errorf("with room = %q, want the %d not shown", rest, 3-tc.shown)
			}
		})
	}
}

// TestFmtCutNoticeComesLater: of two notices with room for one, the other is not recorded.
func TestFmtCutNoticeComesLater(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source, "src/b.rs": source})
	b := model.Budget{Unit: model.Bytes, Max: 10000}
	env := model.HookEnv{DataDir: t.TempDir(), Budget: b, Room: 200}
	f := answering(1, "", syntaxError)
	ev := edit(root, "let c=2;", "src/a.rs", "src/b.rs")
	for _, file := range []string{"src/a.rs", "src/b.rs"} {
		got := handle(t, f, ev, env)
		if len(got) != 1 || !strings.Contains(got[0], "cannot parse "+file) || strings.Count(got[0], "Rust check skipped") != 1 {
			t.Errorf("handle with room for one notice = %q, want the one for %s", got, file)
		}
	}
}

// TestFmtOutput: what rustfmt prints with exit 0 is a difference, the file itself, or unknown.
func TestFmtOutput(t *testing.T) {
	// rustfmt 1.4.38 to 1.7.0 (Rust 1.61 to 1.80) name the line with words.
	const atLine = "Diff in <stdin> at line 1:\n fn main() {\n-    let a=1;\n+    let a = 1;\n     let b = 2;\n-    let c=3;\n+    let c = 3;\n }\n \n"
	// A file that rustfmt prints back, with lines that look like headers of a diff.
	const skipped = "#![rustfmt::skip]\nfn main(){ let _s = \"\nDiff in <stdin>:2:\n-a\nDiff in <stdin> at line 2:\n-a\n\"; }\n"
	// Longer than what is read: one long line, then lines of four bytes, where the cut falls.
	long := "#![rustfmt::skip]\r\n//" + strings.Repeat("x", maxOutput-4004) + "\r\n" + strings.Repeat("//\r\n", 2000)
	const unknown = "Rust check skipped in the project root: rustfmt's output has an unknown form. Run the command there to see the whole error, then the checks resume."
	tests := []struct {
		name, source, out string
		cut               bool
		want              []string
	}{
		{"line named with words", "fn main() {\n    let a=1;\n    let b = 2;\n    let c=3;\n}\n", atLine, false,
			[]string{header + "\n- src/a.rs: lines 2, 4 are not formatted as rustfmt formats them" + footer}},
		{"the file printed back", skipped, skipped, false, nil},
		// rustfmt prints a file back without its byte order mark and with one kind of line end.
		{"printed back with other line ends", "\ufeff#![rustfmt::skip]\nfn main(){ }\r\nDiff in <stdin>:1:\r\n-a\n",
			"#![rustfmt::skip]\nfn main(){ }\nDiff in <stdin>:1:\n-a\n", false, nil},
		{"printed back and cut", long, long[:maxOutput], true, nil},
		{"printed back and cut within a line end", "aa" + long, ("aa" + long)[:maxOutput], true, nil},
		{"nothing", source, "", false, nil},
		{"newline style", source, "Incorrect newline style in <stdin>\n", false, nil},
		{"newline style and more", source, "Incorrect newline style in <stdin>\nsomething\n", false, []string{unknown}},
		{"a part of the file, not cut", source, source[:20], false, []string{unknown}},
		{"a part of the file, cut elsewhere", source, source[:20], false, []string{unknown}},
		{"a header without a difference", source, "Diff in <stdin>:1:\n fn a() {\n", false, []string{unknown}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": tc.source})
			f := &fake{answer: func(cargoproj.Call) (cargoproj.Output, error) {
				return cargoproj.Output{Stdout: []byte(tc.out), StdoutTruncated: tc.cut, StderrTruncated: true}, nil
			}}
			ev := edit(root, tc.source, "src/a.rs")
			if diff := cmp.Diff(tc.want, handle(t, f, ev, model.HookEnv{})); diff != "" {
				t.Errorf("context (-want +got):\n%s", diff)
			}
		})
	}
}

// lookupAnswering is a hook whose changed-lines lookup answers err, and notes what it was asked.
func lookupAnswering(err error, f *fake, asked *model.EditedFile, timeout *time.Duration) hook {
	return hook{
		Seams: cargoproj.Seams{Run: f.run},
		changed: func(_ context.Context, _ string, e model.EditedFile, d time.Duration) (map[int]bool, bool, error) {
			if asked != nil {
				*asked, *timeout = e, d
			}
			return nil, err == nil, err
		},
	}
}

func TestFmtLookup(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source})
	tests := []struct {
		name string
		err  error
		want []string
	}{
		{"git ran out of time", changes.ErrTimeout, []string{"Not checked (time): 1 changed Rust file in the project root."}},
		{"git failed", changes.ErrGit, []string{"Not checked (git failed): src/a.rs"}},
		{"another error is only logged", errors.New("boom"), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := logLines(t)
			f := &fake{}
			d, err := lookupAnswering(tc.err, f, nil, nil).handle(t.Context(), edit(root, "x", "src/a.rs"), model.HookEnv{DataDir: t.TempDir()})
			if err != nil || len(f.calls) != 0 {
				t.Fatalf("handle: %v, calls %v", err, f.names())
			}
			if diff := cmp.Diff(tc.want, d.Context); diff != "" {
				t.Errorf("context (-want +got):\n%s", diff)
			}
			if recs := logs(); !hasRecord(recs, "step", "changed lines") {
				t.Errorf("log = %v, want the lookup", recs)
			}
		})
	}
}

// TestFmtGitFailureToldOnce: the files that git cannot compare with HEAD are one line, once per agent.
func TestFmtGitFailureToldOnce(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source, "src/b.rs": source})
	ev := edit(root, "x", "src/a.rs")
	ev.Edits = append(ev.Edits, edit(root, "x", "src/b.rs").Edits...)
	env := model.HookEnv{DataDir: t.TempDir()}
	for _, want := range [][]string{{"Not checked (git failed): src/a.rs, src/b.rs"}, nil} {
		d, err := lookupAnswering(changes.ErrGit, &fake{}, nil, nil).handle(t.Context(), ev, env)
		if diff := cmp.Diff(want, d.Context); err != nil || diff != "" {
			t.Errorf("handle error %v, context (-want +got):\n%s", err, diff)
		}
	}
}

// TestFmtLookupArguments: two edits of a file are one lookup, by diff when one of them needs it,
// within what is left of the budget.
func TestFmtLookupArguments(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source})
	ev := edit(root, "let c=2;", "src/a.rs")
	ev.Edits = append(ev.Edits, model.EditedFile{Path: ev.Edits[0].Path, ByDiff: true})
	var asked model.EditedFile
	var timeout time.Duration
	h := lookupAnswering(nil, &fake{}, &asked, &timeout)
	env := model.HookEnv{Options: model.NewOptions(map[string]any{"budget_ms": json.Number("2000")})}
	if _, err := h.handle(t.Context(), ev, env); err != nil {
		t.Fatal(err)
	}
	if !asked.ByDiff || timeout <= 0 || timeout > 2*time.Second {
		t.Errorf("lookup: by diff %t, timeout %v; want by diff within 2s", asked.ByDiff, timeout)
	}
}

func TestFmtTooLargeToldOnce(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": strings.Repeat("\n", maxSource+1), "src/b.rs": strings.Repeat("\n", maxSource+1)})
	env := model.HookEnv{DataDir: t.TempDir()}
	f := &fake{}
	text := func(file string) []string {
		return []string{"Rust check skipped in the project root: " + file + " is larger than 4 MiB, the largest file this check reads."}
	}
	for _, s := range []struct {
		file string
		want []string
	}{{"src/a.rs", text("src/a.rs")}, {"src/a.rs", nil}, {"src/b.rs", text("src/b.rs")}} {
		if diff := cmp.Diff(s.want, handle(t, f, edit(root, "not in the file", s.file), env)); diff != "" {
			t.Errorf("edit of %s (-want +got):\n%s", s.file, diff)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("calls = %v, want none", f.names())
	}
}

// TestFmtKeyWithoutTheTool: the line of rustfmt is told under the key that the same line of cargo
// has.
func TestFmtKeyWithoutTheTool(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source})
	data := t.TempDir()
	handle(t, answering(1, "", "error: boom\n"), edit(root, "let c=2;", "src/a.rs"), model.HookEnv{DataDir: data})
	k := cargoproj.NoticeKey(root, cargoproj.Unknown, "error: boom")
	if got := reported.Open(data, "s1", "").Unseen(t.Context(), []reported.Key{k}); len(got) != 0 {
		t.Errorf("Unseen(%+v) = %+v, want it told", k, got)
	}
}

// TestFmtOneNoticePerReason: only an unknown failure and a file's own have their text in the key.
func TestFmtOneNoticePerReason(t *testing.T) {
	const inherited = "[package]\nname = \"app\"\nedition.workspace = true\n"
	for _, tc := range []struct {
		name, manifest string
		code           int
	}{{"rustfmt", manifest, 1}, {"cargo metadata", inherited, 101}} {
		t.Run(tc.name, func(t *testing.T) {
			root := tree(t, map[string]string{"Cargo.toml": tc.manifest, "src/a.rs": source})
			env := model.HookEnv{DataDir: t.TempDir()}
			ev := edit(root, "let c=2;", "src/a.rs")
			handle(t, answering(tc.code, "", noToolchain), ev, env)
			other := strings.Replace(noToolchain, "1.70.0", "1.71.0", 1)
			if got := handle(t, answering(tc.code, "", other), ev, env); len(got) != 0 {
				t.Errorf("another toolchain = %q, want silence", got)
			}
		})
	}
}

// TestFmtRootOfMetadata: the workspace may lie above the project root, where only cargo finds it.
func TestFmtRootOfMetadata(t *testing.T) {
	const inherited = "[package]\nname = \"app\"\nedition.workspace = true\n"
	root := tree(t, map[string]string{"app/Cargo.toml": inherited, "app/src/a.rs": source, "app/src/b.rs": source})
	doc, err := json.Marshal(map[string]any{"workspace_root": root, "packages": []map[string]any{
		{"name": "app", "edition": "2021", "manifest_path": filepath.Join(root, "app", "Cargo.toml")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{answer: func(c cargoproj.Call) (cargoproj.Output, error) {
		if c.Name == "cargo" {
			return cargoproj.Output{Stdout: doc}, nil
		}
		return cargoproj.Output{Code: 1, Stderr: []byte(syntaxError)}, nil
	}}
	ev := edit(filepath.Join(root, "app"), "let c=2;", "src/a.rs", "src/b.rs")
	got := handle(t, f, ev, model.HookEnv{DataDir: t.TempDir()})
	if len(got) != 1 {
		t.Fatalf("handle = %q, want one message", got)
	}
	for _, file := range []string{"app/src/a.rs", "app/src/b.rs"} {
		if want := "skipped in " + root + ": rustfmt cannot parse " + file + " as"; !strings.Contains(got[0], want) {
			t.Errorf("handle = %q, want %q", got[0], want)
		}
	}
}

func TestFmtFileNameInTheMessage(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest})
	name := filepath.Join(root, "a\nb.rs")
	if err := os.WriteFile(name, []byte(source), 0o600); err != nil {
		t.Skip("cannot make the file:", err)
	}
	got := handle(t, answering(0, hunkAt(3), ""), edit(root, "let c=2;", "a\nb.rs"), model.HookEnv{})
	if len(got) != 1 || !strings.Contains(got[0], "\n- a b.rs: line 3") {
		t.Errorf("handle = %q, want the name on one line", got)
	}
}

// TestFmtRustfmtTimeout: each of the two signs of a timeout is enough.
func TestFmtRustfmtTimeout(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source})
	want := []string{"Not checked (time): 1 changed Rust file in the project root."}
	tests := []struct {
		name string
		run  cargoproj.RunFunc
	}{
		{"the run's own deadline", func(context.Context, cargoproj.Call) (cargoproj.Output, error) {
			return cargoproj.Output{Code: -1}, context.DeadlineExceeded
		}},
		{"killed when the budget ended", func(ctx context.Context, _ cargoproj.Call) (cargoproj.Output, error) {
			<-ctx.Done()
			return cargoproj.Output{Code: -1}, nil
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := model.HookEnv{DataDir: t.TempDir(), Options: model.NewOptions(map[string]any{"budget_ms": json.Number("1000")})}
			d, err := hook{Seams: cargoproj.Seams{Run: tc.run}}.handle(t.Context(), edit(root, "let c=2;", "src/a.rs"), env)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(want, d.Context); diff != "" {
				t.Errorf("context (-want +got):\n%s", diff)
			}
		})
	}
}

// TestFmtLeftInSeveralWorkspaces: files left in two workspaces are named from the project root.
func TestFmtLeftInSeveralWorkspaces(t *testing.T) {
	root := tree(t, map[string]string{"x/Cargo.toml": manifest, "x/a.rs": source, "y/Cargo.toml": manifest, "y/b.rs": source})
	f := &fake{answer: func(cargoproj.Call) (cargoproj.Output, error) { return cargoproj.Output{}, context.DeadlineExceeded }}
	got := handle(t, f, edit(root, "let c=2;", "x/a.rs", "y/b.rs"), model.HookEnv{})
	if diff := cmp.Diff([]string{"Not checked (time): 2 changed Rust files in the project root."}, got); diff != "" {
		t.Errorf("context (-want +got):\n%s", diff)
	}
}

// TestFmtRoomForEveryPart: a notice and the time line take their room from the findings, and the
// time line is left out when it does not fit.
func TestFmtRoomForEveryPart(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source, "src/b.rs": source, "src/c.rs": source})
	ev := edit(root, "let c=2;", "src/a.rs", "src/b.rs", "src/c.rs")
	b := model.Budget{Unit: model.Bytes, Max: 10000}
	// a.rs does not parse, b.rs has a finding, c.rs runs out of time.
	parts := func() *fake {
		n := 0
		return &fake{answer: func(cargoproj.Call) (cargoproj.Output, error) {
			n++
			switch n % 3 {
			case 1:
				return cargoproj.Output{Code: 1, Stderr: []byte(syntaxError)}, nil
			case 2:
				return cargoproj.Output{Stdout: []byte(hunkAt(3))}, nil
			}
			return cargoproj.Output{}, context.DeadlineExceeded
		}}
	}
	whole := handle(t, parts(), ev, model.HookEnv{DataDir: t.TempDir(), Budget: b, Room: 10000})
	if len(whole) != 1 || !strings.Contains(whole[0], "\nNot checked (time)") || !strings.Contains(whole[0], "\n- src/b.rs") {
		t.Fatalf("with room = %q, want all three parts", whole)
	}
	for room := range b.Len(whole[0]) + 1 {
		got := handle(t, parts(), ev, model.HookEnv{DataDir: t.TempDir(), Budget: b, Room: room})
		if len(got) == 1 && b.Len(got[0]) > room {
			t.Fatalf("room %d: %d used by %q", room, b.Len(got[0]), got[0])
		}
	}
}

// TestFmtRecordedAfterTheBudget: when the budget is over, the record still waits for another hook
// of the session that holds the state's lock.
func TestFmtRecordedAfterTheBudget(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source, "src/b.rs": source, "src/c.rs": source})
	env := model.HookEnv{DataDir: t.TempDir(), Options: model.NewOptions(map[string]any{"budget_ms": json.Number("1000")})}
	handle(t, answering(0, hunkAt(3), ""), edit(root, "let c=2;", "src/a.rs"), env)
	// by the state file: a released lock leaves no file on Windows
	states, err := filepath.Glob(filepath.Join(env.DataDir, "reported", "*.json"))
	if err != nil || len(states) != 1 {
		t.Fatalf("state files = %v, %v; want one", states, err)
	}
	release, got, err := projlock.Acquire(t.Context(), states[0]+".lock")
	if err != nil || !got {
		t.Fatalf("Acquire = %t, %v", got, err)
	}
	var released atomic.Bool
	done := make(chan struct{})
	calls := 0
	h := hook{Seams: cargoproj.Seams{Run: func(ctx context.Context, _ cargoproj.Call) (cargoproj.Output, error) {
		calls++
		if calls == 1 {
			return cargoproj.Output{Stdout: []byte(hunkAt(3))}, nil
		}
		<-ctx.Done()
		go func() {
			defer close(done)
			time.Sleep(300 * time.Millisecond)
			released.Store(true)
			release()
		}()
		return cargoproj.Output{Code: -1}, ctx.Err()
	}}}
	d, err := h.handle(t.Context(), edit(root, "let c=2;", "src/b.rs", "src/c.rs"), env)
	after := released.Load()
	<-done
	if err != nil || len(d.Context) != 1 {
		t.Fatalf("handle = %q, %v, want the message", d.Context, err)
	}
	if !after {
		t.Error("the message was recorded without waiting for the lock")
	}
}

// tooLargeFor is how the notice ends for a file that rustfmt could need too much memory for.
const tooLargeFor = " is too large for this check (too many lines with too much punctuation)."

// overProduct is a file of blank lines that only its number of lines puts over maxProduct.
var overProduct = strings.Repeat("\n", 20_001)

// TestFmtProduct: a file is formatted while its lines plus ownLines, times the bound of its
// formatted lines, stay within maxProduct, and else it is told once. The bound counts each line,
// each ASCII punctuation mark but "_", a brace twice, the words "as" and "where", and "if" twice.
func TestFmtProduct(t *testing.T) {
	// 400 lines with a bound of 800,000 are at the limit, (400+100) times 800,000, only if each
	// line adds 2000: 1 for itself and 1999 for what is on it.
	lines := func(n int, onEach string) string { return strings.Repeat(onEach+"\n", n) }
	at := func(onEach string) string { return lines(400, onEach) }
	above := func(onEach, one string) string { return at(onEach) + one }
	semicolons := strings.Repeat(";", 1999)
	braces := strings.Repeat("{", 999) + ";"
	closing := strings.Repeat("}", 999) + ";"
	casts := strings.Repeat("as ", 1999)
	clauses := strings.Repeat("where ", 999) + strings.Repeat(";", 1000)
	guards := strings.Repeat("if ", 999) + ";"
	others := strings.Repeat("()[].:|&+-*/=<>?!#^%~$@`'\"\\", 80)[:1999]
	tests := []struct {
		name, content string
		over          bool
	}{
		{"empty", "", false},
		{"lines at the limit", lines(19_950, ""), false},
		{"one line more", lines(19_951, ""), true},
		{"punctuation at the limit", at(semicolons), false},
		{"one mark above", above(semicolons, ";"), true},
		{"opening braces at the limit", at(braces), false},
		{"one opening brace above", above(braces, "{"), true},
		{"closing braces at the limit", at(closing), false},
		{"one closing brace above", above(closing, "}"), true},
		{"every other mark at the limit", at(others), false},
		{"one other mark above", above(others, "]"), true},
		{"the word as at the limit", at(casts), false},
		{"one as above", above(casts, "as"), true},
		{"the word where at the limit", at(clauses), false},
		{"one where above", above(clauses, "where"), true},
		{"the word if at the limit", at(guards), false},
		{"one if above", above(guards, "if"), true},
		{"a last line without a newline counts", at(semicolons) + "x", true},
		{"CRLF is one line end", at(semicolons + "\r"), false},
		{"as inside words", lines(5000, strings.Repeat("class as_ _as xas éas asé as2 where_ nowhere wheres iff elif if_ éif ", 8)), false},
		{"what rustfmt does not break at", lines(5000, strings.Repeat("_ x1 é\t ", 40)), false},
		{"a dense file of one line", strings.Repeat("a;", maxSource/2), false},
		{"a denser one", strings.Repeat(";", 4_000_000), true},
		{"a dense file of a few lines", lines(500, strings.Repeat("a;", 2000)), true},
		{"few lines count as ownLines more", lines(100, strings.Repeat(";", 25_000)), true},
		{"many lines with little punctuation", strings.Repeat("x\n", 14_000) + strings.Repeat(";", 14_000), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := logLines(t)
			root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": tc.content})
			f := &fake{}
			h := lookupAnswering(nil, f, nil, nil)
			env := model.HookEnv{DataDir: t.TempDir()}
			var want []string
			calls := 1
			if tc.over {
				want, calls = []string{"Rust check skipped in the project root: src/a.rs" + tooLargeFor}, 0
			}
			d, err := h.handle(t.Context(), edit(root, "x", "src/a.rs"), env)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(want, d.Context); diff != "" {
				t.Errorf("context (-want +got):\n%s", diff)
			}
			if len(f.calls) != calls {
				t.Errorf("calls = %v, want %d", f.names(), calls)
			}
			if !tc.over {
				return
			}
			if d, err := h.handle(t.Context(), edit(root, "x", "src/a.rs"), env); err != nil || len(d.Context) != 0 {
				t.Errorf("second run = %q, %v, want silence", d.Context, err)
			}
			if recs := logs(); !hasRecord(recs, "reason", "too_large") {
				t.Errorf("log = %v, want too_large", recs)
			}
		})
	}
}

// TestFmtTooLargeOneKeyPerFile: a file told for one limit is not told again for the other.
func TestFmtTooLargeOneKeyPerFile(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": overProduct})
	env := model.HookEnv{DataDir: t.TempDir()}
	ev := edit(root, "not in the file", "src/a.rs")
	if got := handle(t, &fake{}, ev, env); len(got) != 1 {
		t.Fatalf("too much to compare = %q, want the notice", got)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "a.rs"), []byte(strings.Repeat("\n", maxSource+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := handle(t, &fake{}, ev, env); len(got) != 0 {
		t.Errorf("too many bytes = %q, want silence", got)
	}
}

// TestFmtSyntaxLineAtExitZero: with exit 0 rustfmt parsed the file, whatever its stderr holds.
func TestFmtSyntaxLineAtExitZero(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source})
	got := handle(t, answering(0, hunkAt(3), syntaxError), edit(root, "let c=2;", "src/a.rs"), model.HookEnv{})
	if len(got) != 1 || !strings.Contains(got[0], "line 3 is not formatted") {
		t.Errorf("handle = %q, want the finding", got)
	}
}

// TestFmtSyntaxKeyIsTheFile: a file that does not parse is told once, whatever its edition.
func TestFmtSyntaxKeyIsTheFile(t *testing.T) {
	root := tree(t, map[string]string{"Cargo.toml": manifest, "src/a.rs": source})
	env := model.HookEnv{DataDir: t.TempDir()}
	ev := edit(root, "let c=2;", "src/a.rs")
	f := answering(1, "", syntaxError)
	if got := handle(t, f, ev, env); len(got) != 1 {
		t.Fatalf("handle = %q, want the notice", got)
	}
	older := strings.Replace(manifest, "2021", "2018", 1)
	if err := os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte(older), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := handle(t, f, ev, env); len(got) != 0 {
		t.Errorf("with another edition = %q, want silence", got)
	}
}

// TestFmtTooLargeInTwoWorkspaces: the same name below two workspaces is two files.
func TestFmtTooLargeInTwoWorkspaces(t *testing.T) {
	long := overProduct
	root := tree(t, map[string]string{"x/Cargo.toml": manifest, "x/a.rs": long, "y/Cargo.toml": manifest, "y/a.rs": long})
	got := handle(t, &fake{}, edit(root, "not in the file", "x/a.rs", "y/a.rs"), model.HookEnv{DataDir: t.TempDir()})
	const rest = ": a.rs" + tooLargeFor
	want := []string{"Rust check skipped in x" + rest + "\nRust check skipped in y" + rest}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("context (-want +got):\n%s", diff)
	}
}

// TestFmtTooLargeNameInTheMessage: a file name cannot break the notice into lines.
func TestFmtTooLargeNameInTheMessage(t *testing.T) {
	for _, tc := range []struct{ name, content, limit string }{
		{"product", overProduct, strings.TrimPrefix(tooLargeFor, " ")},
		{"bytes", strings.Repeat("\n", maxSource+1), "is larger than 4 MiB, the largest file this check reads."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tree(t, map[string]string{"Cargo.toml": manifest})
			if err := os.WriteFile(filepath.Join(root, "a\nb.rs"), []byte(tc.content), 0o600); err != nil {
				t.Skip("cannot make the file:", err)
			}
			got := handle(t, &fake{}, edit(root, "not in the file", "a\nb.rs"), model.HookEnv{})
			if diff := cmp.Diff([]string{"Rust check skipped in the project root: a b.rs " + tc.limit}, got); diff != "" {
				t.Errorf("context (-want +got):\n%s", diff)
			}
		})
	}
}

// TestFmtNotAMemberNamesTheManifest: the manifest is named from the workspace folder.
func TestFmtNotAMemberNamesTheManifest(t *testing.T) {
	for name, tc := range map[string]struct{ folder, where string }{
		"at the project root":    {"", "the project root"},
		"below the project root": {"ws/", "ws"},
	} {
		t.Run(name, func(t *testing.T) {
			root := tree(t, map[string]string{
				tc.folder + "Cargo.toml":       "[workspace]\n",
				tc.folder + "stray/Cargo.toml": "[package]\nname = \"app\"\nedition.workspace = true\n",
				tc.folder + "stray/src/a.rs":   source,
			})
			got := handle(t, answering(101, "", notAMember), edit(root, "let c=2;", tc.folder+"stray/src/a.rs"), model.HookEnv{DataDir: t.TempDir()})
			want := []string{"Rust check skipped in " + tc.where + ": stray/Cargo.toml is below a workspace that does not list it. Add its folder to members or exclude of that workspace, then the checks resume."}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("context (-want +got):\n%s", diff)
			}
		})
	}
}
