package rulecompare

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/google/go-cmp/cmp"
)

// The playbook fixture: written for these tests.
var playbookFiles = map[string]string{
	"core/rules/README.md":           "# core/rules\n\n- **TIME-99** an example in a README is no rule\n",
	"core/rules/core-time.md":        "# Time\n\n- **TIME-01** Use the clock. *(review: q)*\n",
	"stacks/android/rules/README.md": "# guide\n",
	"stacks/android/rules/testing.md": "# Testing\n\n- **KTTEST-01** a\n" +
		"- **KTTEST-02** Retired: merged; see KTTEST-01.\n" +
		"- **KTTEST-03** Two parts:\n  - one;\n  - two.\n\n  A closing paragraph.\n",
	"stacks/android/modules/room.md": "# Room\n\n- **ANDDATA-01** r\n",
	"stacks/elixir/rules/ecto.md":    "# Ecto\n\n- **ECTO-01** e\n",
}

func gitEnvForTest(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.invalid",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.invalid",
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_SYSTEM": os.DevNull,
	} {
		t.Setenv(k, v)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// playbook builds a committed playbook fixture tagged with every ref the tests name, and points
// BUENZLI_CHECKOUT at it; it returns the folder and the HEAD sha.
func playbook(t *testing.T) (string, string) {
	t.Helper()
	return playbookOf(t, playbookFiles)
}

func playbookOf(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	gitEnvForTest(t)
	repo := filepath.Join(t.TempDir(), "pb")
	for rel, text := range files {
		put(t, filepath.Join(repo, filepath.FromSlash(rel)), text)
	}
	mustGit(t, repo, "init", "-q", "-b", "main")
	mustGit(t, repo, "add", "-A")
	mustGit(t, repo, "commit", "-q", "-m", "fixture")
	for _, tag := range []string{"v1", "v2", "v3", "v" + version.String()} {
		mustGit(t, repo, "tag", tag)
	}
	t.Setenv("BUENZLI_CHECKOUT", repo)
	return repo, mustGit(t, repo, "rev-parse", "HEAD")
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rule(t *testing.T, root, name, text string) {
	t.Helper()
	put(t, filepath.Join(root, ".claude", "rules", name), text)
}

func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Main(t.Context(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func report(t *testing.T, root string, args ...string) Report {
	t.Helper()
	code, out, errs := run(t, append([]string{"compare", "--root", root, "--json"}, args...)...)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	var r Report
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	return r
}

func rowOf(t *testing.T, r Report, id string) Row {
	t.Helper()
	for _, row := range r.Rows {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("no row for %s in %+v", id, r.Rows)
	return Row{}
}

func fileOf(t *testing.T, r Report, name string) FileSummary {
	t.Helper()
	for _, f := range r.Files {
		if f.File == name {
			return f
		}
	}
	t.Fatalf("no file %s in %+v", name, r.Files)
	return FileSummary{}
}

func TestCompareVerdicts(t *testing.T) {
	_, sha := playbook(t)
	root := t.TempDir()
	rule(t, root, "android-testing.md", "# Testing (copied)\n\n- **KTTEST-01** a\n- **KTTEST-02** Keep the old text.\n"+
		"- **KTTEST-99** gone or never there\n- **APP-01** ours\n\nA prose line.\n")
	rule(t, root, "core-time.md", "- **TIME-01** Use the wall clock.\n")
	r := report(t, root)

	if r.SHA != sha {
		t.Fatalf("report SHA = %q, want %q", r.SHA, sha)
	}
	if diff := cmp.Diff([]string{"android"}, r.Stacks); diff != "" {
		t.Fatalf("report Stacks mismatch (-want +got):\n%s", diff)
	}
	if got := rowOf(t, r, "KTTEST-01"); got.Verdict != "covered" || got.File != "android-testing.md" || got.No != 3 || got.PlaybookFile != "stacks/android/rules/testing.md" {
		t.Errorf("covered: %+v", got)
	}
	got := rowOf(t, r, "KTTEST-02")
	if got.Verdict != "retired" || got.Local != "Keep the old text." {
		t.Errorf("retired: %+v", got)
	}
	if diff := cmp.Diff([]string{"KTTEST-01"}, got.See); diff != "" {
		t.Errorf("KTTEST-02 See mismatch (-want +got):\n%s", diff)
	}
	if got := rowOf(t, r, "KTTEST-99"); got.Verdict != "unknown" || got.Playbook != "" {
		t.Errorf("unknown: %+v", got)
	}
	if got := rowOf(t, r, "APP-01"); got.Verdict != "own" {
		t.Errorf("own: %+v", got)
	}
	if got := rowOf(t, r, "TIME-01"); got.Verdict != "edited" || got.Local != "Use the wall clock." || got.Playbook != "Use the clock. *(review: q)*" || got.PlaybookFile != "core/rules/core-time.md" {
		t.Errorf("edited: %+v", got)
	}
	want := FileSummary{File: "android-testing.md", GeneratedName: true, Covered: 1, Retired: 1, Unknown: 1, Own: 1, OtherLines: 2, Rest: RestOwn}
	if got := fileOf(t, r, "android-testing.md"); got != want {
		t.Errorf("summary %+v, want %+v", got, want)
	}
	if got := fileOf(t, r, "core-time.md"); got.Edited != 1 || got.OtherLines != 0 {
		t.Errorf("core summary %+v", got)
	}

	code, out, errs := run(t, "compare", "--root", root)
	if code != 0 || errs != "" {
		t.Fatalf("text: exit %d, stderr %q", code, errs)
	}
	for _, s := range []string{"android-testing.md", "no | id | verdict | detail", "KTTEST-02 | retired | see KTTEST-01", "TIME-01 | edited", "APP-01 | own"} {
		if !strings.Contains(out, s) {
			t.Errorf("text output lacks %q:\n%s", s, out)
		}
	}
}

func TestCompareSubfolderFile(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "playbook/android-testing.md", "- **KTTEST-01** a\n")
	r := report(t, root)
	f := fileOf(t, r, "playbook/android-testing.md")
	if f.GeneratedName {
		t.Errorf("a file in a subfolder never blocks a generated name: %+v", f)
	}
	if len(r.Rows) != 1 || r.Rows[0].File != "playbook/android-testing.md" || r.Rows[0].Verdict != Covered {
		t.Fatalf("rows %+v", r.Rows)
	}
}

func TestCompareSelectsHandCopiesOnly(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "android-testing.md", "<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n- **KTTEST-01** a\n")
	rule(t, root, "own.md", "- **APP-01** ours only\n")
	rule(t, root, "notes.md", "see KTTEST-01\n")
	rule(t, root, "copy.md", "- **KTTEST-01** a\n")
	r := report(t, root)
	if len(r.Files) != 1 || r.Files[0].File != "copy.md" {
		t.Fatalf("files %+v", r.Files)
	}
}

func TestCompareWhitespaceOnlyIsCovered(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "core-time.md", "-   **TIME-01**   Use  the\tclock.   *(review: q)*  \n")
	if got := rowOf(t, report(t, root), "TIME-01"); got.Verdict != "covered" {
		t.Fatalf("whitespace only: %+v", got)
	}
}

// Text right after an item without a blank line continues the item (a lazy continuation line), so
// it makes the item edited: never covered, never removed with it unseen.
// End is the last line of the whole item, so the skill removes exact line ranges.
func TestCompareRowEnd(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "android-testing.md", "# T\n\n- **KTTEST-03** Two parts:\n  - one;\n  - two.\n\n  A closing paragraph.\n\n- **KTTEST-01** a\n\nprose\n")
	rule(t, root, "big.md", "- **KTTEST-01** a\n"+strings.Repeat("y", 1<<20))
	r := report(t, root)
	if got := rowOf(t, r, "KTTEST-03"); got.No != 3 || got.End != 7 {
		t.Errorf("multi-line item: no %d end %d, want 3..7", got.No, got.End)
	}
	if got := rowOf(t, r, "KTTEST-01"); got.No != 9 || got.End != 9 {
		t.Errorf("one-line item: no %d end %d, want 9..9", got.No, got.End)
	}
	for _, row := range r.Rows {
		if row.Verdict == "unreadable" && (row.No != 0 || row.End != 0) {
			t.Errorf("unreadable row: %+v", row)
		}
	}
}

func TestCompareLazyContinuationIsEdited(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "android-testing.md", "- **KTTEST-01** a\nour addition\n")
	if got := rowOf(t, report(t, root), "KTTEST-01"); got.Verdict != "edited" {
		t.Fatalf("lazy continuation: %+v", got)
	}
}

