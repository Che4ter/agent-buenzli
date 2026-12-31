package lintsetup

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
)

func TestInit(t *testing.T) {
	root := build(t, map[string]string{"Cargo.toml": pkgManifest})
	note := `rust: modules are opt-in; add those that fit under [modules] in buenzli.toml: rust = ["library", "cli", "async", "http-client", "desktop", "gui-iced"]`
	for _, tc := range []struct {
		name      string
		requested []string
		present   bool
		want      fetchrules.InitPart
	}{
		{"not requested", nil, false, fetchrules.InitPart{}},
		{"another stack requested", []string{"go"}, false, fetchrules.InitPart{}},
		{"requested", []string{"go", "rust"}, true, fetchrules.InitPart{Stack: "rust", Notes: []string{note}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, present, err := Init(t.Context(), root, tc.requested)
			if err != nil || present != tc.present || !cmp.Equal(got, tc.want) {
				t.Errorf("Init(%q) = %+v, %v, %v; want %+v, %v", tc.requested, got, present, err, tc.want, tc.present)
			}
		})
	}
	// The line the note names is TOML, with module names of the form the config check takes.
	var m struct{ Rust []string }
	if _, err := toml.Decode(regexp.MustCompile(`rust = \[.*\]$`).FindString(note), &m); err != nil {
		t.Fatalf("the line of the note does not parse: %v", err)
	}
	files, err := filepath.Glob("../../modules/*.md")
	if err != nil {
		t.Fatal(err)
	}
	var modules []string
	for _, f := range files {
		if name := strings.TrimSuffix(filepath.Base(f), ".md"); name != "README" {
			modules = append(modules, name)
		}
	}
	slices.Sort(m.Rust)
	if !slices.Equal(m.Rust, modules) {
		t.Errorf("the note names %q, stacks/rust/modules holds %q", m.Rust, modules)
	}
}

// TestInitRust runs `fetch-rules --init` with the real Rust contributor and a stand-in for Go.
func TestInitRust(t *testing.T) {
	goInit := func(context.Context, string, []string) (fetchrules.InitPart, bool, error) {
		return fetchrules.InitPart{Stack: "go"}, true, nil
	}
	for _, tc := range []struct {
		name, stack, stacks string
		inits               map[string]fetchrules.InitFunc
		note                bool
	}{
		{"rust requested", "rust", `["rust"]`, map[string]fetchrules.InitFunc{"rust": Init}, true},
		{"a Cargo.toml alone adds nothing", "go", `["go"]`, map[string]fetchrules.InitFunc{"go": goInit, "rust": Init}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := build(t, map[string]string{"Cargo.toml": pkgManifest})
			run := func() (code int, stdout, stderr string) {
				var out, errb bytes.Buffer
				code = fetchrules.Options{Inits: tc.inits}.Main(t.Context(), []string{"--init", "--root", root, "--stack", tc.stack}, &out, &errb)
				return code, out.String(), errb.String()
			}
			code, stdout, stderr := run()
			if code != 0 {
				t.Fatalf("fetch-rules --init --stack %s = %d, stderr %q; want 0", tc.stack, code, stderr)
			}
			cfg, err := os.ReadFile(filepath.Join(root, "buenzli.toml"))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, line := range strings.Split(string(cfg), "\n") {
				if strings.HasPrefix(line, "stacks") || strings.HasPrefix(line, "[") {
					got = append(got, line)
				}
			}
			if diff := cmp.Diff([]string{"stacks = " + tc.stacks}, got); diff != "" {
				t.Errorf("stacks and tables of buenzli.toml (-want +got):\n%s", diff)
			}
			if note := strings.Contains(stdout, "rust: modules are opt-in"); note != tc.note {
				t.Errorf("stdout %q names the module note = %v, want %v", stdout, note, tc.note)
			}
			if code, _, stderr := run(); code != 2 {
				t.Errorf("second fetch-rules --init = %d, stderr %q; want 2", code, stderr)
			}
		})
	}
}
