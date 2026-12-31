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

	"github.com/google/go-cmp/cmp"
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
	m := Compile(glob)                         // used unexpanded: matches nothing
	if m.Match("aaaaaaaaaaa/x") {
		t.Error("an over-limit glob must not expand")
	}
	small := strings.Repeat("{a,b}", 9) + "/x" // 512 expansions, within the limit
	if !Matches(small, "aaaaaaaaa/x") {
		t.Error("512 expansions must expand")
	}
}

func TestBraceNestingDepthIsNotExpanded(t *testing.T) {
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
	{"requirements*.txt", "requirements-dev.txt", true},
	{"requirements*.txt", "requirements.txt", true},
	{"requirements*.txt", "requirements.lock", false},
	{"**/build.gradle*", "app/build.gradle.kts", true},
	{"**/build.gradle*", "build.gradle", true},
	{"**/build.gradle*", "app/settings.gradle", false},
	{"lib/**", "lib", true}, // OQ 59: a trailing "/**" also matches the folder itself
	{"**/src/**/tests.rs", "crates/a/src/x/tests.rs", true},
	{"**/src/**/tests.rs", "crates/a/tests/it.rs", false},
	{"**/src/**/*{client,http,api,fetch,download}*.rs", "src/net/http_client.rs", true},
	{"**/src/**/*{client,http,api,fetch,download}*.rs", "src/net/server.rs", false},
	{"**/src/**/{client,http,api}/**/*.rs", "crates/a/src/api/v1/mod.rs", true},
	{"**/src/**/{client,http,api}/**/*.rs", "crates/a/src/apis/mod.rs", false},
	{"**/src/**/*{updater,autostart,credential,credentials,dirs,keyring,keychain,paths}*.rs", "src/app/self_updater.rs", true},
	{"**/src/**/*{updater,autostart,credential,credentials,dirs,keyring,keychain,paths}*.rs", "src/app/update.rs", false},
	{"**/src/**/{main,app,application,ui,gui,view,views,screen,screens,page,pages,widget,widgets,theme,subscription}.rs", "crates/demo/src/settings/view.rs", true},
	{"**/src/**/{main,app,application,ui,gui,view,views,screen,screens,page,pages,widget,widgets,theme,subscription}.rs", "src/overview.rs", false},
	{"**/src/**/{app,ui,gui,view,views,screen,screens,page,pages,widget,widgets}/**/*.rs", "crates/demo/src/app/settings/rows.rs", true},
	{"**/src/**/{app,ui,gui,view,views,screen,screens,page,pages,widget,widgets}/**/*.rs", "src/apps/rows.rs", false},
	{"**/src/**/{a,b,c,d,e,f,g,h,keyring}/**/*.rs", "src/keyring/linux.rs", true},
	{"**/src/**/{a,b,c,d,e,f,g,h,keyring}/**/*.rs", "src/keyrings/linux.rs", false},
	{"**/src/**/{paths,dirs}.rs", "crates/a/src/x/dirs.rs", true},
	{"**/src/**/{paths,dirs}.rs", "src/user_dirs.rs", false},
	{"apps/*/lib/**", "apps/shop/lib/shop/a.ex", true}, // an Elixir umbrella app (core-structure.md)
	{"apps/*/lib/**", "apps/shop/test/a_test.exs", false},
	{"apps/*/lib/**", "apps/a/b/lib/c.ex", false}, // * is one segment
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
	{"**/src/{main,*Main}/**/{data,domain}/**", "shared/src/androidMain/x/domain/A.kt", true},
	{"**/src/{main,*Main}/**/{data,domain}/**", "core/data/src/main/res/values/strings.xml", false},
	{"**/{data,domain,network,database}/src/{main,*Main}/**/*.kt", "core/network/src/main/kotlin/A.kt", true},
	{"**/{data,domain,network,database}/src/{main,*Main}/**/*.kt", "core/data/src/main/AndroidManifest.xml", false},
	{"**/feature/**/src/{main,*Main}/**/*.kt", "feature/notes/src/main/kotlin/A.kt", true},
	{"**/feature/**/src/{main,*Main}/**/*.kt", "feature/notes/src/main/res/values/strings.xml", false},
	{"**/src/{main,*Main}/**/{auth,login,lock,unlock,vault}/**/*.kt", "app/src/main/kotlin/a/lock/LockGate.kt", true},
	{"**/src/{main,*Main}/**/{auth,login,lock,unlock,vault}/**/*.kt", "app/src/test/kotlin/a/lock/LockGateTest.kt", false},
	{"**/*{Pin,Password,Passphrase,Lock,Unlock,Recovery}{Screen,Route,Dialog,Sheet,ViewModel}.kt", "app/src/main/kotlin/a/settings/ChangePinDialog.kt", true},
	{"**/*{Pin,Password,Passphrase,Lock,Unlock,Recovery}{Screen,Route,Dialog,Sheet,ViewModel}.kt", "app/src/main/kotlin/a/PinnedNotes.kt", false},
	{"**/{model,domain}/src/main/**/*.kt", "core/model/src/main/kotlin/Note.kt", true},
	{"**/{model,domain}/src/main/**/*.kt", "core/model/src/test/kotlin/NoteTest.kt", false},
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
	{"lib/my_app_web/{application,presence,telemetry,endpoint}.ex", "lib/my_app_web/application.ex", true},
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
	{"**/*{Sensor,Position,Location,Compass,Wifi}*.kt", "core/position/src/commonMain/kotlin/a/FloorPositionStore.kt", true},
	{"**/*{Sensor,Position,Location,Compass,Wifi}*.kt", "app/src/main/kotlin/a/Positions.md", false},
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
		{"stacks/go/rules/design.md", "docs/specs/x.md", true},                               // go-design.md on a spec
		{"stacks/go/rules/design.md", "docs/superpowers/plans/x.md", true},                   // and on a plan
		{"stacks/go/rules/design.md", "internal/a/a.go", false},                              // never on code
		{"stacks/android/rules/design.md", "docs/specs/x.md", true},                          // android-design.md on a spec
		{"stacks/android/rules/design.md", "docs/superpowers/plans/x.md", true},              // and on a plan
		{"stacks/android/rules/design.md", "app/src/main/java/a/A.kt", false},                // never on code
		{"stacks/android/rules/design.md", "internal/a/a.go", false},                         // nor on Go code
		{"stacks/android/modules/kmp.md", "core/model/src/main/kotlin/com/x/Note.kt", true},  // a pure module
		{"stacks/android/modules/kmp.md", "core/domain/src/main/kotlin/com/x/Note.kt", true}, // another
		{"stacks/android/modules/kmp.md", "app/src/main/java/com/x/MainActivity.kt", false},  // not the app
		{"stacks/go/rules/testing.md", "a_test.go", true},                                    // go-testing.md on a root test file
		{"stacks/go/rules/testing.md", "a.go", false},                                        // not on code
		{"stacks/go/rules/code.md", "main.go", true},                                         // flat module: every code file loads
		{"stacks/go/rules/api.md", "main.go", true},
		{"stacks/go/rules/errors.md", "main.go", true},
		{"stacks/go/rules/concurrency.md", "main.go", true},
		{"stacks/go/rules/security.md", "main.go", true},
		{"stacks/go/rules/commands.md", "main.go", true},
		{"stacks/go/rules/errors.md", "a/main.go", false},                    // /*.go is anchored: a nested non-code package misses
		{"stacks/go/rules/errors.md", "svc/internal/x.go", true},             // nested module
		{"stacks/go/rules/modules.md", "main.go", false},                     // go.mod only
		{"stacks/rust/rules/design.md", "docs/specs/x.md", true},             // rust-design.md on a spec
		{"stacks/rust/rules/design.md", "docs/superpowers/plans/x.md", true}, // and on a plan
		{"stacks/rust/rules/design.md", "src/lib.rs", false},                 // never on code
		{"stacks/rust/rules/testing.md", "crates/a/tests/it.rs", true},       // a test target of a member
		{"stacks/rust/rules/testing.md", "src/x/tests.rs", true},             // unit tests in their own file
		{"stacks/rust/rules/testing.md", "benches/b.rs", true},
		{"stacks/rust/rules/testing.md", "src/lib.rs", false}, // not on code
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

func TestCoreSupplyGlobs(t *testing.T) {
	for _, stack := range []string{"None", "Elixir", "Go", "Rust", "Android"} {
		t.Run(stack, func(t *testing.T) {
			globs := coreRow(t, stack, "core-supply.md")
			for _, c := range []struct {
				path string
				want bool
			}{
				{".github/workflows/ci.yml", true},
				{"requirements-dev.txt", true},
				{"Cargo.lock", true},
				{"go.mod", true},
				{"mix.lock", true},
				{"svc/go.mod", true},
				{"app/gradle/libs.versions.toml", true},
				{"backend/requirements.txt", true},
				{"web/app/package.json", true},
				{"svc/internal/x/y.go", false},
				{"internal/x/y.go", false},
				{"lib/my_app/a.ex", false},
			} {
				got := slices.ContainsFunc(globs, func(g string) bool { return Matches(g, c.path) })
				if got != c.want {
					t.Errorf("core-supply.md %s: %s loads = %v, want %v", stack, c.path, got, c.want)
				}
			}
		})
	}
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
		{"core-fs.md", "svc/internal/x.go", true},
		{"core-fs.md", "svc/cmd/app/main.go", true},
		{"core-fs.md", "main.go", false},
		{"core-input.md", "svc/internal/x.go", true},
		{"core-input.md", "main.go", false},
		{"core-structure.md", "main.go", true}, // a flat module loads it without an override
		{"core-structure.md", "internal/a/b.go", true},
		{"core-structure.md", "cmd/x/main.go", true},
		{"core-structure.md", "svc/pkg/x/y.go", true},
		{"core-structure.md", "auth/x.go", false}, // reached through [code] go
		{"core-supply.md", "go.mod", true},
		{"core-supply.md", "svc/go.mod", true},
		{"core-supply.md", "internal/a/b.go", false},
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

func TestCoreRustRowLoadsOn(t *testing.T) {
	code := []string{"core-writes.md", "core-time.md", "core-input.md", "core-fs.md", "core-structure.md"}
	for _, c := range []struct {
		path string
		want []string // the core files with a Rust column of code globs that load on path
	}{
		{"src/lib.rs", code},
		{"crates/a/src/x/y.rs", code}, // a workspace member
		{"crates/a/tests/it.rs", []string{"core-time-tests.md", "core-input.md"}},
		{"src/x/tests.rs", []string{"core-writes.md", "core-time.md", "core-time-tests.md", "core-input.md", "core-fs.md", "core-structure.md"}},
		{"build.rs", nil},
		{"benches/b.rs", nil},
		{"examples/x.rs", nil},
		{"src/notes.md", nil}, // only Rust files
	} {
		t.Run(c.path, func(t *testing.T) {
			var got []string
			for _, file := range []string{"core-writes.md", "core-time.md", "core-time-tests.md", "core-input.md", "core-fs.md", "core-structure.md"} {
				if slices.ContainsFunc(coreRow(t, "Rust", file), func(g string) bool { return Matches(g, c.path) }) {
					got = append(got, file)
				}
			}
			if diff := cmp.Diff(c.want, got); diff != "" {
				t.Errorf("core files of the Rust row on %q (-want +got):\n%s", c.path, diff)
			}
		})
	}
}

// TestCoreStructureElixir: core-structure.md names no app, so an Elixir umbrella loads it on
// apps/*/lib/** through both the delivered row and the playbook frontmatter, with no override.
func TestCoreStructureElixir(t *testing.T) {
	for _, c := range []struct {
		path string
		want bool
	}{
		{"lib/my_app/accounts.ex", true},
		{"lib/my_app_web/live/page_live.ex", true},
		{"apps/shop/lib/shop/orders.ex", true}, // an umbrella app
		{"apps/shop_web/lib/shop_web/live/page_live.ex", true},
		{"apps/shop/test/shop/orders_test.exs", false},
		{"test/my_app/accounts_test.exs", false},
	} {
		t.Run(c.path, func(t *testing.T) {
			globs := coreRow(t, "Elixir", "core-structure.md")
			if got := slices.ContainsFunc(globs, func(g string) bool { return Matches(g, c.path) }); got != c.want {
				t.Errorf("README Elixir row %v on %q = %v, want %v", globs, c.path, got, c.want)
			}
			if got := loadsOn(t, "core/rules/core-structure.md", c.path); got != c.want {
				t.Errorf("core-structure.md frontmatter on %q = %v, want %v", c.path, got, c.want)
			}
		})
	}
}

// alternatives is "{p0,p1,...,p<n-1>}".
func alternatives(prefix string, n int) string {
	alts := make([]string, n)
	for i := range alts {
		alts[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return "{" + strings.Join(alts, ",") + "}"
}

func TestCompileRuleSharesTheExpansionBudget(t *testing.T) {
	g1 := "lib/" + alternatives("a", 600) + ".ex"
	g2 := "test/" + alternatives("b", 600) + ".ex"
	ms := CompileRule([]string{g1, g2})
	if len(ms) != 2 || !ms[0].Match("lib/a5.ex") {
		t.Fatalf("the first glob is not expanded: %d matchers", len(ms))
	}
	if ms[1].Match("test/b5.ex") || !ms[1].Never() {
		t.Error("the second glob is expanded past the rule's budget, or matches something")
	}
	if !Compile(g2).Match("test/b5.ex") {
		t.Error("Compile of the second glob alone is not expanded")
	}
	for _, c := range []struct {
		name  string
		globs []string
		path  string
	}{
		{"plain", []string{"lib/**", "*.md", "/mix.exs"}, "lib/a.ex"},
		{"plain at depth", []string{"lib/**", "*.md", "/mix.exs"}, "docs/x.md"},
		{"plain anchored", []string{"lib/**", "*.md", "/mix.exs"}, "mix.exs"},
		{"brace under the budget", []string{"lib/*.{ex,exs}", "test/**"}, "lib/a.exs"},
		{"no match", []string{"lib/*.{ex,exs}", "test/**"}, "src/a.ex"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ms := CompileRule(c.globs)
			for i, g := range c.globs {
				if got, want := ms[i].Match(c.path), Compile(g).Match(c.path); got != want {
					t.Errorf("%s on %s: CompileRule %v, Compile %v", g, c.path, got, want)
				}
			}
		})
	}
}

func TestCompileRuleBoundsTheExpansionWork(t *testing.T) {
	digits := alternatives("", 10)
	rule := make([]string, 50)
	for i := range rule {
		rule[i] = fmt.Sprintf("work%02d/%s%s%s.ex", i, digits, digits, digits) // 1000 patterns each
	}
	var n int
	ms := compileRule(rule, &n)
	if n > MaxExpansions {
		t.Errorf("%d patterns expanded for one rule, budget %d", n, MaxExpansions)
	}
	if !ms[0].Match("work00/123.ex") {
		t.Error("the first glob is not expanded")
	}
	for i := 1; i < len(rule); i++ {
		if !ms[i].Never() {
			t.Errorf("glob %d is over the budget and matches something", i+1)
		}
	}
}

func TestCompileRulePlainGlobsAfterTheBudget(t *testing.T) {
	ms := CompileRule([]string{"x/" + alternatives("c", MaxExpansions) + ".ex", "README.md", "{d,e}/f.ex"})
	if !ms[0].Match("x/c7.ex") || !ms[1].Match("README.md") {
		t.Error("the budget-filling glob or the plain glob after it does not match")
	}
	if ms[2].Match("d/f.ex") {
		t.Error("a brace glob after the budget is expanded")
	}
}

func TestCompileRuleSharesTheByteBudget(t *testing.T) {
	tail := "/" + strings.Repeat("y", 8000) // 600 patterns of ~8 KB are over MaxExpansionBytes, 400 are not
	big := alternatives("a", 600) + tail
	if ms := CompileRule([]string{big}); ms[0].Match("a5" + tail) {
		t.Error("a glob over the byte budget is expanded")
	}
	fits := alternatives("b", 400) + tail
	ms := CompileRule([]string{fits, alternatives("c", 200) + tail})
	if !ms[0].Match("b5"+tail) || ms[1].Match("c5"+tail) {
		t.Error("the byte budget is not shared by the rule's globs")
	}
}

// closingBraceOracle is the per-brace scan firstGroup replaced: the "}" closing the "{" at start
// when the group has a top-level comma, else -1.
func closingBraceOracle(glob []rune, start int) int {
	depth, comma := 0, false
	for i := start; i < len(glob); i++ {
		switch glob[i] {
		case '\\':
			i++
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				if comma {
					return i
				}
				return -1
			}
		case ',':
			if depth == 1 {
				comma = true
			}
		}
	}
	return -1
}

// randomGlobs are the globs of length 0 to 13 over the brace syntax, from a fixed seed.
func randomGlobs(n int) []string {
	const alphabet = "{},\\ab/é"
	runes := []rune(alphabet)
	seed := uint64(1)
	next := func() int {
		seed = seed*6364136223846793005 + 1442695040888963407
		return int(seed >> 33)
	}
	out := make([]string, n)
	for i := range out {
		b := make([]rune, next()%14)
		for j := range b {
			b[j] = runes[next()%len(runes)]
		}
		out[i] = string(b)
	}
	return out
}

func TestFirstGroupIsTheFirstBraceThatCloses(t *testing.T) {
	for _, g := range randomGlobs(20000) {
		glob := []rune(g)
		wantOpen, wantClose := -1, -1
		for i := 0; i < len(glob) && wantOpen < 0; i++ {
			switch glob[i] {
			case '\\':
				i++
			case '{':
				if c := closingBraceOracle(glob, i); c >= 0 {
					wantOpen, wantClose = i, c
				}
			}
		}
		if open, closeAt := firstGroup(glob); open != wantOpen || closeAt != wantClose {
			t.Fatalf("firstGroup(%q) = %d, %d, want %d, %d", g, open, closeAt, wantOpen, wantClose)
		}
	}
}

func TestSizeIsWhatTheExpansionBuilds(t *testing.T) {
	for _, g := range append(randomGlobs(20000), "{a,b}{c,{d,e}}/x{,é}", "lib/*.{ex,exs}") {
		need, ok := size([]rune(g), 0)
		if !ok {
			t.Fatalf("size(%q) failed", g)
		}
		out, used, ok := expandN([]rune(g), 0, full, nil)
		if !ok {
			t.Fatalf("expandN(%q) failed", g)
		}
		bytes := 0
		for _, p := range out {
			bytes += len(string(p))
		}
		if need != used || need.patterns != len(out) || need.bytes != bytes {
			t.Fatalf("%q: size %v, expandN used %v, built %d patterns of %d bytes", g, need, used, len(out), bytes)
		}
	}
}

func TestCompileRuleBuildsNothingThatDoesNotFit(t *testing.T) {
	g := strings.Repeat("{a,b,c}", 7) // 2187 patterns
	rule := make([]string, 200)
	for i := range rule {
		rule[i] = fmt.Sprintf("nofit%03d/%s", i, g)
	}
	var n int
	ms := compileRule(rule, &n)
	if n != 0 {
		t.Errorf("%d patterns built for globs over the budget", n)
	}
	if !ms[7].Never() {
		t.Error("a glob over the budget matches something")
	}
	unclosed := "a" + strings.Repeat("{", 60000)
	if ms := CompileRule([]string{unclosed}); !ms[0].Match(unclosed) {
		t.Error("a glob of unclosed braces is not matched literally")
	}
}

func TestSizeAtItsBounds(t *testing.T) {
	deep := strings.Repeat("{a,", maxExpandDepth+1) + "b" + strings.Repeat("}", maxExpandDepth+1)
	if _, ok := size([]rune(deep), 0); ok {
		t.Error("size of a nesting past maxExpandDepth is ok")
	}
	if _, _, ok := expandN([]rune(deep), 0, full, nil); ok {
		t.Error("expandN of a nesting past maxExpandDepth is ok")
	}
	wide := strings.Repeat("{a,b}", 11) // 2048 patterns
	if need, ok := size([]rune(wide), 0); !ok || need.patterns != over.patterns {
		t.Errorf("size(%q) = %v, %v, want the patterns saturated at %d", wide, need, ok, over.patterns)
	}
	if _, _, ok := expandN([]rune(wide), 0, full, nil); ok {
		t.Error("expandN of 2048 patterns fits the budget")
	}
}

// Claude Code bounds only patterns with braces: a glob without a brace group that is over the
// byte bound by itself still matches as written.
func TestLongGlobWithoutBracesMatches(t *testing.T) {
	long := strings.Repeat("a", MaxExpansionBytes+1)
	if !Compile(long).Match(long) {
		t.Errorf("Compile of a %d-byte glob without braces does not match its own path", len(long))
	}
	if !CompileRule([]string{long})[0].Match(long) {
		t.Errorf("CompileRule of a %d-byte glob without braces does not match its own path", len(long))
	}
}

// Claude Code: a pattern over the budget is used unexpanded "and its literal braces match no
// files", so no path matches it, not even one that holds the braces.
func TestUnexpandedGlobMatchesNothing(t *testing.T) {
	over := alternatives("a", MaxExpansions+1)
	spent := alternatives("b", MaxExpansions)
	deep := strings.Repeat("{a,", maxExpandDepth+1) + "x" + strings.Repeat("}", maxExpandDepth+1)
	for _, c := range []struct {
		name, glob, path string
		m                func(glob string) Matcher
	}{
		{"over the budget", "x/" + over, "x/" + over, Compile},
		{"over the budget with escaped braces", `x\{y\}/` + over, "x{y}/" + over, Compile},
		{"nested past the depth bound", deep, deep, Compile},
		{"over what the rule has left", "x/{c,d}", "x/{c,d}", func(g string) Matcher { return CompileRule([]string{spent, g})[1] }},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.m(c.glob).Match(c.path) {
				t.Errorf("an unexpanded glob matches the path holding its braces")
			}
		})
	}
}
