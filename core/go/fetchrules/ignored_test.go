package fetchrules

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/google/go-cmp/cmp"
)

func initRepo(t *testing.T, gitignore string) string {
	t.Helper()
	gitEnvForTest(t)
	root := t.TempDir()
	mustGit(t, root, "init", "-q")
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(gitignore), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestIgnoredPathsClaudeStar(t *testing.T) {
	root := initRepo(t, ".claude/*\n!.claude/settings.json\n")
	in := []string{".claude/rules/go-code.md", ".claude/settings.json", "README.md"}
	got := IgnoredPaths(t.Context(), root, in)
	if want := []string{".claude/rules/go-code.md"}; !cmp.Equal(got, want) {
		t.Errorf("IgnoredPaths(%q) = %q, want %q", in, got, want)
	}
}

func TestIgnoredPathsOnlySomeMatch(t *testing.T) {
	root := initRepo(t, ".claude/rules/go-*.md\n")
	in := []string{".claude/rules/core-time.md", ".claude/rules/go-a.md", ".claude/rules/go-b.md"}
	got := IgnoredPaths(t.Context(), root, in)
	if want := []string{".claude/rules/go-a.md", ".claude/rules/go-b.md"}; !cmp.Equal(got, want) {
		t.Errorf("IgnoredPaths(%q) = %q, want %q", in, got, want)
	}
}

func TestIgnoredPathsTrackedIsNotIgnored(t *testing.T) {
	root := initRepo(t, ".claude/*\n")
	rule := filepath.Join(root, ".claude", "rules", "a.md")
	if err := os.MkdirAll(filepath.Dir(rule), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rule, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, root, "add", "-f", ".claude/rules/a.md")
	if got := IgnoredPaths(t.Context(), root, []string{".claude/rules/a.md"}); len(got) != 0 {
		t.Errorf("a tracked file is delivered: got %q", got)
	}
}

func TestIgnoredPathsNoGit(t *testing.T) {
	gitEnvForTest(t)
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(t.TempDir()))
	dir := t.TempDir()
	if got := IgnoredPaths(t.Context(), dir, []string{".claude/rules/a.md"}); got != nil {
		t.Errorf("IgnoredPaths(%s, outside Git) = %q, want nil", dir, got)
	}
}

func TestFetchRulesWarnsIgnored(t *testing.T) {
	root := initRepo(t, ".claude/*\n!.claude/settings.json\n")
	files := []string{".claude/rules/go-code.md", ".claude/rules/glob-table.json"}
	var buf bytes.Buffer
	warnIgnored(t.Context(), root, files, &buf)
	want := "fetch-rules: warning: git ignores 2 generated file(s) (.claude/rules/go-code.md); colleagues will not get them: " + UnignoreAdvice + "\n"
	if buf.String() != want {
		t.Errorf("warning = %q, want %q", buf.String(), want)
	}
	buf.Reset()
	warnIgnored(t.Context(), root, []string{"README.md"}, &buf)
	if buf.Len() != 0 {
		t.Errorf("no ignored file: warning %q", buf.String())
	}
}

// TestUnignoreAdviceWorks applies the advice to each form of the ignoring line and asks real git.
func TestUnignoreAdviceWorks(t *testing.T) {
	rules := []string{".claude/rules/go-code.md", ".claude/rules/glob-table.json"}
	for _, tc := range []struct{ name, ignore, fixed string }{
		{"folder with slash", ".claude/\n", ".claude/*\n!.claude/rules/\n"},
		{"folder without slash", ".claude\n", ".claude/*\n!.claude/rules/\n"},
		{"contents", ".claude/*\n!.claude/settings.json\n", ".claude/*\n!.claude/settings.json\n!.claude/rules/\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := initRepo(t, tc.ignore)
			if got := IgnoredPaths(t.Context(), root, rules); !cmp.Equal(got, rules) {
				t.Fatalf("before the advice: ignored %q, want %q", got, rules)
			}
			if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(tc.fixed), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := IgnoredPaths(t.Context(), root, rules); len(got) != 0 {
				t.Errorf("after the advice (%q): still ignored %q", tc.fixed, got)
			}
		})
	}
}

