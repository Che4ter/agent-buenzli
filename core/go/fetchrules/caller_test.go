package fetchrules

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun/gitruntest"
)

// androidProject is a project that takes the android rules of repo at the tag v1.
func androidProject(t *testing.T, repo string) string {
	t.Helper()
	root := t.TempDir()
	writeCfg(t, root, "repo = "+jsonStr(repo)+"\nref = \"v1\"\nstacks = [\"android\"]\n[modules]\nandroid = [\"room\"]\n")
	return root
}

// writtenFiles is what androidProject gets from playbookFiles.
var writtenFiles = []string{
	".claude/rules/android-b-c.md",
	".claude/rules/android-b.md",
	".claude/rules/android-room.md",
	".claude/rules/core-input.md",
	".claude/rules/core-time.md",
	".claude/rules/glob-table.json",
}

// ruleFile puts text into the rules folder of root.
func ruleFile(t *testing.T, root, name, text string) {
	t.Helper()
	dir := filepath.Join(root, ".claude", "rules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	putFile(t, filepath.Join(dir, name), text)
}

const oldOwnFile = "<!-- GENERATED v1 by core/scripts/fetch-rules; x. Sources, in order:\n  a b c\n-->\n"

func TestWriteResolvesRelativeRepoAgainstRepoBase(t *testing.T) {
	repo, _ := playbook(t)
	cacheEnv(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	root := androidProject(t, "./"+filepath.Base(repo))
	req := WriteRequest{Root: root, RepoBase: filepath.Dir(repo)}
	o := Options{}
	var stderr bytes.Buffer
	if _, err := o.Write(t.Context(), req, &stderr); err != nil {
		t.Fatalf("Write(%+v) = %v", req, err)
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "rules", "android-b.md")); err != nil {
		t.Errorf("Write(%+v) wrote no rule below Root: %v", req, err)
	}
	if got, err := o.Drift(t.Context(), req, &stderr); err != nil || len(got) != 0 {
		t.Errorf("Drift(%+v) = %v, %v, want none", req, got, err)
	}
}

func TestWriteReturnsEveryPath(t *testing.T) {
	repo, sha := playbook(t)
	cacheEnv(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	root := androidProject(t, repo)
	ruleFile(t, root, "android-old.md", oldOwnFile)
	req := WriteRequest{Root: root, RepoBase: root}
	var stderr bytes.Buffer
	got, err := Options{}.Write(t.Context(), req, &stderr)
	if err != nil {
		t.Fatalf("Write(%+v) = %v", req, err)
	}
	slices.Sort(got.Paths)
	want := Written{
		Paths:  slices.Sorted(slices.Values(append([]string{".claude/rules/android-old.md"}, writtenFiles...))),
		Commit: sha,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Write(%+v) mismatch (-want +got):\n%s", req, diff)
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "rules", "android-old.md")); !os.IsNotExist(err) {
		t.Errorf("Stat(android-old.md) = %v, want removed", err)
	}
}

func TestDriftNamesHandChangedFiles(t *testing.T) {
	repo, _ := playbook(t)
	cacheEnv(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	root := androidProject(t, repo)
	req := WriteRequest{Root: root, RepoBase: root}
	var stderr bytes.Buffer
	if _, err := (Options{}).Write(t.Context(), req, &stderr); err != nil {
		t.Fatalf("Write(%+v) = %v", req, err)
	}
	if got, err := (Options{}).Drift(t.Context(), req, &stderr); err != nil || len(got) != 0 {
		t.Errorf("Drift(%+v) after Write = %v, %v, want none", req, got, err)
	}
	rules := filepath.Join(root, ".claude", "rules")
	edited := header("x", "y") + "\n\nedited\n"
	putFile(t, filepath.Join(rules, "android-b.md"), edited)
	if err := os.Remove(filepath.Join(rules, "core-time.md")); err != nil {
		t.Fatal(err)
	}
	putFile(t, filepath.Join(rules, "android-old.md"), oldOwnFile)
	got, err := Options{}.Drift(t.Context(), req, &stderr)
	want := []string{".claude/rules/android-b.md", ".claude/rules/core-time.md", ".claude/rules/android-old.md"}
	if diff := cmp.Diff(want, got); diff != "" || err != nil {
		t.Errorf("Drift(%+v) error %v, paths mismatch (-want +got):\n%s", req, err, diff)
	}
	if data, err := os.ReadFile(filepath.Join(rules, "android-b.md")); err != nil || string(data) != edited {
		t.Errorf("Drift changed android-b.md: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(rules, "android-old.md")); err != nil {
		t.Errorf("Drift removed android-old.md: %v", err)
	}
}

func TestWriteRefusesAFileWithoutHeader(t *testing.T) {
	repo, _ := playbook(t)
	cacheEnv(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	root := androidProject(t, repo)
	rules := filepath.Join(root, ".claude", "rules")
	ruleFile(t, root, "core-time.md", "# mine\n")
	req := WriteRequest{Root: root, RepoBase: root}
	var stderr bytes.Buffer
	got, err := Options{}.Write(t.Context(), req, &stderr)
	var refusal *Error
	if !errors.As(err, &refusal) || got.Paths != nil {
		t.Errorf("Write(%+v) = %v, %v, want no path and an *Error", req, got, err)
	}
	if entries, err := os.ReadDir(rules); err != nil || len(entries) != 1 {
		t.Errorf("rules folder = %v, %v, want only the hand-written file", entries, err)
	}
}

func TestWriteAndDriftRefuseAnElixirProject(t *testing.T) {
	root := t.TempDir()
	writeCfg(t, root, "stacks = [\"elixir\"]\ncore = false\n")
	req := WriteRequest{Root: root, RepoBase: root}
	var stderr bytes.Buffer
	for name, call := range map[string]func() ([]string, error){
		"Write": func() ([]string, error) {
			got, err := Options{}.Write(t.Context(), req, &stderr)
			return got.Paths, err
		},
		"Drift": func() ([]string, error) { return Options{}.Drift(t.Context(), req, &stderr) },
	} {
		t.Run(name, func(t *testing.T) {
			got, err := call()
			if err == nil || !strings.Contains(err.Error(), "mix buenzli.rules_sync") || got != nil {
				t.Errorf("%s(%+v) = %v, %v, want an error naming mix buenzli.rules_sync", name, req, got, err)
			}
		})
	}
}

// changelogRepo is a playbook whose CHANGELOG.md holds text; the request reads it at the tag v1.
func changelogRepo(t *testing.T, text string) (string, SourceRequest) {
	t.Helper()
	repo, _ := playbookOf(t, map[string]string{"CHANGELOG.md": text})
	return repo, SourceRequest{Root: filepath.Dir(repo), Repo: "./" + filepath.Base(repo), Ref: "v1"}
}

// traceGit makes git log its command lines; the returned function reads them.
func traceGit(t *testing.T) func() string {
	t.Helper()
	trace := filepath.Join(t.TempDir(), "trace")
	t.Setenv("GIT_TRACE", trace)
	return func() string {
		data, err := os.ReadFile(trace)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

func TestChangelog(t *testing.T) {
	const text = "\n  # Changelog \u00e9\n\n"
	_, req := changelogRepo(t, text)
	cache := cacheEnv(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	var stderr bytes.Buffer
	got, err := Changelog(t.Context(), req, &stderr)
	if err != nil || string(got) != text {
		t.Errorf("Changelog(%+v) = %q, %v, want %q", req, got, err, text)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Errorf("Stat(cache) = %v, want the fetch cache untouched", err)
	}
}

func TestChangelogCap(t *testing.T) {
	for _, c := range []struct {
		name string
		size int
		ok   bool
	}{
		{"at the cap", 4 << 20, true},
		{"one byte over", 4<<20 + 1, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, req := changelogRepo(t, strings.Repeat("a", c.size))
			t.Setenv("BUENZLI_CHECKOUT", "")
			trace := traceGit(t)
			var stderr bytes.Buffer
			got, err := Changelog(t.Context(), req, &stderr)
			if c.ok {
				if err != nil || len(got) != c.size {
					t.Errorf("Changelog of %d bytes = %d bytes, %v", c.size, len(got), err)
				}
				return
			}
			var refusal *Error
			if !errors.As(err, &refusal) || got != nil || !strings.Contains(err.Error(), strconv.Itoa(c.size)) {
				t.Errorf("Changelog of %d bytes = %d bytes, %v, want an *Error naming the size", c.size, len(got), err)
			}
			if lines := trace(); !strings.Contains(lines, "cat-file -s") || strings.Contains(lines, "git show") {
				t.Errorf("git calls = %q, want cat-file -s and no git show", lines)
			}
		})
	}
}

func TestChangelogMissing(t *testing.T) {
	for _, c := range []struct {
		name  string
		files map[string]string
		link  bool // CHANGELOG.md is committed as a symlink
	}{
		{name: "no file", files: map[string]string{"README.md": "x\n"}},
		{name: "a folder", files: map[string]string{"CHANGELOG.md/x": "x\n"}},
		{name: "a link", files: map[string]string{"README.md": "x\n"}, link: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo, _ := playbookOf(t, c.files)
			if c.link {
				// an index entry, so that the case needs no symlink in the file system
				blob := mustGit(t, repo, "rev-parse", "HEAD:README.md")
				mustGit(t, repo, "update-index", "--add", "--cacheinfo", "120000,"+blob+",CHANGELOG.md")
				mustGit(t, repo, "commit", "-q", "-m", "link")
				mustGit(t, repo, "tag", "-f", "v1")
			}
			t.Setenv("BUENZLI_CHECKOUT", "")
			req := SourceRequest{Root: repo, Repo: repo, Ref: "v1"}
			var stderr bytes.Buffer
			if got, err := Changelog(t.Context(), req, &stderr); !errors.Is(err, errNoChangelog) || got != nil {
				t.Errorf("Changelog(%+v) = %q, %v, want errNoChangelog", req, got, err)
			}
		})
	}
}

func TestChangelogOfAnUnknownRefIsAnError(t *testing.T) {
	_, req := changelogRepo(t, "a\n")
	t.Setenv("BUENZLI_CHECKOUT", "")
	req.Ref = "v9"
	var stderr bytes.Buffer
	if got, err := Changelog(t.Context(), req, &stderr); err == nil || errors.Is(err, errNoChangelog) || got != nil {
		t.Errorf("Changelog(%+v) = %q, %v, want an error that is not errNoChangelog", req, got, err)
	}
}

func TestChangelogFromCheckout(t *testing.T) {
	repo, req := changelogRepo(t, "committed\n")
	putFile(t, filepath.Join(repo, "CHANGELOG.md"), "edited\n")
	t.Setenv("BUENZLI_CHECKOUT", repo)
	req.Repo = "/nowhere"
	var stderr bytes.Buffer
	if got, err := Changelog(t.Context(), req, &stderr); err != nil || string(got) != "committed\n" {
		t.Errorf("Changelog(%+v) = %q, %v, want the committed file", req, got, err)
	}
	mustGit(t, repo, "commit", "-q", "-a", "-m", "next")
	if got, err := Changelog(t.Context(), req, &stderr); err == nil || got != nil {
		t.Errorf("Changelog(%+v) with HEAD past the ref = %q, %v, want an error", req, got, err)
	}
}

// In a partial clone a read fetches the file, and Git starts the user's hooks for that fetch.
func TestChangelogFromAPartialCloneRunsNoHook(t *testing.T) {
	repo, req := changelogRepo(t, "committed\n")
	gitruntest.NeedConfigHooks(t, repo)
	mustGit(t, repo, "config", "uploadpack.allowFilter", "true")
	mustGit(t, repo, "config", "uploadpack.allowAnySHA1InWant", "true")
	marker := filepath.Join(t.TempDir(), "ran")
	clone := func(t *testing.T) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "clone")
		url := "file://" + filepath.ToSlash(repo)
		if runtime.GOOS == "windows" {
			url = "file:///" + filepath.ToSlash(repo)
		}
		mustGit(t, repo, "clone", "-q", "--no-checkout", "--filter=blob:none", url, dir)
		mustGit(t, dir, "config", "hook.mark.command", "echo ran >> '"+filepath.ToSlash(marker)+"'; true")
		mustGit(t, dir, "config", "hook.mark.event", "reference-transaction")
		return dir
	}
	mustGit(t, clone(t), "cat-file", "-s", "HEAD:CHANGELOG.md")
	if err := os.Remove(marker); err != nil {
		t.Fatalf("the control: no hook ran for a read that fetches: %v", err)
	}
	t.Setenv("BUENZLI_CHECKOUT", clone(t))
	var stderr bytes.Buffer
	if got, err := Changelog(t.Context(), req, &stderr); err != nil || string(got) != "committed\n" {
		t.Errorf("Changelog = %q, %v, want the committed file", got, err)
	}
	req.Ref = strings.Repeat("1", 40) // Git would ask the remote for a commit that is nowhere
	trace := traceGit(t)
	if got, err := Changelog(t.Context(), req, &stderr); err == nil {
		t.Errorf("Changelog(another ref) = %q, want an error", got)
	}
	if lines := trace(); strings.Contains(lines, "fetch") {
		t.Errorf("a look-up of a ref fetched:\n%s", lines)
	}
	if got, err := os.ReadFile(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("hooks ran: %q (%v)", got, err)
	}
}

func TestChangelogLeavesNoFolder(t *testing.T) {
	for name, size := range map[string]int{"read": 2, "refused": 4<<20 + 1} {
		t.Run(name, func(t *testing.T) {
			_, req := changelogRepo(t, strings.Repeat("a", size))
			t.Setenv("BUENZLI_CHECKOUT", "")
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			t.Setenv("TMP", tmp)
			var stderr bytes.Buffer
			trace := traceGit(t)
			_, _ = Changelog(t.Context(), req, &stderr) // the outcome is TestChangelogCap's
			if lines := trace(); !strings.Contains(lines, tmp) {
				t.Fatalf("git calls = %q, want a repository below %s", lines, tmp)
			}
			// the trace file is beside tmp, not inside it
			if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
				t.Errorf("temp folder = %v, %v, want empty", entries, err)
			}
		})
	}
}

func TestWriteReturnsNoPathOnAnError(t *testing.T) {
	repo, _ := playbook(t)
	cacheEnv(t)
	t.Setenv("BUENZLI_CHECKOUT", "")
	o := Options{}
	for name, root := range map[string]string{
		"no buenzli.toml": t.TempDir(),
		// a folder where the last file goes: the rename over it fails after the rules are written
		"a write that fails": androidProject(t, repo),
	} {
		t.Run(name, func(t *testing.T) {
			if name == "a write that fails" {
				if err := os.MkdirAll(filepath.Join(root, ".claude", "rules", "glob-table.json"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			req := WriteRequest{Root: root, RepoBase: root}
			var stderr bytes.Buffer
			if got, err := o.Write(t.Context(), req, &stderr); err == nil || got.Paths != nil {
				t.Errorf("Write(%+v) = %v, %v, want an error and no path", req, got, err)
			}
		})
	}
}