func TestCompareCRLFAndBOM(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "android-testing.md", "\xef\xbb\xbf# T\r\n\r\n- **KTTEST-01** a\r\n\r\nprose\r\n")
	r := report(t, root)
	if got := rowOf(t, r, "KTTEST-01"); got.Verdict != "covered" || got.No != 3 {
		t.Fatalf("crlf+bom: %+v", got)
	}
	if got := fileOf(t, r, "android-testing.md"); got.OtherLines != 2 {
		t.Fatalf("other lines: %+v", got)
	}
}

func TestCompareNonUTF8Unreadable(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "android-testing.md", "- **KTTEST-01** a \xff\xfe\n- **KTTEST-02** b\n")
	rule(t, root, "big.md", "- **KTTEST-01** a\n"+strings.Repeat("y", 1<<20))
	r := report(t, root)
	var unreadable []Row
	for _, row := range r.Rows {
		if row.Verdict == "unreadable" {
			unreadable = append(unreadable, row)
		}
	}
	if len(r.Rows) != 2 || len(unreadable) != 2 {
		t.Fatalf("one unreadable row per file, nothing else: %+v", r.Rows)
	}
	for _, row := range unreadable {
		if row.No != 0 || row.ID != "" || row.Local == "" {
			t.Errorf("unreadable row: %+v", row)
		}
	}
	if diff := cmp.Diff([]string{"android"}, r.Stacks); diff != "" {
		t.Errorf("Compare(non-UTF-8 file).Stacks mismatch (-want +got):\n%s", diff)
	}
}

