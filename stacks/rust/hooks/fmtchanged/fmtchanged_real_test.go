package fmtchanged

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

// realRun writes files into a new repository, commits them, writes changed over them and runs the
// hook as the binary does, on an edit of the changed files with the diff against HEAD as the scope.
func realRun(t *testing.T, files, changed map[string]string) (root string, got []string) {
	t.Helper()
	root = tree(t, files)
	rusttest.Git(t, root, "init", "-q")
	rusttest.Git(t, root, "add", ".")
	rusttest.Git(t, root, "commit", "-qm", "c")
	ev := model.Event{Kind: model.PostEdit, Cwd: root, Root: root, SessionID: "s1"}
	for name, content := range changed {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		ev.Edits = append(ev.Edits, model.EditedFile{Path: path, ByDiff: true})
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	env := model.HookEnv{DataDir: t.TempDir(), Options: model.NewOptions(map[string]any{"budget_ms": json.Number("30000")})}
	d, err := Handler()(ctx, ev, env)
	if err != nil || len(d.Block) != 0 {
		t.Fatalf("handle = %+v, %v; want no error and no block", d, err)
	}
	return root, d.Context
}

// told is the message that lists lines.
func told(lines ...string) []string {
	return []string{header + "\n- " + strings.Join(lines, "\n- ") + footer}
}

func unformatted(path, lines string) string {
	if strings.ContainsAny(lines, ",-") {
		return path + ": lines " + lines + " are not formatted as rustfmt formats them"
	}
	return path + ": line " + lines + " is not formatted as rustfmt formats it"
}

// padding is n formatted functions of three lines each, named from prefix.
func padding(prefix string, n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString("fn " + prefix + strings.Repeat("x", i+1) + "() {\n    let _ = 1;\n}\n")
	}
	return b.String()
}

func TestRealFmt(t *testing.T) {
	const crate = "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"
	two := "fn a() {\n    let _ = 1;\n}\n"
	bad := "fn a() {\n    let  _ = 1;\n}\n"
	tests := []struct {
		name          string
		files         map[string]string // committed, over the manifest
		changed       map[string]string
		want          []string // lines of the message; none for silence
		wantSubstring string   // for a notice whose text is rustfmt's
	}{
		{
			name:    "a module whose file is missing",
			files:   map[string]string{"src/lib.rs": "mod missing;\n" + two},
			changed: map[string]string{"src/lib.rs": "mod missing;\n" + bad},
			want:    []string{unformatted("src/lib.rs", "3")},
		},
		{
			// Three hunks: one that adds lines, one that removes blank lines and one far down, after
			// both, so its number must be the line of the file and not of the formatted text.
			name:  "the lines of the hunks are those of the file",
			files: map[string]string{"src/lib.rs": two + padding("p", 10)},
			changed: map[string]string{"src/lib.rs": "fn a() {\n    let _ = 1; let _ = 2;\n}\n" + // line 2 becomes two
				"\n\n\n\n" + padding("p", 10) + // lines 4 to 7 become one
				"fn z() {\n    let  _ = 3;\n}\n"}, // line 39
			want: []string{unformatted("src/lib.rs", "2, 5-7, 39")},
		},
		{
			name:    "a hunk on an unchanged line",
			files:   map[string]string{"src/lib.rs": bad + padding("p", 3)},
			changed: map[string]string{"src/lib.rs": bad + padding("p", 3) + two},
		},
		{
			name:    "rustfmt.toml above the folder of the file",
			files:   map[string]string{"src/rustfmt.toml": "tab_spaces = 2\n", "src/deep/x.rs": "fn a() {\n  let _ = 1;\n}\n"},
			changed: map[string]string{"src/deep/x.rs": "fn a() {\n    let _ = 1;\n}\n"},
			want:    []string{unformatted("src/deep/x.rs", "2")},
		},
		{
			// A limit: a file that rustfmt.toml ignores is checked all the same.
			name:    "a file under ignore",
			files:   map[string]string{"rustfmt.toml": "ignore = [\"src/lib.rs\"]\n", "src/lib.rs": two},
			changed: map[string]string{"src/lib.rs": bad},
			want:    []string{unformatted("src/lib.rs", "2")},
		},
		{
			name:    "rustfmt::skip for the whole file",
			files:   map[string]string{"src/lib.rs": "#![rustfmt::skip]\n" + two},
			changed: map[string]string{"src/lib.rs": "\ufeff#![rustfmt::skip]\r\nfn a() {\r\n    let  _ = 1;\r\n}\r\n"},
		},
		{
			name:    "disable_all_formatting",
			files:   map[string]string{"rustfmt.toml": "disable_all_formatting = true\n", "src/lib.rs": two},
			changed: map[string]string{"src/lib.rs": bad},
		},
		{
			// async fn is a syntax error in edition 2015, the one rustfmt assumes.
			name: "an edition the workspace gives",
			files: map[string]string{
				"Cargo.toml":     "[workspace]\nmembers = [\"m\"]\n[workspace.package]\nedition = \"2024\"\n",
				"m/Cargo.toml":   "[package]\nname = \"m\"\nversion = \"0.1.0\"\nedition.workspace = true\n",
				"m/src/lib.rs":   "async fn a() {\n    let _ = 1;\n}\n",
				"m/src/other.rs": "\n",
			},
			changed: map[string]string{"m/src/lib.rs": "async fn a() {\n    let  _ = 1;\n}\n"},
			want:    []string{unformatted("m/src/lib.rs", "2")},
		},
		{
			name:          "a syntax error",
			files:         map[string]string{"src/lib.rs": two},
			changed:       map[string]string{"src/lib.rs": "fn a() {\n    let x = ;\n}\n"},
			wantSubstring: "rustfmt cannot parse src/lib.rs as edition 2021",
		},
		{
			name:          "a string without an end",
			files:         map[string]string{"src/lib.rs": two},
			changed:       map[string]string{"src/lib.rs": "fn a() {\n    let x = \"abc;\n}\n"},
			wantSubstring: "rustfmt cannot parse src/lib.rs as edition 2021",
		},
		{
			name:          "a rustfmt.toml that cannot be read",
			files:         map[string]string{"rustfmt.toml": "tab_spaces = \n", "src/lib.rs": two},
			changed:       map[string]string{"src/lib.rs": bad},
			wantSubstring: ": rustfmt: Could not parse TOML",
		},
		{
			name:    "a warning of rustfmt.toml does not stop the check",
			files:   map[string]string{"rustfmt.toml": "foo_bar = 1\nimports_granularity = \"Crate\"\n", "src/lib.rs": two},
			changed: map[string]string{"src/lib.rs": bad},
			want:    []string{unformatted("src/lib.rs", "2")},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rusttest.NeedTools(t, "cargo", "rustfmt", "git")
			files := map[string]string{"Cargo.toml": crate}
			for name, content := range tc.files {
				files[name] = content
			}
			_, got := realRun(t, files, tc.changed)
			if tc.wantSubstring != "" {
				if len(got) != 1 || !strings.Contains(got[0], tc.wantSubstring) || strings.Contains(got[0], "\n") {
					t.Errorf("hook = %q, want one line with %q", got, tc.wantSubstring)
				}
				return
			}
			var want []string
			if tc.want != nil {
				want = told(tc.want...)
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("hook (-want +got):\n%s", diff)
			}
		})
	}
}
