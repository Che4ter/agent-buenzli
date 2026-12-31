package speccheck

import "testing"

func TestIsSpecReadme(t *testing.T) {
	named := DefaultGlobs()
	named.Specs = []string{"specs/*/README.md"}
	for _, tc := range []struct {
		name, rel string
		globs     Globs
		want      bool
	}{
		{"a spec", "docs/specs/loans.md", DefaultGlobs(), true},
		{"the folder's README", "docs/specs/README.md", DefaultGlobs(), false},
		{"in another case", "docs/x/specs/readme.md", DefaultGlobs(), false},
		{"a glob that names it", "specs/loans/README.md", named, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.globs.IsSpec(tc.rel); got != tc.want {
				t.Errorf("IsSpec(%q) = %v, want %v", tc.rel, got, tc.want)
			}
			if got := tc.globs.IsSpecAt("app/"+tc.rel, "app"); got != tc.want {
				t.Errorf("IsSpecAt(%q) = %v, want %v", "app/"+tc.rel, got, tc.want)
			}
		})
	}
}
