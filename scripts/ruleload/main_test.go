package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun/gitruntest"
)

func TestMain(m *testing.M) {
	gitruntest.LeaveHookRepository()
	m.Run()
}

func TestLoad(t *testing.T) {
	// testdata: go-all.md 37 bytes ("---\npaths:\n  - \"**/*.go\"\n---\nall go files\n"), see sizes below.
	size := func(name string) int {
		t.Helper()
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return len(b)
	}
	all, internal, digest := size("go-all.md"), size("go-internal.md"), size("go-digest.md")
	tests := []struct {
		name string
		path string
		want Load
	}{
		{"internal path loads all three", "internal/a/b.go", Load{
			Path: "internal/a/b.go", Bytes: all + internal + digest, Files: []string{"go-all.md", "go-digest.md*", "go-internal.md"}}},
		{"root file loads the glob file and the digest", "main.go", Load{
			Path: "main.go", Bytes: all + digest, Files: []string{"go-all.md", "go-digest.md*"}}},
		{"test file loads the test file", "x/y_test.go", Load{
			Path: "x/y_test.go", Bytes: all + digest + size("go-test.md"), Files: []string{"go-all.md", "go-digest.md*", "go-test.md"}}},
		{"unmatched path gets only the digest", "docs/a.md", Load{
			Path: "docs/a.md", Bytes: digest, Files: []string{"go-digest.md*"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := measure("testdata", []string{tt.path})
			if err != nil {
				t.Fatalf("measure(testdata, %q): %v", tt.path, err)
			}
			if len(got) != 1 {
				t.Fatalf("measure returned %d rows, want 1", len(got))
			}
			g := got[0]
			if g.Path != tt.want.Path || g.Bytes != tt.want.Bytes || strings.Join(g.Files, ",") != strings.Join(tt.want.Files, ",") {
				t.Errorf("measure(testdata, %q) = %+v, want %+v", tt.path, g, tt.want)
			}
		})
	}
}

func TestUnits(t *testing.T) {
	// "é" is 2 bytes, 1 UTF-16 unit, 1 code point; U+1F600 is 4 bytes, 2 UTF-16 units, 1 code point.
	tests := []struct {
		name                string
		in                  string
		bytes, utf16, runes int
	}{
		{"ascii", "abc", 3, 3, 3},
		{"two-byte", "é", 2, 1, 1},
		{"astral", "\U0001F600", 4, 2, 1},
		{"mixed", "a é \U0001F600", 9, 6, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, u, r := units(tt.in)
			if b != tt.bytes || u != tt.utf16 || r != tt.runes {
				t.Errorf("units(%q) = %d, %d, %d, want %d, %d, %d", tt.in, b, u, r, tt.bytes, tt.utf16, tt.runes)
			}
		})
	}
}

func TestLoadUnits(t *testing.T) {
	got, err := measure("testdata", []string{"internal/a.go"})
	if err != nil {
		t.Fatal(err)
	}
	g := got[0]
	// go-internal.md holds "café 😀": it makes bytes > code points and UTF-16 units > code points.
	if !(g.Bytes > g.UTF16 && g.UTF16 > g.Runes) {
		t.Errorf("units of internal/a.go = %d bytes, %d utf16, %d code points, want bytes > utf16 > code points", g.Bytes, g.UTF16, g.Runes)
	}
}

func TestRunPrints(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := run(context.Background(), []string{"testdata", "main.go"}, &out, &errOut); err != nil {
		t.Fatalf("run: %v", err)
	}
	f := strings.Fields(strings.TrimSpace(out.String()))
	if len(f) != 5 || f[0] != "main.go" || f[4] != "go-all.md,go-digest.md*" {
		t.Errorf("run printed %q, want 5 fields starting main.go and ending go-all.md,go-digest.md*", out.String())
	}
}

func TestExitCode(t *testing.T) {
	var out, errOut bytes.Buffer
	missing := run(context.Background(), []string{t.TempDir(), "a.go"}, &out, &errOut)
	unknown := run(context.Background(), []string{"-nope", "x"}, &out, &errOut)
	noArgs := run(context.Background(), nil, &out, &errOut)
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, 0},
		{"missing table", missing, 2},
		{"unknown flag", unknown, 2},
		{"no arguments", noArgs, 2},
		{"other", errors.New("boom"), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exitCode(tt.err); got != tt.want {
				t.Errorf("exitCode(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

func TestRenderElixir(t *testing.T) {
	src := "---\npaths:\n  - \"lib/**\"\n---\n<!-- note -->\n\n# T\n"
	body := strings.TrimSpace(stripPreamble(src)) + "\n"
	if body != "# T\n" {
		t.Errorf("stripPreamble(%q) trimmed = %q, want %q", src, body, "# T\n")
	}
	tests := []struct {
		name  string
		paths []string
		want  string
	}{
		{"with paths", []string{"lib/**"}, "---\npaths:\n  - \"lib/**\"\n---\n<!-- GENERATED v1 by mix buenzli.rules_sync; do not edit. Edit the playbook or rules/house/. Sources, in order:\n  buenzli_elixir abc s.md\n-->\n\n# T\n"},
		{"always loaded", nil, "<!-- GENERATED v1 by mix buenzli.rules_sync; do not edit. Edit the playbook or rules/house/. Sources, in order:\n  buenzli_elixir abc s.md\n-->\n\n# T\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := renderElixir(tt.paths, []string{"  buenzli_elixir abc s.md"}, body); got != tt.want {
				t.Errorf("renderElixir(%v) = %q, want %q", tt.paths, got, tt.want)
			}
		})
	}
}

// The #rules set is what `fetch-rules --init` lists: the rule files, no opt-in module.
func TestElixirSetIncludes(t *testing.T) {
	rule := elixirFile{Name: "ecto.md", Sources: []string{"stacks/elixir/rules/ecto.md"}}
	module := elixirFile{Name: "oban.md", Sources: []string{"stacks/elixir/modules/oban.md"}}
	tests := []struct {
		name string
		set  ruleSet
		file elixirFile
		want bool
	}{
		{"all takes a rule", setAll, rule, true},
		{"all takes a module", setAll, module, true},
		{"rules takes a rule", setRules, rule, true},
		{"rules leaves a module", setRules, module, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.set.includes(tt.file); got != tt.want {
				t.Errorf("set %d includes(%s) = %v, want %v", tt.set, tt.file.Name, got, tt.want)
			}
		})
	}
}

func TestPlaybookUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	err := run(t.Context(), []string{"-playbook", "cobol", "a.cob"}, &out, &errOut)
	const want = `usage: -playbook takes go, elixir or rust, got "cobol"`
	if !errors.Is(err, errUsage) || err.Error() != want {
		t.Errorf("run(-playbook cobol) = %v, want %s", err, want)
	}
}