// Under BUENZLI_CHECKOUT, repo stays the configured or default repository (what buenzli.toml may
// carry) and checkout names the folder read; never the other way round.
func TestCompareSourcePrecedence(t *testing.T) {
	repo, _ := playbook(t)
	checkout := "BUENZLI_CHECKOUT=" + repo
	root := t.TempDir()
	rule(t, root, "core-time.md", "- **TIME-01** Use the clock. *(review: q)*\n")
	if r := report(t, root); r.Ref != "v"+version.String() || r.Repo != fetchrules.DefaultRepo || r.Checkout != checkout {
		t.Errorf("default: ref %q repo %q checkout %q", r.Ref, r.Repo, r.Checkout)
	}
	put(t, filepath.Join(root, "buenzli.toml"), "repo = \"https://example.invalid/pb.git\"\nref = \"v2\"\nstacks = [\"android\"]\n")
	if r := report(t, root); r.Ref != "v2" || r.Repo != "https://example.invalid/pb.git" || r.Checkout != checkout {
		t.Errorf("buenzli.toml: ref %q repo %q checkout %q", r.Ref, r.Repo, r.Checkout)
	}
	if r := report(t, root, "--repo", "https://me:secret@example.invalid/pb.git"); r.Repo != "https://example.invalid/pb.git" {
		t.Errorf("repo %q, want it without the login", r.Repo)
	}
	if r := report(t, root, "--ref", "v3", "--repo", repo); r.Ref != "v3" || r.Repo != repo || r.Checkout != checkout {
		t.Errorf("flags: ref %q repo %q checkout %q", r.Ref, r.Repo, r.Checkout)
	}
	put(t, filepath.Join(root, "buenzli.toml"), "stacks = [\"elixir\"]\n[[elixir.files]]\nname = \"ecto.md\"\nsource = \"stacks/elixir/rules/ecto.md\"\n")
	if r := report(t, root); r.Ref != "v"+version.String() || r.Repo != fetchrules.DefaultRepo {
		t.Errorf("Elixir form falls back to the default: ref %q repo %q", r.Ref, r.Repo)
	}
	if strings.HasPrefix(report(t, root).Repo, "BUENZLI_CHECKOUT") {
		t.Error("repo never carries the checkout")
	}
	_, out, _ := run(t, "compare", "--root", root)
	head := strings.SplitN(out, "\n", 2)[0]
	if !strings.Contains(head, "playbook "+fetchrules.DefaultRepo+" at ") || !strings.Contains(head, "read from "+checkout) {
		t.Errorf("text header names repo and checkout: %q", head)
	}
}

