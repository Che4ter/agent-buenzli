package globs

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type triple struct {
	glob, path string
	want       bool
}

func check(t *testing.T, cases []triple) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.glob+" "+c.path, func(t *testing.T) {
			if got := Matches(c.glob, c.path); got != c.want {
				t.Errorf("Matches(%q, %q) = %v, want %v", c.glob, c.path, got, c.want)
			}
		})
	}
}

func TestDoubleStarMatchesZeroOrMoreSegments(t *testing.T) {
	check(t, []triple{
		{"docs/**/plans/**", "docs/plans/p.md", true},
		{"docs/**/plans/**", "docs/a/b/plans/p.md", true},
		{"**/data/**", "data/x.kt", true},
		{"**/data/**", "app/src/data/db/x.kt", true},
		{"lib/**", "lib/a/b/c.ex", true},
		{"lib/**", "libx/a.ex", false},
		{"docs/**/plans/**", "docs/a/plansx/p.md", false},
	})
}

func TestStarDoesNotCrossSlash(t *testing.T) {
	check(t, []triple{
		{"lib/my_app_web/controllers/user_*", "lib/my_app_web/controllers/user_auth.ex", true},
		{"lib/my_app_web/controllers/user_*", "lib/my_app_web/controllers/user_x/a.ex", false},
		{"src/components/*.tsx", "src/components/a.tsx", true},
		{"src/components/*.tsx", "src/components/deep/a.tsx", false},
		{"a/?.ex", "a/b.ex", true},
		{"a/?.ex", "a/bb.ex", false},
		{"a?b", "a/b", false},
	})
}

func TestBraceAlternationWithStar(t *testing.T) {
	glob := "**/data/src/{main,*Main}/**/*.kt"
	endpoint := "lib/my_app_web/{presence,telemetry,endpoint}.ex"
	check(t, []triple{
		{glob, "core/data/src/main/x/A.kt", true},
		{glob, "core/data/src/commonMain/A.kt", true},
		{glob, "core/data/src/test/A.kt", false},
		{glob, "core/data/src/common/Main/A.kt", false},
		{endpoint, "lib/my_app_web/telemetry.ex", true},
		{endpoint, "lib/my_app_web/router.ex", false},
		// several groups multiply (the docs' {a,b}/{c,d}/*.{ts,tsx} example)
		{"{a,b}/{c,d}/*.{ts,tsx}", "b/c/x.tsx", true},
		{"{a,b}/{c,d}/*.{ts,tsx}", "b/e/x.tsx", false},
		// a brace without a comma is literal
		{"a/{b}.ex", "a/{b}.ex", true},
		{"a/{b}.ex", "a/b.ex", false},
	})
}

func TestLiteralDotAndPlus(t *testing.T) {
	check(t, []triple{
		{"lib/a+b.ex", "lib/a+b.ex", true},
		{"lib/a+b.ex", "lib/aab.ex", false},
		{"lib/a.ex", "lib/abex", false},
		{"**/gradle/*.versions.toml", "gradle/libs.versions.toml", true},
		{"**/gradle/*.versions.toml", "gradle/libsXversions.toml", false},
		{"x/(a)|$^.ex", "x/(a)|$^.ex", true},
	})
}

func TestLeadingSlashAndDotdotNeverMatch(t *testing.T) {
	check(t, []triple{
		// paths outside the root never match
		{"**", "/etc/passwd", false},
		{"**/*.ex", "../other/a.ex", false},
		{"**/*.ex", "lib/../../a.ex", false},
		{"**", "", false},
		{"**", "lib//a.ex", false},
		// a ".." segment in a glob never matches
		{"../lib/**", "lib/a.ex", false},
		{"lib/../**", "a.ex", false},
		// a leading "/" in a glob anchors it at the root
		{"/*.md", "README.md", true},
		{"/*.md", "docs/README.md", false},
	})
	if !Compile("../lib/**").Never() {
		t.Error("../lib/** must never match")
	}
	if Compile("lib/../a.ex").Match("lib/../a.ex") {
		t.Error("lib/../a.ex matched its own path")
	}
}

func TestPatternWithoutSlashMatchesAtAnyDepth(t *testing.T) {
	check(t, []triple{
		{"*.md", "a/b/c.md", true},
		{"mix.exs", "mix.exs", true},
		{"mix.exs", "apps/demo_app/mix.exs", true}, // OQ 56: the "matches" side
		{"mix.exs", "apps/demo_app/mix.exs.bak", false},
	})
}