// TestRunWarnsWhenRulesAreIgnored runs the CLI path in a Git repo that ignores the rules folder.
func TestRunWarnsWhenRulesAreIgnored(t *testing.T) {
	repo, _ := playbook(t)
	cacheEnv(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	root := initRepo(t, ".claude/*\n!.claude/settings.json\n")
	writeCfg(t, root, "repo = "+pycompat.JSONString(repo)+"\nref = \"v1\"\nstacks = [\"android\"]\n[modules]\nandroid = [\"room\"]\n")
	code, out, errs := runMain(t, root)
	want := "fetch-rules: warning: git ignores 6 generated file(s) (.claude/rules/core-input.md); colleagues will not get them: " + UnignoreAdvice + "\n"
	if code != 0 || out != "rules: wrote 6 files\n" || errs != want {
		t.Fatalf("write: %d %q %q, want stderr %q", code, out, errs, want)
	}
	written, err := os.ReadFile(filepath.Join(root, ".claude", "rules", "android-b.md"))
	if err != nil || !strings.HasPrefix(string(written), "<!-- GENERATED v1") {
		t.Errorf("rules not written unchanged: %q %v", written, err)
	}
	// check mode writes nothing and warns of nothing
	if code, out, errs := runMain(t, root, "--check"); code != 0 || out != "rules: generated files are up to date\n" || errs != "" {
		t.Errorf("check: %d %q %q", code, out, errs)
	}
	// not ignored: no warning
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runMain(t, root); code != 0 || errs != "" {
		t.Errorf("not ignored: %d %q", code, errs)
	}
}

// A glob of the config that matches no file of the project scopes a rule to nothing: a typo or a
// moved folder. The run tells it and goes on; outside Git nothing is known.
func TestFetchRulesWarnsAboutGlobsWithoutAFile(t *testing.T) {
	repo, sha := codePlaybook(t, true, true)
	cacheEnv(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	root := initRepo(t, "/gen/\n")
	for _, name := range []string{"api/a.go", "new file.go", "gen/g.go"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte("package a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustGit(t, root, "add", "api")
	writeCfg(t, root, "repo = "+pycompat.JSONString(repo)+"\nref = \""+sha+"\"\nstacks = [\"go\"]\n"+
		"[code]\ngo = [\"api/**/*.go\", \"atuh/**/*.go\"]\n"+
		"[overrides.\"go-style.md\"]\npaths = [\"/*.go\", \"apy/**\", \"gen/**\", \"{api,x}/*.go\"]\n")
	const want = "fetch-rules: warning: no file of the project matches these globs of buenzli.toml, so they load no rule: " +
		"[code] go \"atuh/**/*.go\", [overrides.\"go-style.md\"] \"apy/**\", [overrides.\"go-style.md\"] \"gen/**\"\n"
	for _, args := range [][]string{nil, {"--check"}} {
		code, _, errs := runMain(t, root, args...)
		if code != 0 || errs != want {
			t.Errorf("%v: %d, stderr mismatch (-want +got):\n%s", args, code, cmp.Diff(want, errs))
		}
	}
}

// A glob into a submodule matches its files, though git lists the submodule as one entry.
func TestFetchRulesKnowsTheFilesOfASubmodule(t *testing.T) {
	repo, sha := codePlaybook(t, true, true)
	cacheEnv(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	lib := initRepo(t, "")
	if err := os.WriteFile(filepath.Join(lib, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, lib, "add", "a.go")
	mustGit(t, lib, "commit", "-q", "-m", "a")
	root := initRepo(t, "")
	mustGit(t, root, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", lib, "sub")
	writeCfg(t, root, "repo = "+pycompat.JSONString(repo)+"\nref = \""+sha+"\"\nstacks = [\"go\"]\n[code]\ngo = [\"sub/*.go\"]\n")
	if code, _, errs := runMain(t, root); code != 0 || errs != "" {
		t.Errorf("%d, stderr %q, want none", code, errs)
	}
}
