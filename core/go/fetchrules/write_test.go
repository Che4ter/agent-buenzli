package fetchrules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/google/go-cmp/cmp"
)

func TestOutputName(t *testing.T) {
	for rel, want := range map[string]string{
		"core/rules/core-time.md":         "core-time.md",
		"stacks/android/rules/testing.md": "android-testing.md",
		"stacks/android/modules/room.md":  "android-room.md",
		"stacks/elixir/rules/liveview.md": "liveview.md",
		"stacks/elixir/modules/oban.md":   "oban.md",
		"core/rules/README.md":            "",
		"core/rules/notes.md":             "",
		"stacks/android/rules/README.md":  "",
		"stacks/android/rules/x.txt":      "",
		"stacks/android/other/x.md":       "",
		"stacks/android/rules/sub/x.md":   "",
		"core/process/core-x.md":          "",
	} {
		t.Run(rel, func(t *testing.T) {
			got, ok := OutputName(rel)
			if got != want || ok != (want != "") {
				t.Errorf("OutputName(%q) = %q, %v; want %q", rel, got, ok, want)
			}
		})
	}
}

func TestParseHeader(t *testing.T) {
	const h = "<!-- GENERATED v1 by core/scripts/fetch-rules; do not edit. x. Sources, in order:\n  a b c\n-->\n"
	for _, c := range []struct {
		name, text, gen string
		ok              bool
		err             string
	}{
		{"at byte zero", h + "body\n", generator, true, ""},
		{"after frontmatter", "---\npaths:\n  - \"x\"\n---\n" + h, generator, true, ""},
		{"other generator", "<!-- GENERATED v1 by mix buenzli.rules_sync; y\n-->\n", "mix buenzli.rules_sync", true, ""},
		{"leading blank line is hand-written", "\n" + h, "", false, ""},
		{"not a header", "# Title\n", "", false, ""},
		{"no semicolon", "<!-- GENERATED v1 by core/scripts/fetch-rules\n-->\n", "", false, ""},
		{"empty generator", "<!-- GENERATED v1 by ;\n", "", false, ""},
		{"later closing line does not end the frontmatter", "---\npaths:\n  - \"x/**\"\n---\n# Mine\n\n---\n" + h, "", false, ""},
		{"unclosed frontmatter", "---\n" + h, "", false, ""},
		{"unknown version", "<!-- GENERATED v2 by core/scripts/fetch-rules; x\n-->\n", "", false, "unknown generated-header version v2"},
		{"version with leading zero is v1", "<!-- GENERATED v01 by core/scripts/fetch-rules; x\n-->\n", generator, true, ""},
		{"version zero", "<!-- GENERATED v000 by core/scripts/fetch-rules; x\n-->\n", "", false, "unknown generated-header version v0"},
		{"empty frontmatter", "---\n---\n" + h, generator, true, ""},
		{"header needs no newline", "<!-- GENERATED v1 by a; b", "a", true, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			gen, ok, err := parseHeader(c.text)
			if c.err != "" {
				if err == nil || err.Error() != c.err {
					t.Errorf("%s: error %v, want %q", c.name, err, c.err)
				}
				return
			}
			if err != nil || gen != c.gen || ok != c.ok {
				t.Errorf("%s: got %q %v %v, want %q %v", c.name, gen, ok, err, c.gen, c.ok)
			}
		})
	}
}

func TestHeaderAndFrontmatterBytes(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	want := "<!-- GENERATED v1 by core/scripts/fetch-rules; do not edit. Edit the playbook, or override paths in buenzli.toml. Sources, in order:\n" +
		"  agent-buenzli " + sha + " stacks/android/rules/testing.md\n-->"
	if got := header(sha, "stacks/android/rules/testing.md"); got != want {
		t.Errorf("header\n got %q\nwant %q", got, want)
	}
	if got := frontmatter(nil); got != "" {
		t.Errorf("empty paths: %q", got)
	}
	got := frontmatter([]string{"a/**", "q/é\"\\\n"})
	if want := "---\npaths:\n  - \"a/**\"\n  - \"q/é\\\"\\\\\\n\"\n---\n"; got != want {
		t.Errorf("frontmatter %q, want %q", got, want)
	}
}

func TestSplitFrontmatter(t *testing.T) {
	paths, _, body, err := splitFrontmatter("---\ntags:\n  - not-a-glob\npaths:\n  - \"**/src/test/**\"\n# note\n  - 'x/**'\n  - y/**\n  - \"bad\\q\"\nother:\n  - nope\n---\n# Testing\n")
	if err != nil || body != "# Testing\n" {
		t.Errorf("splitFrontmatter(...) body %q, error %v, want %q and no error", body, err, "# Testing\n")
	}
	if diff := cmp.Diff([]string{"**/src/test/**", "x/**", "y/**", `"bad\q"`}, paths); diff != "" {
		t.Errorf("splitFrontmatter(...) paths mismatch (-want +got):\n%s", diff)
	}
	if paths, _, body, err := splitFrontmatter("---\npaths: []\n---\nb\n"); err != nil || len(paths) != 0 || body != "b\n" {
		t.Errorf("empty list: %q %q %v", paths, body, err)
	}
	if _, _, _, err := splitFrontmatter("---\npaths: [\"a\"]\n---\nb\n"); err == nil || !strings.Contains(err.Error(), "must be a block list") {
		t.Errorf("flow list: %v", err)
	}
	if paths, _, body, err := splitFrontmatter("no frontmatter\n"); err != nil || paths != nil || body != "no frontmatter\n" {
		t.Errorf("none: %q %q %v", paths, body, err)
	}
	if paths, _, body, _ := splitFrontmatter("---\npaths:\n  - a\n"); paths != nil || !strings.HasPrefix(body, "---\n") {
		t.Errorf("unclosed: %q %q", paths, body)
	}
}

