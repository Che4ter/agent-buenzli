package credochanged

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindRoot(t *testing.T) {
	const (
		umbrella = "[apps_path: \"apps\"]\n"
		pkg      = "{:buenzli_elixir, git: \"u\"}\n"
		credo    = "{:credo, \"~> 1.7\"}\n"
	)
	for _, tt := range []struct {
		name  string
		files map[string]string // mix.exs by folder
		want  string
	}{
		{"a single project", map[string]string{"u": pkg}, "u"},
		{"an app without an umbrella above", map[string]string{"u/apps/shop": credo}, "u/apps/shop"},
		{"the package in the umbrella root", map[string]string{"u": umbrella + pkg + credo, "u/apps/shop": ""}, "u"},
		{"Credo in the app, the package in the root", map[string]string{"u": umbrella + pkg, "u/apps/shop": credo}, "u"},
		{"the package in the app", map[string]string{"u": umbrella + credo, "u/apps/shop": pkg}, "u/apps/shop"},
		{"the package in both", map[string]string{"u": umbrella + pkg, "u/apps/shop": pkg}, "u/apps/shop"},
		{"only Credo, in the root", map[string]string{"u": umbrella + credo, "u/apps/shop": ""}, "u"},
		{"neither", map[string]string{"u": umbrella, "u/apps/shop": ""}, "u/apps/shop"},
		{"the package only in a comment", map[string]string{"u": umbrella + "# " + pkg, "u/apps/shop": ""}, "u/apps/shop"},
		{"a project above that is no umbrella", map[string]string{"u": pkg, "u/apps/shop": ""}, "u/apps/shop"},
		{"another apps folder", map[string]string{"u": "[apps_path: \"libs\"]\n" + pkg, "u/apps/shop": ""}, "u/apps/shop"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for folder, text := range tt.files {
				if err := os.MkdirAll(filepath.Join(dir, folder, "lib"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, folder, "mix.exs"), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			file := filepath.Join(dir, "u/apps/shop/lib/a.ex")
			if got, want := findRoot(t.Context(), file), filepath.Join(dir, tt.want); got != want {
				t.Errorf("findRoot(%q) = %q, want %q", file, got, want)
			}
		})
	}
}

func TestFindRootOutsideAMixProject(t *testing.T) {
	if got := findRoot(t.Context(), filepath.Join(t.TempDir(), "lib", "a.ex")); got != "" {
		t.Errorf("findRoot = %q, want none", got)
	}
}