func TestBracketExpressions(t *testing.T) {
	check(t, []triple{
		{"a/[bc].ex", "a/c.ex", true},
		{"a/[bc].ex", "a/d.ex", false},
		{"a/[!bc].ex", "a/d.ex", true},
		{"a/[!bc].ex", "a/b.ex", false},
		{"a/[a-c]x", "a/bx", true},
		// a bracket never matches "/", negated or not
		{"a[!x]b", "a/b", false},
		{"a[.-0]b", "a/b", false}, // the range 0x2E-0x30 holds "/"
		{"a[.-0]b", "a.b", true},
		{"a[.-0]b", "a0b", true},
		{"a[/]b", "a/b", false},
		// a `[` that is no bracket expression makes the pattern match nothing
		{"photos [2024/**", "photos [2024/a.jpg", false},
		// a range written backwards is no bracket either
		{"a[c-a]b", "abb", false},
	})
	if !Compile("photos [2024/**").Never() {
		t.Error("an unclosed bracket must never match")
	}
}

func TestDotfilesAndDotFoldersMatch(t *testing.T) {
	check(t, []triple{ // OQ 55: the docs do not say; the "matches" side
		{"**/*.ex", ".hidden/a.ex", true},
		{"lib/*", "lib/.formatter.exs", true},
	})
}

func TestBraceExpansionBounded(t *testing.T) {
	glob := strings.Repeat("{a,b}", 11) + "/x" // 2048 expansions > MaxExpansions
	m := Compile(glob)                         // used unexpanded: literal braces
	if m.Match("aaaaaaaaaaa/x") {
		t.Error("an over-limit glob must not expand")
	}
	if !m.Match(glob) {
		t.Error("an over-limit glob matches itself with literal braces")
	}
	small := strings.Repeat("{a,b}", 9) + "/x" // 512 expansions, within the limit
	if !Matches(small, "aaaaaaaaa/x") {
		t.Error("512 expansions must expand")
	}
}

func TestBraceNestingDepthFallsBackToLiteral(t *testing.T) {
	deep := strings.Repeat("{a,", 1000) + "x" + strings.Repeat("}", 1000)
	if Matches(deep, "a") {
		t.Error("a glob nested past the depth bound is used unexpanded")
	}
}