func TestGlobTableBytesAreThoseOfZeroFour(t *testing.T) {
	foreign, _ := parseJSON([]byte(`{"other.md": ["lib/**", 1, 1.5, 1e22, {"b": null, "a": [true, "é "]}, []], "z.md": [], "skip": "x"}`))
	obj := foreign.(*jsonObject)
	// indent 2, no ASCII escaping, a trailing newline, own entries first, foreign ones after
	got := tableJSON([]tableEntry{{"core-time.md", []string{"a/**", "b/é"}}}, &jsonObject{
		keys: []string{"other.md", "z.md"}, vals: map[string]any{"other.md": obj.vals["other.md"], "z.md": obj.vals["z.md"]},
	})
	want := "{\n  \"core-time.md\": [\n    \"a/**\",\n    \"b/é\"\n  ],\n  \"other.md\": [\n    \"lib/**\",\n    1,\n    1.5,\n    1e+22,\n    {\n      \"b\": null,\n      \"a\": [\n        true,\n        \"é \"\n      ]\n    },\n    []\n  ],\n  \"z.md\": []\n}\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := tableJSON(nil, nil); got != "{}\n" {
		t.Errorf("empty table %q", got)
	}
}

func TestParseJSONRefusesMalformedDocuments(t *testing.T) {
	for _, bad := range []string{"", "{", `{"a": 1} x`, "\ufeff{}", `{"a": 1,}`, "\xff"} {
		t.Run(fmt.Sprintf("%q", bad), func(t *testing.T) {
			if _, ok := parseJSON([]byte(bad)); ok {
				t.Errorf("accepted %q", bad)
			}
		})
	}
	if _, ok := parseJSON([]byte(" {\"a\": 1}\n")); !ok {
		t.Error("white space around a value is fine")
	}
}

func TestSameComparesTheGlobTableWithoutKeyOrder(t *testing.T) {
	if !same(".claude/rules/glob-table.json", `{"b": ["x"], "a": ["y"]}`, `{"a": ["y"], "b": ["x"]}`) {
		t.Error("key order must not count")
	}
	if same(".claude/rules/glob-table.json", `{"a": ["y"]}`, `{"a": ["z"]}`) || same(".claude/rules/glob-table.json", `{`, `{}`) {
		t.Error("a changed or broken table is a difference")
	}
	if same(".claude/rules/core-x.md", "a", "b") || !same(".claude/rules/core-x.md", "a", "a") {
		t.Error("rule files compare as text")
	}
	if !same("glob-table.json", `{"a": [1]}`, `{"a": [1.0]}`) {
		t.Error("1 and 1.0 are equal JSON numbers")
	}
}

func TestWriteFileReplacesALinkNeverFollowsIt(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "sub", "x.md")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, target); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(target, "new\n"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(outside); string(data) != "keep\n" {
		t.Errorf("written through the link: %q", data)
	}
	if fi, err := os.Lstat(target); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Errorf("the link must be replaced by a file: %v %v", fi, err)
	}
	if data, _ := os.ReadFile(target); string(data) != "new\n" {
		t.Errorf("got %q", data)
	}
}

func TestWriteFileLeavesNoTempFileOnFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "d.md")
	if err := os.MkdirAll(filepath.Join(target, "inner"), 0o755); err != nil { // a non-empty folder cannot be replaced
		t.Fatal(err)
	}
	if err := writeFile(target, "x"); err == nil {
		t.Fatal("replacing a folder must fail")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temp file left behind: %v", entries)
	}
}

func TestGeneratorOfIgnoresWhatIsNotGenerated(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string]string{
		"mine.md":  "# mine\n",
		"crlf.md":  "<!-- GENERATED v1 by core/scripts/fetch-rules; x\r\n-->\r\n",
		"bad.md":   "\xff\xfe",
		"newer.md": "<!-- GENERATED v2 by core/scripts/fetch-rules; x\n-->\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{"mine.md": "", "crlf.md": generator, "bad.md": "", "missing.md": ""} {
		t.Run(name, func(t *testing.T) {
			if gen, err := generatorOf(filepath.Join(dir, name)); err != nil || gen != want {
				t.Errorf("%s: %q %v", name, gen, err)
			}
		})
	}
	if _, err := generatorOf(filepath.Join(dir, "newer.md")); err == nil || !strings.Contains(err.Error(), "unknown generated-header version v2; this script knows v1") {
		t.Errorf("newer: %v", err)
	}
	if _, err := generatorOf(dir); err != nil { // a folder is unreadable, so hand-written
		t.Errorf("dir: %v", err)
	}
}

var playbookFiles = map[string]string{
	"core/rules/README.md":            "# core/rules\n\n## Globs per stack\n\n| Stack | `core-time.md` | `core-input.md` |\n|---|---|---|\n| Android | `**/domain/**` | `**/data/**`, `**/src/test/**` |\n| Elixir | `lib/my_app/**` | `lib/my_app/**`, `test/**` |\n\n## Other\n",
	"core/rules/core-time.md":         "---\npaths:\n  - \"lib/my_app/**\"\n---\n# Time\n",
	"core/rules/core-input.md":        "# Input\n",
	"stacks/android/rules/README.md":  "# guide\n",
	"stacks/android/rules/b-c.md":     "---\npaths:\n  - \"**/src/test/**\"\n---\n<!-- c -->\n\n# BC\n",
	"stacks/android/rules/b.md":       "# B\n",
	"stacks/android/modules/room.md":  "---\npaths:\n  - \"**/db/**\"\n---\n# Room\n",
	"stacks/android/modules/extra.md": "# Extra\n",
}

// playbook builds a committed playbook fixture and returns its folder and HEAD sha.
func playbook(t *testing.T) (string, string) {
	t.Helper()
	return playbookOf(t, playbookFiles)
}