// Without BUENZLI_CHECKOUT the report names the repo read: the flag (a relative path taken from
// the working folder), else the toml's repo (relative to the root), each key on its own.
func TestCompareRepoPrecedenceWithoutCheckout(t *testing.T) {
	repo, _ := playbook(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	root := t.TempDir()
	rule(t, root, "core-time.md", "- **TIME-01** Use the clock. *(review: q)*\n")
	rel, err := filepath.Rel(root, repo)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, "buenzli.toml"), "repo = \""+filepath.ToSlash(rel)+"\"\nref = \"v1\"\n")
	if r := report(t, root); r.Repo != repo || r.Ref != "v1" || r.Checkout != "" {
		t.Errorf("toml: repo %q ref %q checkout %q", r.Repo, r.Ref, r.Checkout)
	}
	// a relative --repo from the working folder: on Windows the package folder and the temp folder may sit on
	// different drives, where no relative path exists, so the test works from a temp folder
	t.Chdir(t.TempDir())
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	fromWd, err := filepath.Rel(wd, repo)
	if err != nil {
		t.Fatal(err)
	}
	if r := report(t, root, "--repo", fromWd); r.Repo != repo || r.Ref != "v1" {
		t.Errorf("flag repo with toml ref: repo %q ref %q", r.Repo, r.Ref)
	}
}

func TestCompareMultiLineItems(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	same := "- **KTTEST-03** Two parts:\n  - one;\n  - two.\n\n  A closing paragraph.\n"
	rule(t, root, "android-testing.md", same+"\n# more\n")
	r := report(t, root)
	if got := rowOf(t, r, "KTTEST-03"); got.Verdict != "covered" {
		t.Errorf("identical multi-line item: %+v", got)
	}
	if got := fileOf(t, r, "android-testing.md"); got.OtherLines != 1 {
		t.Errorf("body lines are no other lines: %+v", got)
	}

	rule(t, root, "android-testing.md", "- **KTTEST-03** Two parts:\n  - one;\n  - two, edited by the team.\n\n  A closing paragraph.\n")
	if got := rowOf(t, report(t, root), "KTTEST-03"); got.Verdict != "edited" || !strings.Contains(got.Local, "edited by the team") || !strings.Contains(got.Playbook, "- two.") {
		t.Errorf("sub-bullet edit: %+v", got)
	}

	rule(t, root, "android-testing.md", "- **KTTEST-01** a\n  Our note: we also do x.\n")
	if got := rowOf(t, report(t, root), "KTTEST-01"); got.Verdict != "edited" || got.Local != "a\nOur note: we also do x." {
		t.Errorf("added indented note: %+v", got)
	}

	rule(t, root, "android-testing.md", "- **KTTEST-03** Two parts:\n  - one;\n")
	if got := rowOf(t, report(t, root), "KTTEST-03"); got.Verdict != "edited" {
		t.Errorf("a dropped body line: %+v", got)
	}
}

func TestCompareMissingStackFolderIsUnknown(t *testing.T) {
	files := map[string]string{}
	for k, v := range playbookFiles {
		if !strings.HasPrefix(k, "stacks/elixir/") {
			files[k] = v
		}
	}
	for _, cache := range []bool{false, true} {
		t.Run(fmt.Sprintf("cache %v", cache), func(t *testing.T) {
			repo, _ := playbookOf(t, files)
			args := []string{}
			if cache {
				t.Setenv("BUENZLI_CHECKOUT", "")
				args = []string{"--repo", repo, "--ref", "v1"}
			}
			root := t.TempDir()
			rule(t, root, "ecto.md", "- **ECTO-01** e\n- **KTTEST-01** a\n")
			code, out, errs := run(t, append([]string{"compare", "--root", root, "--json"}, args...)...)
			if code != 0 {
				t.Fatalf("cache %v: exit %d, stderr %q", cache, code, errs)
			}
			var r Report
			if err := json.Unmarshal([]byte(out), &r); err != nil {
				t.Fatal(err)
			}
			if got := rowOf(t, r, "ECTO-01"); got.Verdict != "unknown" {
				t.Errorf("cache %v: %+v", cache, got)
			}
			if got := rowOf(t, r, "KTTEST-01"); got.Verdict != "covered" {
				t.Errorf("cache %v: the other stack still compares: %+v", cache, got)
			}
			if !strings.Contains(errs, "stacks/elixir") {
				t.Errorf("cache %v: stderr names the missing folder: %q", cache, errs)
			}
		})
	}
}

func TestCompareTextEscapesPipes(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "core-time.md", "- **TIME-01** Use a | b.\n  - and c\n")
	_, out, _ := run(t, "compare", "--root", root)
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "TIME-01") {
			if n := strings.Count(strings.ReplaceAll(l, `\|`, ""), "|"); n != 3 {
				t.Errorf("row has %d column separators: %q", n, l)
			}
			return
		}
	}
	t.Fatalf("no TIME-01 row:\n%s", out)
}