func TestCompileNeverRaises(t *testing.T) {
	for _, g := range []string{"", "[", "]", "{", "}", "{,}", `\`, `a\`, "**/**/**", "{a,{b,c}}", "[]]",
		"[!]", "a[", "/", "//", strings.Repeat("*", 50), "\xff\xfe", "[\xff-\xfe]"} {
		t.Run(fmt.Sprintf("%q", g), func(t *testing.T) {
			Compile(g) // must not panic
			Matches(g, "a")
		})
	}
}

func TestEmptyClassMatchesNothing(t *testing.T) {
	check(t, []triple{{"a[/]b", "a/b", false}, {"a[/]b", "axb", false}})
}

var cases = []triple{
	// every glob shape found in the tree
	{"lib/**", "lib/demo_app/a.ex", true},
	{"lib/**", "test/a.exs", false},
	{"lib/**", "lib", true}, // OQ 59: a trailing "/**" also matches the folder itself
	{"lib/my_app/**", "lib/my_app/accounts/user.ex", true},
	{"lib/my_app/**", "lib/my_app_web/router.ex", false},
	{"**/*.kt", "app/src/main/A.kt", true},
	{"**/*.kt", "A.kt", true},
	{"**/*.kt", "app/src/main/A.kts", false},
	{"**/*Activity.kt", "app/MainActivity.kt", true},
	{"**/*Activity.kt", "app/MainActivityX.kt", false},
	{"**/*Animation*.kt", "ui/FadeAnimationSpec.kt", true},
	{"**/data/**", "core/data/Repo.kt", true},
	{"**/data/**", "core/dataset/Repo.kt", false},
	{"**/data/**/db/**", "core/data/local/db/Dao.kt", true},
	{"**/data/**/db/**", "core/data/local/Dao.kt", false},
	{"**/di/**/*.kt", "app/di/Module.kt", true},
	{"**/data/src/{main,*Main}/**", "x/data/src/jvmMain/A.kt", true},
	{"**/data/src/{main,*Main}/**", "x/data/src/test/A.kt", false},
	{"**/data/src/{main,*Main}/**/*.kt", "core/data/src/main/a/B.kt", true},
	{"**/data/src/{main,*Main}/**/*.kt", "core/data/src/main/a/B.java", false},
	{"**/src/{main,*Main}/**/data/**", "app/src/iosMain/x/data/Repo.kt", true},
	{"**/src/{main,*Main}/**/data/**", "app/src/test/x/data/Repo.kt", false},
	{"**/src/{main,*Main}/**/ui/**/*.kt", "feat/src/main/ui/Screen.kt", true},
	{"**/src/{main,*Main}/**/ui/**/*.kt", "feat/src/main/x/Screen.kt", false},
	{"**/src/main/**/ui/**/*.kt", "a/src/main/b/ui/c/D.kt", true},
	{"**/src/main/**/ui/**/*.kt", "a/src/main/b/uix/D.kt", false},
	{"**/src/*Test/**", "app/src/androidTest/A.kt", true},
	{"**/src/*Test/**", "app/src/main/A.kt", false},
	{"**/res/values*/**", "app/src/main/res/values-de/strings.xml", true},
	{"**/res/values*/**", "app/src/main/res/layout/a.xml", false},
	{"**/gradle/*.versions.toml", "gradle/libs.versions.toml", true},
	{"**/AndroidManifest.xml", "app/src/main/AndroidManifest.xml", true},
	{"**/app/build.gradle.kts", "app/build.gradle.kts", true},
	{"**/app/build.gradle.kts", "lib/build.gradle.kts", false},
	{"docs/**/specs/**", "docs/superpowers/specs/s.md", true},
	{"docs/**/specs/**", "specs/s.md", false},
	{"docs/**/specs/*.md", "docs/superpowers/specs/s.md", true},
	{"docs/**/specs/*.md", "docs/specs/s.md", true},
	{"docs/**/specs/*.md", "docs/specs/a/s.md", false},
	{"docs/**/specs/*.md", "specs/s.md", false},
	{"lib/my_app_web/controllers/user_*", "lib/my_app_web/controllers/user_session.ex", true},
	{"lib/my_app_web/controllers/user_*/**", "lib/my_app_web/controllers/user_x/a.ex", true},
	{"lib/my_app_web/{presence,telemetry,endpoint}.ex", "lib/my_app_web/presence.ex", true},
	{"lib/**/*supervisor*.ex", "lib/demo_app/job_supervisor.ex", true},
	{"lib/**/*supervisor*.ex", "lib/demo_app/jobs.ex", false},
	{"lib/**/workers/**", "lib/demo_app/workers/w.ex", true},
	{"mix.exs", "mix.exs", true},
	{"config/config.exs", "config/config.exs", true},
	{"config/config.exs", "apps/x/config/config.exs", false},
	{"priv/repo/seeds.exs", "priv/repo/seeds.exs", true},
	{"src/**/tests.rs", "src/a/tests.rs", true},
	{"src/**/tests.rs", "src/a/tests.rsx", false},
	{"**/*_test.go", "internal/a/b_test.go", true},
	{"internal/**/*.go", "internal/a.go", true},
	{"internal/**/*.go", "cmd/a.go", false},
	{"/*.go", "main.go", true},
	{"/*.go", "pkg/a.go", false},
	{"/*.go", "a/main.go", false}, // anchored at the root: a flat module's main.go, never a nested one
	{"**/internal/**/*.go", "svc/internal/a/b.go", true},
	{"**/internal/**/*.go", "internal/a.go", true},
	{"**/*{handler,server,middleware,client}*.go", "internal/api/user_handler.go", true},
	{"**/*{handler,server,middleware,client}*.go", "server.go", true},
	{"**/*{handler,server,middleware,client}*.go", "internal/api/user.go", false},
	{"**/{http,api,server,web}/**/*.go", "internal/http/routes.go", true},
	{"**/{http,api,server,web}/**/*.go", "internal/httpx/routes.go", false},
	{"**/proguard-rules.pro", "app/proguard-rules.pro", true},
	{"**/keepRules/*.keep", "app/keepRules/a.keep", true},
}

func TestGlobsAgainstCases(t *testing.T) { check(t, cases) }

type found struct{ where, glob string }

var (
	quoted = regexp.MustCompile(`^\s+-\s+"(.*)"\s*$`)
	bare   = regexp.MustCompile(`^\s+-\s+(\S.*)$`)
	ticked = regexp.MustCompile("`([^`]+)`")
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func frontmatterGlobs(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// a Windows checkout may hold CRLF (autocrlf); the files are read as LF
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) == 0 || lines[0] != "---" {
		return nil
	}
	var out []string
	inPaths := false
	for _, line := range lines[1:] {
		if line == "---" {
			break
		}
		if strings.HasPrefix(line, "paths:") {
			inPaths = true
			continue
		}
		m := quoted.FindStringSubmatch(line)
		if m == nil {
			m = bare.FindStringSubmatch(line)
		}
		if inPaths && m != nil {
			out = append(out, m[1])
		} else if !strings.HasPrefix(line, " ") {
			inPaths = false
		}
	}
	return out
}

func treeGlobs(t *testing.T) []found {
	t.Helper()
	root := repoRoot(t)
	var out []found
	for _, pattern := range []string{"stacks/*/rules/*.md", "stacks/*/modules/*.md", "core/rules/*.md"} {
		// fs.Glob under os.DirFS: the checkout path is never part of the pattern
		rels, err := fs.Glob(os.DirFS(root), pattern)
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(rels)
		for _, rel := range rels {
			for _, g := range frontmatterGlobs(t, filepath.Join(root, filepath.FromSlash(rel))) {
				out = append(out, found{rel, g})
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(root, "core/rules/README.md"))
	if err != nil {
		t.Fatal(err)
	}
	section := strings.SplitN(strings.ReplaceAll(string(data), "\r\n", "\n"), "## Globs per stack", 2)[1]
	section = strings.SplitN(section, "\n## ", 2)[0]
	for _, row := range strings.Split(section, "\n") {
		if strings.HasPrefix(row, "| ") && !strings.HasPrefix(row, "| Stack") && strings.Contains(row, "`") {
			for _, cell := range strings.Split(row, "|")[2:] {
				for _, m := range ticked.FindAllStringSubmatch(cell, -1) {
					out = append(out, found{"core/rules/README.md", m[1]})
				}
			}
		}
	}
	return out
}

var (
	shapeChars = regexp.MustCompile(`[^*?{},/\[\]]+`)
)

// shape is the glob with every literal run replaced by "x" and runs of literal segments as one.
func shape(glob string) string {
	segs := strings.Split(glob, "/")
	for i, s := range segs {
		segs[i] = shapeChars.ReplaceAllString(s, "x")
	}
	var out []string
	for i, s := range segs {
		if s == "x" && i > 0 && segs[i-1] == "x" {
			continue
		}
		out = append(out, s)
	}
	return strings.Join(out, "/")
}

func TestEveryGlobInTreeCompiles(t *testing.T) {
	all := treeGlobs(t)
	if len(all) <= 100 { // the tree's rule files, modules and the core table
		t.Fatalf("only %d globs found in the tree", len(all))
	}
	for _, f := range all {
		if Compile(f.glob).Never() {
			t.Errorf("%s: %q never matches", f.where, f.glob)
		}
	}
}

func TestEveryTreeGlobShapeHasACase(t *testing.T) {
	cased := map[string]bool{}
	for _, c := range cases {
		cased[shape(c.glob)] = true
	}
	missing := map[string]bool{}
	for _, f := range treeGlobs(t) {
		if !cased[shape(f.glob)] {
			missing[shape(f.glob)+"  <- "+f.glob] = true
		}
	}
	for m := range missing {
		t.Errorf("no case for the shape %s", m)
	}
}

// loadsOn reports whether the real frontmatter globs of the tree file rel match path.
func loadsOn(t *testing.T, rel, path string) bool {
	t.Helper()
	var globs []string
	for _, f := range treeGlobs(t) {
		if f.where == rel {
			globs = append(globs, f.glob)
		}
	}
	if len(globs) == 0 {
		t.Fatalf("%s: no paths: globs found", rel)
	}
	return slices.ContainsFunc(globs, func(g string) bool { return Matches(g, path) })
}

func TestTreeFileLoadsOn(t *testing.T) {
	for _, c := range []struct {
		rel, path string
		want      bool
	}{
		{"stacks/go/rules/design.md", "docs/specs/x.md", true},                  // go-design.md on a spec
		{"stacks/go/rules/design.md", "docs/superpowers/plans/x.md", true},      // and on a plan
		{"stacks/go/rules/design.md", "internal/a/a.go", false},                 // never on code
		{"stacks/android/rules/design.md", "docs/specs/x.md", true},             // android-design.md on a spec
		{"stacks/android/rules/design.md", "docs/superpowers/plans/x.md", true}, // and on a plan
		{"stacks/android/rules/design.md", "app/src/main/java/a/A.kt", false},   // never on code
		{"stacks/android/rules/design.md", "internal/a/a.go", false},            // nor on Go code
		{"stacks/go/rules/testing.md", "a_test.go", true},                       // go-testing.md on a root test file
		{"stacks/go/rules/testing.md", "a.go", false},                           // not on code
		{"stacks/go/rules/code.md", "main.go", true},                            // flat module: every code file loads
		{"stacks/go/rules/api.md", "main.go", true},
		{"stacks/go/rules/errors.md", "main.go", true},
		{"stacks/go/rules/concurrency.md", "main.go", true},
		{"stacks/go/rules/security.md", "main.go", true},
		{"stacks/go/rules/commands.md", "main.go", true},
		{"stacks/go/rules/errors.md", "a/main.go", false},        // /*.go is anchored: a nested non-code package misses
		{"stacks/go/rules/errors.md", "svc/internal/x.go", true}, // nested module
		{"stacks/go/rules/modules.md", "main.go", false},         // go.mod only
	} {
		t.Run(c.rel+" "+c.path, func(t *testing.T) {
			if got := loadsOn(t, c.rel, c.path); got != c.want {
				t.Errorf("%s loads on %q = %v, want %v", c.rel, c.path, got, c.want)
			}
		})
	}
}

// coreRow returns the globs of the core file's column in the stack's row of the "Globs per stack"
// table of core/rules/README.md (what fetch-rules delivers).
func coreRow(t *testing.T, stack, file string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "core/rules/README.md"))
	if err != nil {
		t.Fatal(err)
	}
	section := strings.SplitN(strings.ReplaceAll(string(data), "\r\n", "\n"), "## Globs per stack", 2)[1]
	section = strings.SplitN(section, "\n## ", 2)[0]
	col := -1
	for _, row := range strings.Split(section, "\n") {
		cells := strings.Split(row, "|")
		if len(cells) < 3 {
			continue
		}
		name := strings.TrimSpace(cells[1])
		if name == "Stack" {
			col = slices.Index(cells, " `"+file+"` ")
		} else if name == stack && col > 0 {
			var out []string
			for _, m := range ticked.FindAllStringSubmatch(cells[col], -1) {
				out = append(out, m[1])
			}
			return out
		}
	}
	t.Fatalf("core/rules/README.md: no %s row or no %s column", stack, file)
	return nil
}

func TestCoreGoRowLoadsOn(t *testing.T) {
	for _, c := range []struct {
		file, path string
		want       bool
	}{
		{"core-writes.md", "internal/a/a.go", true},
		{"core-writes.md", "cmd/app/main.go", true},
		{"core-writes.md", "svc/internal/x.go", true}, // a nested module
		{"core-writes.md", "svc/cmd/app/main.go", true},
		{"core-writes.md", "main.go", false}, // a flat module needs an override
		{"core-time.md", "svc/internal/x.go", true},
		{"core-time.md", "internal/x.go", true},
		{"core-time.md", "cmd/app/main.go", false},
		{"core-time.md", "main.go", false},
		{"core-input.md", "svc/internal/x.go", true},
		{"core-input.md", "main.go", false},
		{"core-time-tests.md", "a_test.go", true},
		{"core-time-tests.md", "svc/internal/x_test.go", true},
		{"core-time-tests.md", "main.go", false},
	} {
		t.Run(c.file+" "+c.path, func(t *testing.T) {
			globs := coreRow(t, "Go", c.file)
			got := slices.ContainsFunc(globs, func(g string) bool { return Matches(g, c.path) })
			if got != c.want {
				t.Errorf("%s %v on %q = %v, want %v", c.file, globs, c.path, got, c.want)
			}
		})
	}
}