// playbookOf is playbook for the given files.
func playbookOf(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	gitEnvForTest(t)
	repo := filepath.Join(t.TempDir(), "pb")
	for rel, text := range files {
		p := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustGit(t, repo, "init", "-q", "-b", "main")
	mustGit(t, repo, "add", "-A")
	mustGit(t, repo, "commit", "-q", "-m", "fixture")
	mustGit(t, repo, "tag", "v1")
	return repo, mustGit(t, repo, "rev-parse", "HEAD")
}

// runMain runs fetch-rules on root with the stub umbrella reader.
func runMain(t *testing.T, root string, args ...string) (int, string, string) {
	t.Helper()
	return runMainWith(t, Options{UmbrellaReader: stubReader}, root, args...)
}

// runMainWith is runMain with the stack parts o.
func runMainWith(t *testing.T, o Options, root string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := o.Main(t.Context(), append(append([]string(nil), args...), "--root", root), &out, &errb)
	return code, out.String(), errb.String()
}

func TestRunWritesChecksAndPrunes(t *testing.T) {
	repo, sha := playbook(t)
	cacheEnv(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	root := t.TempDir()
	writeCfg(t, root, "repo = "+pycompat.JSONString(repo)+"\nref = \"v1\"\nstacks = [\"android\"]\n[modules]\nandroid = [\"room\"]\n")
	code, out, errs := runMain(t, root)
	if code != 0 || out != "rules: wrote 6 files\n" || errs != "" {
		t.Fatalf("write: %d %q %q", code, out, errs)
	}
	rules := filepath.Join(root, ".claude", "rules")
	hdr := func(rel string) string { return header(sha, rel) }
	for name, want := range map[string]string{
		"core-time.md":    "---\npaths:\n  - \"**/domain/**\"\n---\n" + hdr("core/rules/core-time.md") + "\n\n# Time\n",
		"core-input.md":   "---\npaths:\n  - \"**/data/**\"\n  - \"**/src/test/**\"\n---\n" + hdr("core/rules/core-input.md") + "\n\n# Input\n",
		"android-b-c.md":  "---\npaths:\n  - \"**/src/test/**\"\n---\n" + hdr("stacks/android/rules/b-c.md") + "\n\n<!-- c -->\n\n# BC\n",
		"android-b.md":    hdr("stacks/android/rules/b.md") + "\n\n# B\n",
		"android-room.md": "---\npaths:\n  - \"**/db/**\"\n---\n" + hdr("stacks/android/modules/room.md") + "\n\n# Room\n",
		"glob-table.json": "{\n  \"core-input.md\": [\n    \"**/data/**\",\n    \"**/src/test/**\"\n  ],\n  \"core-time.md\": [\n    \"**/domain/**\"\n  ],\n  \"android-b-c.md\": [\n    \"**/src/test/**\"\n  ],\n  \"android-room.md\": [\n    \"**/db/**\"\n  ]\n}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := os.ReadFile(filepath.Join(rules, name)); err != nil || string(got) != want {
				t.Errorf("%s\n got %q\nwant %q (%v)", name, got, want, err)
			}
		})
	}
	if entries, _ := os.ReadDir(rules); len(entries) != 6 { // android-b.md sorts before android-b-c.md only by the name without .md
		t.Errorf("%d files", len(entries))
	}
	if code, out, _ := runMain(t, root, "--check"); code != 0 || out != "rules: generated files are up to date\n" {
		t.Errorf("check: %d %q", code, out)
	}
	// drift: changed, missing, extra
	if err := os.WriteFile(filepath.Join(rules, "android-b.md"), []byte(hdr("stacks/android/rules/b.md")+"\n\nedited\n"), 0o644); err != nil { // an edited body under the own header: drift
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(rules, "core-time.md")); err != nil {
		t.Fatal(err)
	}
	extra := "<!-- GENERATED v1 by core/scripts/fetch-rules; x. Sources, in order:\n  a b c\n-->\n"
	if err := os.WriteFile(filepath.Join(rules, "android-old.md"), []byte(extra), 0o644); err != nil {
		t.Fatal(err)
	}
	wantDrift := "rules: .claude/rules/android-b.md is changed\nrules: .claude/rules/core-time.md is missing\nrules: .claude/rules/android-old.md is extra\nRun `buenzli fetch-rules` to regenerate.\n"
	code, out, _ = runMain(t, root, "--check")
	if code != 1 || out != wantDrift {
		t.Errorf("drift: %d %q", code, out)
	}
	code, out, errs = runMain(t, root)
	if code != 0 || out != "rules: wrote 6 files\n" || errs != "fetch-rules: deleted .claude/rules/android-old.md (generated by this script, no longer configured)\n" {
		t.Errorf("prune: %d %q %q", code, out, errs)
	}
	if code, _, _ := runMain(t, root, "--check"); code != 0 {
		t.Errorf("check after prune: %d", code)
	}
}