func TestCompareUnreachablePlaybook(t *testing.T) {
	playbook(t)
	bad := filepath.Join(t.TempDir(), "missing")
	t.Setenv("BUENZLI_CHECKOUT", bad)
	root := t.TempDir()
	rule(t, root, "core-time.md", "- **TIME-01** x\n")
	code, out, errs := run(t, "compare", "--root", root, "--json")
	if code != 2 || out != "" || !strings.Contains(errs, "BUENZLI_CHECKOUT="+bad) {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
}

func TestCompareFetchesThroughTheCache(t *testing.T) {
	repo, sha := playbook(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	root := t.TempDir()
	rule(t, root, "ecto.md", "- **ECTO-01** e\n")
	r := report(t, root, "--repo", repo, "--ref", "v1")
	if r.SHA != sha {
		t.Fatalf("report SHA = %q, want %q", r.SHA, sha)
	}
	if diff := cmp.Diff([]string{"elixir"}, r.Stacks); diff != "" {
		t.Fatalf("report Stacks mismatch (-want +got):\n%s", diff)
	}
	if got := rowOf(t, r, "ECTO-01"); got.Verdict != "covered" || got.PlaybookFile != "stacks/elixir/rules/ecto.md" {
		t.Fatalf("elixir rule read from the fetched tree: %+v", got)
	}
	if !fileOf(t, r, "ecto.md").GeneratedName {
		t.Fatal("ecto.md is an Elixir output name")
	}
}

func TestCompareJSONShape(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "android-testing.md", "- **KTTEST-01** a\n")
	_, out, _ := run(t, "compare", "--root", root, "--json")
	var raw map[string]any
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatal(err)
	}
	keys := func(m map[string]any) []string {
		var k []string
		for key := range m {
			k = append(k, key)
		}
		slices.Sort(k)
		return k
	}
	got, want := keys(raw), []string{"checkout", "files", "generated_ids", "ref", "repo", "root", "rows", "sha", "stacks"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("report keys mismatch (-want +got):\n%s", diff)
	}
	if _, ok := raw["generated_ids"].([]any); !ok {
		t.Errorf("generated_ids is always a list: %v", raw["generated_ids"])
	}
	row := raw["rows"].([]any)[0].(map[string]any)
	got, want = keys(row), []string{"end", "file", "id", "local", "no", "playbook", "playbook_file", "see", "verdict"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("row keys mismatch (-want +got):\n%s", diff)
	}
	if _, ok := row["see"].([]any); !ok {
		t.Errorf("see is always a list: %v", row["see"])
	}
	file := raw["files"].([]any)[0].(map[string]any)
	got, want = keys(file), []string{"covered", "edited", "file", "foreign", "generated_name", "other_lines", "own", "rest", "retired", "unknown"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("file keys mismatch (-want +got):\n%s", diff)
	}
}

func TestCompareGeneratedName(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "android-testing.md", "- **KTTEST-01** a\n")
	rule(t, root, "android-room.md", "- **ANDDATA-01** r\n")
	rule(t, root, "core-time.md", "- **TIME-01** x\n")
	rule(t, root, "team.md", "- **KTTEST-01** a\n")
	r := report(t, root)
	for name, want := range map[string]bool{"android-testing.md": true, "android-room.md": true, "core-time.md": true, "team.md": false} {
		t.Run(name, func(t *testing.T) {
			if got := fileOf(t, r, name).GeneratedName; got != want {
				t.Errorf("%s: GeneratedName %v, want %v", name, got, want)
			}
		})
	}
}

func TestCompareWritesNothing(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "android-testing.md", "- **KTTEST-01** a\n- **KTTEST-02** b\n")
	put(t, filepath.Join(root, "buenzli.toml"), "ref = \"v1\"\nstacks = [\"android\"]\n")
	snapshot := func() map[string]string {
		got := map[string]string{}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			if d.IsDir() {
				got[rel] = "dir"
				return nil
			}
			data, err := os.ReadFile(path)
			got[rel] = string(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	before := snapshot()
	report(t, root)
	if code, _, _ := run(t, "compare", "--root", root); code != 0 {
		t.Fatal("text run failed")
	}
	after := snapshot()
	if diff := cmp.Diff(before, after); diff != "" {
		t.Fatalf("project snapshot before and after mismatch (-want +got):\n%s", diff)
	}
}

func TestCompareNoRulesFolder(t *testing.T) {
	playbook(t)
	r := report(t, t.TempDir())
	if len(r.Rows) != 0 || len(r.Files) != 0 || len(r.Stacks) != 0 {
		t.Fatalf("empty report: %+v", r)
	}
}

func TestCompareUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"bogus"}, {"compare"}, {"compare", "--root"}, {"compare", "--root", ".", "--nope"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, out, errs := run(t, args...)
			if code != 2 || out != "" || !strings.Contains(errs, "usage: buenzli rules compare") {
				t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errs)
			}
		})
	}
	if code, out, _ := run(t, "compare", "--help"); code != 0 || !strings.Contains(out, "usage: buenzli rules compare") {
		t.Errorf("--help: %d %q", code, out)
	}
}

