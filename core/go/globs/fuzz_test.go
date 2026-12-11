package globs

import (
	"strings"
	"testing"
)

// FuzzCompile: Compile and Match never panic, and a glob without metacharacters that is itself a
// valid relative path matches that path (a literal glob is the path it names).
func FuzzCompile(f *testing.F) {
	for _, seed := range [][2]string{
		{"docs/**/plans/**", "docs/a/b/plans/p.md"}, {"**/data/**", "data/x.kt"}, {"lib/**", "libx/a.ex"},
		{"lib/my_app_web/controllers/user_*", "lib/my_app_web/controllers/user_auth.ex"}, {"a/?.ex", "a/b.ex"},
		{"{a,b}/{c,d}/*.{ts,tsx}", "b/c/x.tsx"}, {"a/{b}.ex", "a/{b}.ex"}, {"lib/a+b.ex", "lib/a+b.ex"},
		{"x/(a)|$^.ex", "x/(a)|$^.ex"}, {"**", "/etc/passwd"}, {"**/*.ex", "lib/../../a.ex"}, {"../lib/**", "lib/a.ex"},
		{"[a-c]/[!x]y", "b/zy"}, {"[^/]", "a"}, {"[", "["}, {`\*.md`, "*.md"}, {"mix.exs", "apps/a/mix.exs"},
		{"/*.md", "a.md"}, {".github/**", ".github/x.yml"}, {"{{{a,b},c}", "a"},
	} {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, glob, path string) {
		m := Compile(glob)
		_ = m.Match(path) // only that it returns
		_ = Matches(glob, path)
		if !strings.ContainsAny(glob, `*?[]{}\`) && validPath(glob) && !m.Match(glob) {
			t.Errorf("Compile(%q).Match(%q) = false, want true for a literal glob", glob, glob)
		}
	})
}