func TestRunRefusesWhatItWouldOverwrite(t *testing.T) {
	repo, sha := playbook(t)
	t.Setenv("BUENZLI_CHECKOUT", repo)
	root := t.TempDir()
	writeCfg(t, root, "repo = \"/nowhere\"\nref = \""+sha+"\"\nstacks = [\"android\"]\ncore = false\n")
	rules := filepath.Join(root, ".claude", "rules")
	if err := os.MkdirAll(rules, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rules, "android-b.md"), []byte("<!-- GENERATED v1 by mix buenzli.rules_sync; x\n-->\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errs := runMain(t, root)
	if code != 2 || !strings.Contains(errs, "android-b.md was generated by mix buenzli.rules_sync; this script will not overwrite or check it") {
		t.Errorf("foreign file: %d %q", code, errs)
	}
	if _, err := os.Stat(filepath.Join(rules, "glob-table.json")); err == nil {
		t.Error("a refused run wrote the table")
	}
}

// stubReader stands in for the Elixir stack's mix.exs reader, which the binary wires
// (core/go/cmd/buenzli tests the real one): a mix.exs holding "[apps_path:" is an umbrella.
func stubReader(mixExs string) (bool, error) {
	data, err := os.ReadFile(mixExs)
	return bytes.Contains(data, []byte("[apps_path:")), err
}

// A mix.exs the reader refuses (over its cap, unreadable) is one warning and no umbrella note; a
// missing one is silent.
func TestUmbrellaReaderErrorWarns(t *testing.T) {
	var asked string
	o := Options{UmbrellaReader: func(mixExs string) (bool, error) {
		asked = mixExs
		if _, err := os.Stat(mixExs); err != nil {
			return false, err
		}
		return true, errors.New("mix.exs is larger than 1048576 bytes")
	}}
	repo, sha := playbook(t)
	root := t.TempDir()
	writeCfg(t, root, "stacks = [\"elixir\"]\notp_app = \"demo_app\"\n")
	if code, out, errs := runMainWith(t, o, root, "--checkout", repo, "--sha", sha); code != 0 || errs != "" {
		t.Errorf("no mix.exs: %d %q %q", code, out, errs)
	}
	if asked != filepath.Join(root, "mix.exs") {
		t.Errorf("reader asked for %q", asked)
	}
	if err := os.WriteFile(filepath.Join(root, "mix.exs"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runMainWith(t, o, root, "--checkout", repo, "--sha", sha)
	if want := "fetch-rules: warning: mix.exs is larger than 1048576 bytes; the umbrella check is skipped\n"; code != 0 || errs != want {
		t.Errorf("refused mix.exs: %d %q %q", code, out, errs)
	}
}

func TestRunWarnsAboutAnUmbrella(t *testing.T) {
	// the real reader is covered by TestUmbrellaReadersAgree in core/go/cmd/buenzli
	repo, sha := playbook(t)
	root := t.TempDir()
	writeCfg(t, root, "stacks = [\"elixir\"]\notp_app = \"demo_app\"\n")
	if err := os.WriteFile(filepath.Join(root, "mix.exs"), []byte("defmodule X do\n  # apps_path is only a comment here\n  def p, do: [apps_path: \"apps\"]\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runMain(t, root, "--checkout", repo, "--sha", strings.ToUpper(sha))
	if code != 0 || out != "rules: wrote 3 files\n" {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if want := "fetch-rules: warning: mix.exs has apps_path (an umbrella) and buenzli.toml sets no [overrides.\"<file>\"] paths for core-input.md, core-time.md; their globs name lib/ and test/ of one app (https://github.com/Che4ter/agent-buenzli/blob/main/core/rules/README.md#elixir-umbrellas)\n"; errs != want {
		t.Errorf("stderr %q", errs)
	}
	if data, _ := os.ReadFile(filepath.Join(root, ".claude/rules/core-time.md")); !strings.Contains(string(data), "  - \"lib/demo_app/**\"\n") || !strings.Contains(string(data), sha) {
		t.Errorf("otp_app globs or lowercase sha missing: %q", data)
	}
	code, out, _ = runMain(t, root, "--check", "--checkout", repo, "--sha", sha)
	if code != 0 {
		t.Errorf("elixir check: %d %q", code, out)
	}
	if err := os.WriteFile(filepath.Join(root, ".claude/rules/core-time.md"), []byte("<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\nedited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, _ = runMain(t, root, "--check", "--checkout", repo, "--sha", sha); code != 1 || !strings.HasSuffix(out, "Run `mix buenzli.rules_sync` to regenerate.\n") {
		t.Errorf("elixir drift: %d %q", code, out)
	}
}

func TestRefAndRepoReachGitAfterDoubleDash(t *testing.T) {
	repo, _ := playbook(t)
	root := t.TempDir()
	var stderr bytes.Buffer
	// a ref that looks like an option is a ref name for ls-remote, never an option
	if _, err := resolveRef(context.Background(), repo, "--upload-pack=touch /nonexistent/pwned", &stderr); err == nil || !strings.Contains(err.Error(), "not found in") {
		t.Errorf("got %v", err)
	}
	// a relative repo that starts with a dash is made absolute before git sees it
	if got := resolveRepo(root, "-x/y"); got != filepath.Join(root, "-x", "y") {
		t.Errorf("got %q", got)
	}
	if _, err := resolveRef(context.Background(), filepath.Join(root, "-x", "y"), "v1", &stderr); err == nil || !strings.Contains(err.Error(), "git ls-remote -- failed:") {
		t.Errorf("got %v", err)
	}
}

func TestAMissingGitIsFileNotFound(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := git(context.Background(), "", "--version")
	var py *uncaughtError
	if err == nil || !asUncaught(err, &py) || py.Name != "FileNotFoundError" || py.Text != "[Errno 2] No such file or directory: 'git'" {
		t.Errorf("got %v", err)
	}
}

func TestBranchRefWarnsAndTagDoesNot(t *testing.T) {
	repo, sha := playbook(t)
	var stderr bytes.Buffer
	got, err := resolveRef(context.Background(), repo, "main", &stderr)
	if err != nil || got != sha || !strings.HasPrefix(stderr.String(), "fetch-rules: warning: ref 'main' is a branch; the result moves with it.") {
		t.Errorf("branch: %q %v %q", got, err, stderr.String())
	}
	stderr.Reset()
	if got, err := resolveRef(context.Background(), repo, "v1", &stderr); err != nil || got != sha || stderr.Len() != 0 {
		t.Errorf("tag: %q %v %q", got, err, stderr.String())
	}
	if _, err := resolveRef(context.Background(), repo, sha[:9], &stderr); err == nil || err.Error() != "ref '"+sha[:9]+"' is an abbreviated sha: use the full 40-character sha or a tag" {
		t.Errorf("abbrev: %v", err)
	}
}

func TestCoreGlobsUnionAndErrors(t *testing.T) {
	pb := t.TempDir()
	write := func(text string) {
		p := filepath.Join(pb, "core", "rules", "README.md")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("## Globs per stack\r\n\r\n| Stack | `core-a.md` |\r\n|---|---|\r\n| Android | `x/my_app/**` |\r\n| go | `y/**`, `x/my_app/**` |\r\n")
	app := "demo"
	got, err := coreGlobs(pb, []string{"android", "GO"}, &app)
	if err != nil {
		t.Errorf("coreGlobs(android, GO) error = %v", err)
	}
	if diff := cmp.Diff(map[string][]string{"core-a.md": {"x/demo/**", "y/**"}}, got); diff != "" {
		t.Errorf("coreGlobs(android, GO) mismatch (-want +got):\n%s", diff)
	}
	for text, want := range map[string]string{
		"# nothing\n": "has no 'Globs per stack' table",
		"## Globs per stack\n| Stack | `core-a.md` |\n|---|---|\n| Android | none |\n": "no globs for core-a.md in the android row",
		"## Globs per stack\n| Stack | `core-a.md` |\n|---|---|\n| Rust | `x` |\n":     "has no globs row for stack 'android'",
		"## Globs per stack\nno table\n":                                               "list index out of range",
	} {
		t.Run(text, func(t *testing.T) {
			write(text)
			if _, err := coreGlobs(pb, []string{"android"}, nil); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%q: %v, want %q", text, err, want)
			}
		})
	}
}

func TestWarnUmbrellaSkipsFilesWithoutAppGlobs(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "mix.exs"), []byte("def p, do: [apps_path: \"apps\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pb := t.TempDir()
	rules := filepath.Join(pb, "core", "rules")
	if err := os.MkdirAll(rules, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"README.md":    "## Globs per stack\n\n| Stack | `core-a.md` | `core-docs.md` |\n|---|---|---|\n| Elixir | `lib/my_app/**` | `docs/**/specs/*.md` |\n",
		"core-a.md":    "# A\n",
		"core-docs.md": "# D\n",
	} {
		if err := os.WriteFile(filepath.Join(rules, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &projconfig.Config{Core: true, Stacks: []string{"elixir"}, Elixir: &projconfig.ElixirTable{}}
	files, _, _, err := build(root, cfg, pb, strings.Repeat("a", 40))
	if err != nil {
		t.Fatal(err)
	}
	var errb bytes.Buffer
	if err := warnUmbrella(stubReader, root, cfg, files, &errb); err != nil {
		t.Fatal(err)
	}
	got := errb.String()
	if !strings.Contains(got, "paths for core-a.md;") || strings.Contains(got, "core-docs.md") {
		t.Errorf("warning %q", got)
	}
}

func TestRealCoreTableDeliversSpecRules(t *testing.T) {
	want := []string{"docs/**/specs/*.md", "docs/**/plans/*.md"}
	for _, stack := range []string{"elixir", "go", "rust", "android"} {
		t.Run(stack, func(t *testing.T) {
			app := "demo"
			got, err := coreGlobs(filepath.Join("..", "..", ".."), []string{stack}, &app)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(want, got["core-spec.md"]); diff != "" {
				t.Errorf("coreGlobs(%s)[\"core-spec.md\"] mismatch (-want +got):\n%s", stack, diff)
			}
		})
	}
}

func TestCoreOnlyWritesCoreSpecOnly(t *testing.T) {
	pb := t.TempDir()
	rules := filepath.Join(pb, "core", "rules")
	if err := os.MkdirAll(rules, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"README.md": "## Globs per stack\n\n| Stack | `core-a.md` | `core-spec.md` |\n|---|---|---|\n" +
			"| None | — | `docs/**/specs/*.md`, `docs/**/plans/*.md` |\n| Go | `internal/**` | `docs/**/specs/*.md` |\n",
		"core-a.md":    "# A\n",
		"core-spec.md": "# S\n",
	} {
		if err := os.WriteFile(filepath.Join(rules, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &projconfig.Config{Core: true, Stacks: []string{}}
	files, table, _, err := build(t.TempDir(), cfg, pb, strings.Repeat("a", 40))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, filepath.Base(f.rel))
	}
	if diff := cmp.Diff([]string{"core-spec.md"}, names); diff != "" {
		t.Fatalf("build(core only) file names mismatch (-want +got):\n%s", diff)
	}
	if len(table) != 1 || table[0].name != "core-spec.md" {
		t.Fatalf("table %+v, want the one row core-spec.md", table)
	}
	if diff := cmp.Diff([]string{"docs/**/specs/*.md", "docs/**/plans/*.md"}, table[0].paths); diff != "" {
		t.Fatalf("table[0].paths mismatch (-want +got):\n%s", diff)
	}
	// with a stack nothing changes: the stack row is used and both files are written
	cfg = &projconfig.Config{Core: true, Stacks: []string{"go"}}
	files, _, _, err = build(t.TempDir(), cfg, pb, strings.Repeat("a", 40))
	if err != nil {
		t.Fatal(err)
	}
	names = nil
	for _, f := range files {
		names = append(names, filepath.Base(f.rel))
	}
	slices.Sort(names)
	if diff := cmp.Diff([]string{"core-a.md", "core-spec.md"}, names); diff != "" {
		t.Fatalf("build(core and a stack) file names mismatch (-want +got):\n%s", diff)
	}
}

// The error for a stack without a globs row names the likely cause and the way out of the mode the
// config is in, and keeps the hint that core = false does without the table.
func TestMissingGlobsRowNamesTheWayOut(t *testing.T) {
	pb := t.TempDir()
	put := filepath.Join(pb, "core", "rules", "README.md")
	if err := os.MkdirAll(filepath.Dir(put), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(put, []byte("## Globs per stack\n| Stack | `core-a.md` |\n|---|---|\n| Elixir | `x` |\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const start = "core/rules/README.md has no globs row for stack 'rust': the pinned playbook has no such stack; "
	const end = ", set `core = false` in buenzli.toml or add the row to the playbook"
	for name, tt := range map[string]struct {
		stacks []string
		way    string
	}{
		"without elixir": {[]string{"rust"}, "raise `ref` in buenzli.toml to a release that has it"},
		"with elixir":    {[]string{"elixir", "rust"}, "raise the tag of `buenzli_elixir` in mix.exs to a release that has it and run `mix deps.update buenzli_elixir`"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := coreGlobs(pb, tt.stacks, nil)
			if want := start + tt.way + end; err == nil || err.Error() != want {
				t.Errorf("coreGlobs(%v) = %v, want %q", tt.stacks, err, want)
			}
		})
	}
}

// TestCoreOnlyMissingCoreRowNamesCoreOnly: a playbook without the `None` row answers a core-only
// project with the core-only row, never with 'None' as a stack name.
func TestCoreOnlyMissingCoreRowNamesCoreOnly(t *testing.T) {
	pb := t.TempDir()
	p := filepath.Join(pb, "core", "rules", "README.md")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("## Globs per stack\n| Stack | `core-a.md` |\n|---|---|\n| Go | `x` |\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := coreGlobs(pb, []string{}, nil)
	if err == nil || !strings.Contains(err.Error(), "has no core-only globs row (`None`)") || strings.Contains(err.Error(), "'None'") {
		t.Fatalf("got %v", err)
	}
}

// Without the wired reader a run that needs it is exit 2 naming the missing wiring, never a silent skip.
func TestUnwiredUmbrellaReaderIsAnInternalError(t *testing.T) {
	o := Options{} // no umbrella reader wired
	repo, sha := playbook(t)
	root := t.TempDir()
	writeCfg(t, root, "stacks = [\"elixir\"]\notp_app = \"demo_app\"\n")
	code, out, errs := runMainWith(t, o, root, "--checkout", repo, "--sha", sha)
	if code != 2 || errs != "fetch-rules: internal error: umbrella reader not wired (fetchrules.Options.UmbrellaReader is nil)\n" {
		t.Errorf("%d %q %q", code, out, errs)
	}
	if _, err := os.Stat(filepath.Join(root, ".claude")); err == nil {
		t.Error("an unwired run wrote files")
	}
	// a run without an Elixir config never asks the reader
	cfg := &projconfig.Config{Core: true, Stacks: []string{"android"}}
	if err := warnUmbrella(nil, root, cfg, nil, io.Discard); err != nil {
		t.Errorf("android run: %v", err)
	}
}

func handWrittenRoot(t *testing.T, content []byte) (string, string) {
	t.Helper()
	repo, sha := playbook(t)
	t.Setenv("BUENZLI_CHECKOUT", repo)
	root := t.TempDir()
	writeCfg(t, root, "repo = \"/nowhere\"\nref = \""+sha+"\"\nstacks = [\"android\"]\n")
	rules := filepath.Join(root, ".claude", "rules")
	if err := os.MkdirAll(rules, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rules, "core-time.md"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	return root, rules
}

func TestOlderGeneratorFileRefused(t *testing.T) {
	content := []byte("<!-- GENERATED by `mix demo.rules`; fixture\n-->\n# x\n")
	root, rules := handWrittenRoot(t, content)
	const want = ".claude/rules/core-time.md carries the header of an older generator without a version (<!-- GENERATED by ...): it is that generator's output, not a hand copy. Remove that generator (its task, config and hook), delete the files it wrote, then run fetch-rules again"
	for _, args := range [][]string{nil, {"--check"}} {
		code, _, errs := runMain(t, root, args...)
		if code != 2 || !strings.Contains(errs, want) || strings.Contains(errs, "hand-written") {
			t.Errorf("%v: %d %q", args, code, errs)
		}
		got, err := os.ReadFile(filepath.Join(rules, "core-time.md"))
		if err != nil || !bytes.Equal(got, content) {
			t.Errorf("%v: file changed: %q %v", args, got, err)
		}
	}
}

func assertRefusedHandWritten(t *testing.T, root, rules string, content []byte) {
	t.Helper()
	const want = ".claude/rules/core-time.md has no GENERATED header (a hand-written file); fetch-rules will not overwrite or check it: run the rules-migrate skill if it holds rule ids of the playbook (a new name does not change them), else rename it"
	for _, args := range [][]string{nil, {"--check"}} {
		code, out, errs := runMain(t, root, args...)
		if code != 2 || out != "" || !strings.Contains(errs, want) {
			t.Errorf("%v: %d %q %q", args, code, out, errs)
		}
		got, err := os.ReadFile(filepath.Join(rules, "core-time.md"))
		if err != nil || !bytes.Equal(got, content) {
			t.Errorf("%v: file changed: %q %v", args, got, err)
		}
		entries, _ := os.ReadDir(rules)
		if len(entries) != 1 {
			t.Errorf("%v: %d files in the rules folder", args, len(entries))
		}
	}
}

func TestGenerateRefusesHandWrittenAtGeneratedName(t *testing.T) {
	content := []byte("# mine\n")
	root, rules := handWrittenRoot(t, content)
	assertRefusedHandWritten(t, root, rules, content)
}

func TestGenerateRefusesEmptyAndBOMHandWritten(t *testing.T) {
	for _, content := range [][]byte{{}, []byte("\xef\xbb\xbf# mine\n"), {0xff, 0xfe, 'x'}} {
		t.Run(fmt.Sprintf("%q", content), func(t *testing.T) {
			root, rules := handWrittenRoot(t, content)
			assertRefusedHandWritten(t, root, rules, content)
		})
	}
}

func TestGenerateStillOverwritesOwnHeader(t *testing.T) {
	root, rules := handWrittenRoot(t, []byte("<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\nold\n"))
	if code, _, errs := runMain(t, root); code != 0 {
		t.Fatalf("%d %q", code, errs)
	}
	got, _ := os.ReadFile(filepath.Join(rules, "core-time.md"))
	if strings.Contains(string(got), "old\n") {
		t.Errorf("not overwritten: %q", got)
	}
}

func TestGenerateRefusesOverCapHandWritten(t *testing.T) {
	content := bytes.Repeat([]byte("x"), MaxReadBytes+1)
	root, rules := handWrittenRoot(t, content)
	assertRefusedHandWritten(t, root, rules, content)
}

func TestGenerateNonUTF8HeaderCases(t *testing.T) {
	for _, tc := range []struct{ name, head, want string }{
		{"foreign", "<!-- GENERATED v1 by mix buenzli.rules_sync; x\n-->\n", "core-time.md was generated by mix buenzli.rules_sync; this script will not overwrite or check it"},
		{"unknown version", "<!-- GENERATED v2 by core/scripts/fetch-rules; x\n-->\n", "unknown generated-header version v2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := []byte(tc.head + "\xff\n")
			root, rules := handWrittenRoot(t, content)
			for _, args := range [][]string{nil, {"--check"}} {
				code, _, errs := runMain(t, root, args...)
				if code != 2 || !strings.Contains(errs, tc.want) || strings.Contains(errs, "hand-written") {
					t.Errorf("%s %v: %d %q", tc.name, args, code, errs)
				}
				if got, _ := os.ReadFile(filepath.Join(rules, "core-time.md")); !bytes.Equal(got, content) {
					t.Errorf("%s: file changed", tc.name)
				}
			}
		})
	}
}

func TestSplitFrontmatterCode(t *testing.T) {
	for text, want := range map[string]bool{
		"---\npaths:\n  - a\ncode: true\n---\nb\n":  true,
		"---\ncode: true\npaths:\n  - a\n---\nb\n":  true,
		"---\npaths:\n  - a\ncode: false\n---\nb\n": false,
		"---\npaths:\n  - a\n---\nb\n":              false,
		"no frontmatter\n":                          false,
	} {
		paths, code, _, err := splitFrontmatter(text)
		if err != nil || code != want {
			t.Errorf("splitFrontmatter(%q) code %v, error %v, want %v", text, code, err, want)
		}
		if want {
			if diff := cmp.Diff([]string{"a"}, paths); diff != "" {
				t.Errorf("splitFrontmatter(%q) paths mismatch (-want +got):\n%s", text, diff)
			}
		}
	}
	if got := frontmatter([]string{"a"}); strings.Contains(got, "code") {
		t.Errorf("output frontmatter %q holds code", got)
	}
}

// codePlaybook has a marked and an unmarked Go file, a marked core file and a Go column.
func codePlaybook(t *testing.T, coreMarked, stackMarked bool) (string, string) {
	t.Helper()
	mark := func(on bool) string {
		if on {
			return "code: true\n"
		}
		return ""
	}
	return playbookOf(t, map[string]string{
		"core/rules/README.md":      "## Globs per stack\n\n| Stack | `core-a.md` |\n|---|---|\n| Go | `internal/**/*.go`, `/*.go` |\n",
		"core/rules/core-a.md":      "---\npaths:\n  - \"x/**\"\n" + mark(coreMarked) + "---\n# A\n",
		"stacks/go/rules/errors.md": "---\npaths:\n  - \"/*.go\"\n  - \"**/internal/**/*.go\"\n" + mark(stackMarked) + "---\n# E\n",
		"stacks/go/rules/style.md":  "---\npaths:\n  - \"/*.go\"\n---\n# S\n",
	})
}

func codeRun(t *testing.T, repo, sha, extra string, args ...string) (string, int, string, string) {
	t.Helper()
	cacheEnv(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	root := t.TempDir()
	writeCfg(t, root, "repo = "+pycompat.JSONString(repo)+"\nref = \""+sha+"\"\nstacks = [\"go\"]\n"+extra)
	code, out, errs := runMain(t, root, args...)
	return root, code, out, errs
}

func tableOf(t *testing.T, root string) map[string][]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".claude", "rules", "glob-table.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string][]string
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestCodeAppendsToMarked(t *testing.T) {
	repo, sha := codePlaybook(t, true, true)
	root, code, out, errs := codeRun(t, repo, sha, "[code]\ngo = [\"auth/**/*.go\", \"/*.go\"]\n")
	if code != 0 || errs != "" {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	want := map[string][]string{
		"go-errors.md": {"/*.go", "**/internal/**/*.go", "auth/**/*.go"},
		"go-style.md":  {"/*.go"},
		"core-a.md":    {"internal/**/*.go", "/*.go", "auth/**/*.go"},
	}
	if diff := cmp.Diff(want, tableOf(t, root)); diff != "" {
		t.Errorf("glob-table.json mismatch (-want +got):\n%s", diff)
	}
	for name, paths := range want {
		got, err := os.ReadFile(filepath.Join(root, ".claude", "rules", name))
		if err != nil || !strings.HasPrefix(string(got), frontmatter(paths)) || strings.Contains(strings.SplitN(string(got), "-->", 2)[0], "code:") {
			t.Errorf("%s: %q (%v)", name, got, err)
		}
	}
}

func TestCodeOverrideWins(t *testing.T) {
	repo, sha := codePlaybook(t, true, true)
	root, code, _, errs := codeRun(t, repo, sha, "[code]\ngo = [\"auth/**/*.go\"]\n[overrides.\"go-errors.md\"]\npaths = [\"x/*.go\"]\n")
	if code != 0 {
		t.Fatalf("%d %q", code, errs)
	}
	if want := "note: [overrides.\"go-errors.md\"] paths replaces the globs; [code] go is not added to it\n"; errs != want {
		t.Errorf("stderr %q, want %q", errs, want)
	}
	if diff := cmp.Diff([]string{"x/*.go"}, tableOf(t, root)["go-errors.md"]); diff != "" {
		t.Errorf("go-errors.md globs mismatch (-want +got):\n%s", diff)
	}
}

func TestCodeFileRefusals(t *testing.T) {
	const cfgCode = "[code]\ngo = [\"auth/**/*.go\"]\n"
	unmarked, unmarkedSHA := codePlaybook(t, false, false)
	coreOnly, coreOnlySHA := codePlaybook(t, true, false)
	marked, markedSHA := codePlaybook(t, true, true)
	for name, c := range map[string]struct {
		repo, sha, extra string
		want             []string
	}{
		"no marked file":                    {unmarked, unmarkedSHA, cfgCode, []string{"no generated file takes [code] go", "raise ref"}},
		"core off, only a marked core file": {coreOnly, coreOnlySHA, "core = false\n" + cfgCode, []string{"no generated file takes [code] go", "raise ref"}},
		"all overridden":                    {marked, markedSHA, cfgCode + "[overrides.\"go-errors.md\"]\npaths = [\"x/*.go\"]\n[overrides.\"core-a.md\"]\npaths = [\"y/*.go\"]\n", []string{"[code] go reaches no file", "every code-layer file has [overrides] paths or skip"}},
		"all skipped":                       {marked, markedSHA, cfgCode + "[overrides.\"go-errors.md\"]\nskip = true\n[overrides.\"core-a.md\"]\nskip = true\n", []string{"[code] go reaches no file", "paths or skip"}},
		"adds nothing":                      {marked, markedSHA, "[code]\ngo = [\"/*.go\"]\n[overrides.\"core-a.md\"]\nskip = true\n", []string{"[code] go adds nothing", "already in the defaults"}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, args := range [][]string{nil, {"--check"}} {
				root, code, out, errs := codeRun(t, c.repo, c.sha, c.extra, args...)
				if code != 2 || out != "" {
					t.Fatalf("%v: %d %q %q", args, code, out, errs)
				}
				for _, w := range c.want {
					if !strings.Contains(errs, w) {
						t.Errorf("%v: stderr %q lacks %q", args, errs, w)
					}
				}
				if _, err := os.Stat(filepath.Join(root, ".claude")); err == nil {
					t.Errorf("%v: wrote files", args)
				}
			}
		})
	}
}

// TestPlaybookMarkedFiles pins the set of code-layer files of the real playbook.
func TestPlaybookMarkedFiles(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	var got []string
	for _, glob := range []string{"core/rules/core-*.md", "stacks/*/rules/*.md", "stacks/*/modules/*.md"} {
		matches, err := filepath.Glob(filepath.Join(root, glob))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range matches {
			src, err := readText(m)
			if err != nil {
				t.Fatal(err)
			}
			if _, code, _, err := splitFrontmatter(src); err != nil {
				t.Fatal(err)
			} else if code {
				rel, _ := filepath.Rel(root, m)
				got = append(got, filepath.ToSlash(rel))
			}
		}
	}
	slices.Sort(got)
	want := []string{
		"core/rules/core-fs.md", "core/rules/core-input.md", "core/rules/core-structure.md", "core/rules/core-time.md", "core/rules/core-writes.md",
		"stacks/go/modules/library.md", "stacks/go/rules/api.md", "stacks/go/rules/concurrency.md",
		"stacks/go/rules/errors.md", "stacks/go/rules/security.md",
		"stacks/rust/rules/api.md", "stacks/rust/rules/errors.md", "stacks/rust/rules/security.md",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("code: true files mismatch (-want +got):\n%s", diff)
	}
}

func TestCodeTwoStacksOnACoreFile(t *testing.T) {
	repo, sha := playbookOf(t, map[string]string{
		"core/rules/README.md":      "## Globs per stack\n\n| Stack | `core-a.md` |\n|---|---|\n| Go | `internal/**/*.go` |\n| Android | `**/domain/**` |\n",
		"core/rules/core-a.md":      "---\npaths:\n  - \"x/**\"\ncode: true\n---\n# A\n",
		"stacks/go/rules/e.md":      "---\npaths:\n  - \"/*.go\"\ncode: true\n---\n# E\n",
		"stacks/android/rules/e.md": "---\npaths:\n  - \"a/**\"\ncode: true\n---\n# E\n",
	})
	run := func(extra string) (string, int, string) {
		cacheEnv(t)
		t.Setenv("BUENZLI_CHECKOUT", "")
		root := t.TempDir()
		writeCfg(t, root, "repo = "+pycompat.JSONString(repo)+"\nref = \""+sha+"\"\nstacks = [\"go\", \"android\"]\n[code]\nandroid = [\"app/**\", \"shared/**\"]\ngo = [\"auth/**/*.go\", \"shared/**\"]\n"+extra)
		code, _, errs := runMain(t, root)
		return root, code, errs
	}
	root, code, errs := run("")
	if code != 0 || errs != "" {
		t.Fatalf("%d %q", code, errs)
	}
	// the union of the table row, then go's globs, then android's not yet present, in cfg.Stacks order
	want := []string{"internal/**/*.go", "**/domain/**", "auth/**/*.go", "shared/**", "app/**"}
	if diff := cmp.Diff(want, tableOf(t, root)["core-a.md"]); diff != "" {
		t.Errorf("core-a.md globs mismatch (-want +got):\n%s", diff)
	}
	_, code, errs = run("[overrides.\"core-a.md\"]\npaths = [\"x/**\"]\n")
	wantNote := "note: [overrides.\"core-a.md\"] paths replaces the globs; [code] go, android is not added to it\n"
	if code != 0 || errs != wantNote {
		t.Errorf("%d %q, want 0 and %q", code, errs, wantNote)
	}
}

// Every hand-written file in the way is named at once, not one per run.
func TestGenerateNamesEveryHandWrittenFile(t *testing.T) {
	root, rules := handWrittenRoot(t, []byte("# mine\n"))
	if err := os.WriteFile(filepath.Join(rules, "android-b.md"), []byte("# ours\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const want = " has no GENERATED header (a hand-written file); fetch-rules will not overwrite or check it: run the rules-migrate skill if it holds rule ids of the playbook (a new name does not change them), else rename it (the same holds for .claude/rules/"
	code, _, errs := runMain(t, root)
	if code != 2 || !strings.Contains(errs, want) || !strings.Contains(errs, "core-time.md") || !strings.Contains(errs, "android-b.md") {
		t.Errorf("fetch-rules = %d %q, want 2 and both files", code, errs)
	}
}