func TestCompareBlankLineInBodyFenceKeepsOtherLinesNonNegative(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "android-testing.md", "- **KTTEST-03** Two parts:\n  ```\n  a\n\n  b\n  ```\n")
	got := fileOf(t, report(t, root), "android-testing.md")
	if got.OtherLines != 0 {
		t.Errorf("a blank fence line is no other line and no body line: %+v", got)
	}
}

// generated_ids are the rule ids of the files under .claude/rules with a GENERATED header (the
// rules-migrate skill checks every removed id against them after generating); hand copies, a
// symlink and a file whose header is not at the top do not count.
func TestCompareGeneratedIDs(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "team.md", "- **KTTEST-01** a\n")
	if r := report(t, root); r.GeneratedIDs == nil || len(r.GeneratedIDs) != 0 {
		t.Fatalf("no generated file: %#v", r.GeneratedIDs)
	}
	rule(t, root, "android-testing.md", "<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n- **KTTEST-03** c\n- **KTTEST-01** a\n")
	rule(t, root, "core-time.md", "---\npaths:\n  - \"x\"\n---\n<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n- **TIME-01** t\n- **KTTEST-01** a\n")
	rule(t, root, "late.md", "# x\n<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n- **SEC-01** s\n")
	if err := os.Symlink(filepath.Join(root, ".claude", "rules", "android-testing.md"), filepath.Join(root, ".claude", "rules", "link.md")); err != nil {
		t.Skip("no symlinks here")
	}
	r := report(t, root)
	want := []string{"KTTEST-01", "KTTEST-03", "TIME-01"}
	if diff := cmp.Diff(want, r.GeneratedIDs); diff != "" {
		t.Errorf("GeneratedIDs mismatch (-want +got):\n%s", diff)
	}
}

// A generated file the check cannot read whole stops the run: the skill's check never passes on a
// partial read.
func TestCompareGeneratedIDsOverCapIsAnError(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "team.md", "- **KTTEST-01** a\n")
	rule(t, root, "android-testing.md", "<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n- **KTTEST-01** a\n"+strings.Repeat("y", 1<<20))
	if code, out, errs := run(t, "compare", "--root", root, "--json"); code != 2 || out != "" || !strings.Contains(errs, "android-testing.md") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
}

// An unclosed fence in a copied item's body ends with the item: the own rule line after it is its
// own row and lies outside the edited row's no..end, so taking the playbook text never removes it.
func TestCompareUnclosedBodyFenceKeepsTheOwnLineOut(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "android-testing.md", "- **KTTEST-01** a\n  ```kotlin\n  x\n\n- **APP-01** ours\n")
	r := report(t, root)
	edited, own := rowOf(t, r, "KTTEST-01"), rowOf(t, r, "APP-01")
	if edited.Verdict != Edited || edited.End != 3 || own.Verdict != Own || own.No != 5 {
		t.Errorf("edited %+v, own %+v", edited, own)
	}
}

// Rest says what a hand copy keeps once every covered and edited item is removed: none (front
// matter, headings and blank lines only), playbook (also lines found verbatim, whitespace
// collapsed, in the playbook's rule files: its source comment, its notes) or own.
func TestCompareRest(t *testing.T) {
	files := map[string]string{}
	for k, v := range playbookFiles {
		files[k] = v
	}
	files["core/rules/core-time.md"] = "<!-- core/rules/core-time.md · loads on all code -->\n# Time\n\n`(policy)` marks a rule.\n\n- **TIME-01** Use the clock. *(review: q)*\n"
	playbookOf(t, files)
	item := "- **TIME-01** Use the clock. *(review: q)*\n"
	for name, tc := range map[string]struct{ text, want string }{
		"front matter and heading": {"---\npaths:\n  - \"lib/**\"\n---\n# Time\n\n" + item, "none"},
		"crlf":                     {"# Time\r\n\r\n" + strings.ReplaceAll(item, "\n", "\r\n"), "none"},
		"playbook prose, edited":   {"<!-- core/rules/core-time.md · loads on all code -->\n# Time\n\n`(policy)`   marks a rule.\n\n- **TIME-01** older text\n", "playbook"},
		"own prose":                {"# Time\n\nOur team note.\n\n" + item, "own"},
		"own row stays":            {item + "- **APP-01** ours\n", "own"},
		"unknown row stays":        {item + "- **TIME-77** x\n", "own"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			rule(t, root, "core-time.md", tc.text)
			if got := fileOf(t, report(t, root), "core-time.md").Rest; got != tc.want {
				t.Fatalf("rest %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCompareTextNamesTheRest(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "core-time.md", "# Time\n\n- **TIME-01** Use the clock. *(review: q)*\n")
	code, out, _ := run(t, "compare", "--root", root)
	if code != 0 || !strings.Contains(out, "core-time.md: 1 covered, 0 edited, 0 foreign, 0 retired, 0 unknown, 0 own, 1 other lines, rest none\n") {
		t.Fatalf("exit %d, text:\n%s", code, out)
	}
}

// TestCompareFollowsUI: a hand copy is judged against the text of the project's own [spec] ui, and
// neither a marker line nor a line of the other text counts as playbook text (Rest); a malformed marker
// is exit 2 naming the file and line.
func TestCompareFollowsUI(t *testing.T) {
	files := map[string]string{"core/rules/core-spec.md": "# Specs\n\n<!-- ui:begin -->\nA screen note.\n\n- **SPEC-01** Screens.\n<!-- ui:end -->\n" +
		"<!-- no-ui:begin -->\nA unit note.\n\n- **SPEC-10** Units.\n<!-- no-ui:end -->\n- **SPEC-05** Both.\n"}
	playbookOf(t, files)
	root := t.TempDir()
	rule(t, root, "core-spec.md", "- **SPEC-01** Screens.\n- **SPEC-10** Units.\n- **SPEC-05** Both.\n")
	rule(t, root, "marker.md", "<!-- ui:begin -->\n\n- **SPEC-05** Both.\n")
	rule(t, root, "screen.md", "A screen note.\n\n- **SPEC-05** Both.\n")
	rule(t, root, "unit.md", "A unit note.\n\n- **SPEC-05** Both.\n")
	judged := func() (verdicts, rests map[string]string) {
		t.Helper()
		verdicts, rests = map[string]string{}, map[string]string{}
		r := report(t, root)
		for _, row := range r.Rows {
			verdicts[row.ID] = row.Verdict
		}
		for _, f := range r.Files {
			rests[filepath.Base(f.File)] = f.Rest
		}
		return verdicts, rests
	}
	verdicts, rests := judged()
	if diff := cmp.Diff(map[string]string{"SPEC-01": Covered, "SPEC-10": Unknown, "SPEC-05": Covered}, verdicts); diff != "" {
		t.Errorf("compare(no [spec]) verdicts (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(map[string]string{"core-spec.md": RestOwn, "marker.md": RestOwn, "screen.md": RestPlaybook, "unit.md": RestOwn}, rests); diff != "" {
		t.Errorf("compare(no [spec]) rests (-want +got):\n%s", diff)
	}
	put(t, filepath.Join(root, projconfig.Name), "[spec]\nui = false\n")
	verdicts, rests = judged()
	if diff := cmp.Diff(map[string]string{"SPEC-01": Unknown, "SPEC-10": Covered, "SPEC-05": Covered}, verdicts); diff != "" {
		t.Errorf("compare(ui = false) verdicts (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(map[string]string{"core-spec.md": RestOwn, "marker.md": RestOwn, "screen.md": RestOwn, "unit.md": RestPlaybook}, rests); diff != "" {
		t.Errorf("compare(ui = false) rests (-want +got):\n%s", diff)
	}
	playbookOf(t, map[string]string{"core/rules/core-spec.md": "# Specs\n<!-- ui:begin -->\n"})
	code, out, errs := run(t, "compare", "--root", root)
	if want := "core/rules/core-spec.md: line 2: "; code != 2 || out != "" || !strings.Contains(errs, want) {
		t.Errorf("compare(unclosed block) = %d, %q, %q; want 2, no output, %q", code, out, errs, want)
	}
}

// An invalid [spec] table is exit 2 with the reader's message, never a comparison with the UI text.
func TestInvalidSpecTableExitsTwo(t *testing.T) {
	playbook(t)
	root := t.TempDir()
	rule(t, root, "core-time.md", "- **TIME-01** Use the clock.\n")
	put(t, filepath.Join(root, projconfig.Name), "[spec]\nui = \"no\"\n")
	code, out, errs := run(t, "compare", "--root", root)
	if want := "buenzli.toml: [spec]: ui must be true or false\n"; code != 2 || out != "" || !strings.HasSuffix(errs, want) {
		t.Errorf("compare(ui = \"no\") = %d, %q, %q; want 2, no output, %q", code, out, errs, want)
	}
}

// A buenzli.toml that is not UTF-8 is exit 2 with one stderr line, nothing on stdout.
func TestUnreadableConfigExitsTwo(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, projconfig.Name), "\xff")
	code, out, errs := run(t, "compare", "--root", root)
	want := "rules compare: buenzli.toml is not UTF-8 text (byte 1)\n"
	if code != 2 || out != "" || errs != want {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
}

// TestAFileWhereARuleFolderGoesIsAnError runs on every OS: a file where a rule folder is expected
// is an error, as Linux answers (ENOTDIR), never a missing folder (Windows says
// ERROR_PATH_NOT_FOUND, which Go counts as not-exist).
func TestAFileWhereARuleFolderGoesIsAnError(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, ".claude", "rules"), "not a folder")
	if ids, err := generatedIDs(root); err == nil {
		t.Errorf("generatedIDs(%q) with a file as .claude/rules = %v, nil; want an error", root, ids)
	}
	dir := t.TempDir()
	put(t, filepath.Join(dir, "core", "rules", "core-a.md"), "- **CORE-01** a\n")
	put(t, filepath.Join(dir, "stacks", "elixir", "rules"), "not a folder")
	if _, _, _, err := playbookIndex(dir, []string{"elixir"}, true); err == nil {
		t.Errorf("playbookIndex(%q) with a file as stacks/elixir/rules: nil error, want one", dir)
	}
}

// An id that the project gave a rule of its own before it knew the playbook names two rules: that
// is no edit of the playbook's one, whose text would replace an unrelated rule.
func TestCompareForeign(t *testing.T) {
	const rule21 = "Compare and order times in UTC; convert to the user's zone only when a value is shown, never in a query or a stored field. *(check: NoLocalTime)*"
	playbookOf(t, map[string]string{"core/rules/core-time.md": "# Time\n\n- **TIME-21** " + rule21 + "\n- **TIME-22** Use the clock.\n"})
	for name, tc := range map[string]struct{ text, want string }{
		"another rule":             {"- **TIME-21** A lint is suppressed at the narrowest place, with a reason that says why this site is right.\n", "foreign"},
		"another, the same check":  {"- **TIME-21** A lint is suppressed at the narrowest place, with a reason that says why. *(check: NoLocalTime)*\n", "foreign"},
		"shortened":                {"- **TIME-21** Compare and order times in UTC; convert to the user's zone only when shown.\n", "edited"},
		"extended":                 {"- **TIME-21** " + rule21 + " Our scheduler stores the zone of the site beside each entry, because the plan of a day depends on it.\n", "edited"},
		"shortened and extended":   {"- **TIME-21** Order times in UTC and convert to the user's zone only when shown; `Clock.now` is our one source.\n", "edited"},
		"the same":                 {"- **TIME-21** " + rule21 + "\n", "covered"},
		"too short to tell, local": {"- **TIME-21** No sleeps.\n", "edited"},
		"too short to tell, both":  {"- **TIME-22** No sleeps in tests, ever, on any machine of the build farm.\n", "edited"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			rule(t, root, "core-time.md", tc.text)
			r := report(t, root)
			if row := r.Rows[0]; row.Verdict != tc.want || row.Playbook == "" || row.PlaybookFile == "" {
				t.Fatalf("row %+v, want the verdict %q with the playbook's text", row, tc.want)
			}
			if tc.want != "foreign" {
				return
			}
			// It stays in the file.
			want := FileSummary{File: "core-time.md", GeneratedName: true, Foreign: 1, Rest: RestOwn}
			if got := fileOf(t, r, "core-time.md"); got != want {
				t.Errorf("summary %+v, want %+v", got, want)
			}
			_, out, _ := run(t, "compare", "--root", root)
			for _, s := range []string{"TIME-21 | foreign | local: A lint", "playbook (core/rules/core-time.md): Compare", "0 edited, 1 foreign, 0 retired"} {
				if !strings.Contains(out, s) {
					t.Errorf("text output lacks %q:\n%s", s, out)
				}
			}
		})
	}
}
