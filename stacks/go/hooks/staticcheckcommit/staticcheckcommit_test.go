package staticcheckcommit

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
)

// unixOnly skips a test that runs fake tools written as shell scripts.
func unixOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake tools are shell scripts")
	}
}

// bin writes fake executables into a fresh folder, links git, touch and sleep into it and makes
// PATH that folder alone (no go, no staticcheck of the host); it returns the folder.
func bin(t *testing.T, tools map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, script := range tools {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"git", "touch", "sleep"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("no %s", tool)
		}
		if err := os.Symlink(p, filepath.Join(dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	return dir
}

// write creates the files of tree below a fresh folder (resolved) and returns it.
func write(t *testing.T, tree map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeIn(t, root, tree)
	return root
}

func writeIn(t *testing.T, root string, tree map[string]string) {
	t.Helper()
	for rel, text := range tree {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// git runs git in dir with an isolated configuration.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// repo writes tree, commits it and returns the root.
func repo(t *testing.T, tree map[string]string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := write(t, tree)
	git(t, root, "init", "-q")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "init")
	return root
}

// logLines sets BUENZLI_GO_LOG to a temp file and returns a reader of its records.
func logLines(t *testing.T) func() []map[string]any {
	t.Helper()
	path := filepath.Join(t.TempDir(), "go.log")
	t.Setenv("BUENZLI_GO_LOG", path)
	return func() []map[string]any {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		var out []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("log line %q: %v", line, err)
			}
			out = append(out, rec)
		}
		return out
	}
}

func hasRecord(recs []map[string]any, want map[string]any) bool {
	return slices.ContainsFunc(recs, func(r map[string]any) bool {
		for k, v := range want {
			if r[k] != v {
				return false
			}
		}
		return true
	})
}

const goMod = "module example.com/m\n\ngo 1.22\n"

func TestResolveToolDirective(t *testing.T) {
	unixOnly(t)
	cases := []struct{ name, mod string }{
		{"line", goMod + "\ntool honnef.co/go/tools/cmd/staticcheck\n"},
		{"block", goMod + "\ntool (\n\texample.com/other\n\thonnef.co/go/tools/cmd/staticcheck // the linter\n)\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bin(t, map[string]string{"go": "exit 0\n", "staticcheck": "exit 0\n"})
			mod := write(t, map[string]string{"go.mod": c.mod})
			argv, source, err := ResolveTool(t.Context(), mod)
			if want := []string{"go", "tool", "staticcheck"}; err != nil || !slices.Equal(argv, want) || source != SourceGoTool {
				t.Errorf("ResolveTool(%s) = %v, %q, %v, want %v, %q, nil", c.name, argv, source, err, want, SourceGoTool)
			}
		})
	}
}

func TestResolveToolPath(t *testing.T) {
	unixOnly(t)
	cases := []struct {
		name, mod string
		tools     map[string]string
	}{
		{"no directive", goMod, map[string]string{"go": "exit 0\n", "staticcheck": "exit 0\n"}},
		{"other tool", goMod + "\ntool example.com/staticcheck\n", map[string]string{"go": "exit 0\n", "staticcheck": "exit 0\n"}},
		{"directive without go", goMod + "\ntool honnef.co/go/tools/cmd/staticcheck\n", map[string]string{"staticcheck": "exit 0\n"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := bin(t, c.tools)
			mod := write(t, map[string]string{"go.mod": c.mod})
			argv, source, err := ResolveTool(t.Context(), mod)
			if want := []string{filepath.Join(dir, "staticcheck")}; err != nil || !slices.Equal(argv, want) || source != SourcePath {
				t.Errorf("ResolveTool(%s) = %v, %q, %v, want %v, %q, nil", c.name, argv, source, err, want, SourcePath)
			}
		})
	}
}

func TestResolveToolNone(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"go": "exit 0\n"})
	mod := write(t, map[string]string{"go.mod": goMod})
	if argv, _, err := ResolveTool(t.Context(), mod); !errors.Is(err, ErrNoTool) {
		t.Errorf("ResolveTool(no tool) = %v, %v, want ErrNoTool", argv, err)
	}
}

func TestTooOld(t *testing.T) {
	unixOnly(t)
	cases := []struct{ name, script string }{
		{"stderr", "echo 'could not import x (unsupported version: 2)' >&2\nexit 1\n"},
		{"compile entry", `echo '{"code":"compile","severity":"error","location":{"file":"","line":0},"message":"internal error in importing \"math/bits\" (cannot decode \"math/bits\", export data version 5 is greater than maximum supported version 2)"}'` + "\nexit 1\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := bin(t, map[string]string{"staticcheck": c.script})
			mod := write(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
			if _, err := runStaticcheck(t.Context(), mod, gotool.Env(), []string{filepath.Join(dir, "staticcheck")}, []string{"."}); !errors.Is(err, ErrToolTooOld) {
				t.Errorf("runStaticcheck(%s) = %v, want ErrToolTooOld", c.name, err)
			}
		})
	}
}

func TestChangedPackages(t *testing.T) {
	root := repo(t, map[string]string{
		".gitignore":      "ignored.go\n",
		"a/go.mod":        goMod,
		"a/x.go":          "package a\n",
		"a/p/q.go":        "package p\n",
		"b/go.mod":        goMod,
		"b/y.go":          "package b\n",
		"b/same.go":       "package b\n",
		"README.md":       "x\n",
		"b/testdata/t.go": "package t\n",
	})
	writeIn(t, root, map[string]string{
		"a/x.go":          "package a\n\nvar X = 1\n", // staged
		"b/y.go":          "package b\n\nvar Y = 1\n", // unstaged
		"b/sub/z.go":      "package sub\n",            // untracked
		"b/ignored.go":    "package b\n",              // ignored
		"b/testdata/t.go": "package t\n\nvar T = 1\n", // under testdata
		"README.md":       "y\n",                      // no Go file
	})
	git(t, root, "add", "a/x.go")
	top, files, err := changedGoFiles(t.Context(), filepath.Join(root, "a"))
	if err != nil || top != root {
		t.Fatalf("changedGoFiles = %q, %v, want %q", top, err, root)
	}
	mods, orphans := byModule(files, top)
	type got struct {
		Root     string
		Files    []string
		Patterns []string
	}
	var have []got
	for _, m := range mods {
		var rel []string
		for _, f := range m.files {
			rel = append(rel, gotool.RelTo(root, f))
		}
		have = append(have, got{gotool.RelTo(root, m.root), rel, m.patterns()})
	}
	want := []got{
		{"a", []string{filepath.Join("a", "x.go")}, []string{"."}},
		{"b", []string{filepath.Join("b", "sub", "z.go"), filepath.Join("b", "y.go")}, []string{"./sub", "."}},
	}
	if diff := cmp.Diff(want, have); diff != "" || len(orphans) != 0 {
		t.Errorf("byModule(changedGoFiles) mismatch (-want +got):\n%s\norphans %v", diff, orphans)
	}
}

// relFiles is files relative to root, slash-separated.
func relFiles(root string, files []string) []string {
	var out []string
	for _, f := range files {
		out = append(out, filepath.ToSlash(gotool.RelTo(root, f)))
	}
	return out
}

// breakFilter makes every git command that reads a changed file matching pattern fail: a required
// filter whose program is not on PATH (as an LFS filter that is not installed).
func breakFilter(t *testing.T, root, pattern string) {
	t.Helper()
	writeIn(t, root, map[string]string{".git/info/attributes": pattern + " filter=broken\n"})
	git(t, root, "config", "filter.broken.clean", "buenzli-test-no-such-filter")
	git(t, root, "config", "filter.broken.required", "true")
}

func TestChangedGoFilesNoCommit(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := write(t, map[string]string{"a.go": "package m\n", "sub/b.go": "package sub\n", "README.md": "x\n"})
	git(t, root, "init", "-q")
	git(t, root, "add", "-A")
	writeIn(t, root, map[string]string{"sub/c.go": "package sub\n"})
	_, files, err := changedGoFiles(t.Context(), root)
	want := []string{"a.go", "sub/b.go", "sub/c.go"}
	if diff := cmp.Diff(want, relFiles(root, files)); err != nil || diff != "" {
		t.Errorf("changedGoFiles(no commit) error %v, mismatch (-want +got):\n%s", err, diff)
	}
}

func TestChangedGoFilesDiffFails(t *testing.T) {
	root := repo(t, map[string]string{"a.go": "package m\n", "b.go": "package m\n"})
	breakFilter(t, root, "*.go")
	writeIn(t, root, map[string]string{"a.go": "package m\n\nvar x = 1\n"})
	_, files, err := changedGoFiles(t.Context(), root)
	if !errors.Is(err, errGit) || len(files) != 0 {
		t.Fatalf("changedGoFiles(failing diff) = %q, %v, want no files and errGit", relFiles(root, files), err)
	}
	// the message is what the log and explain show: the failing call and git's own words
	if msg := err.Error(); !strings.Contains(msg, "diff exit ") || !strings.Contains(msg, "buenzli-test-no-such-filter") {
		t.Errorf("changedGoFiles(failing diff) error %q, want the diff and git's stderr", msg)
	}
}

// TestChangedGoFilesHeadUnknown: only exit 1 of rev-parse says "no commit yet".
func TestChangedGoFilesHeadUnknown(t *testing.T) {
	unixOnly(t)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	root := repo(t, map[string]string{"a.go": "package m\n"})
	dir := t.TempDir()
	script := `#!/bin/sh
case " $* " in
*" --show-toplevel "*) exec ` + real + ` "$@" ;;
*" diff "*) echo "fatal: diff broke" >&2; exit 128 ;;
*" rev-parse "*) echo "fatal: HEAD broke" >&2; exit 128 ;;
esac
exec ` + real + ` "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	_, files, err := changedGoFiles(t.Context(), root)
	if !errors.Is(err, errGit) || !strings.Contains(err.Error(), "diff broke") || len(files) != 0 {
		t.Errorf("changedGoFiles(HEAD unknown) = %q, %v, want no files and the diff's error", files, err)
	}
}

// TestChangedGoFilesListingFails: without a commit, a failing listing is an error, not no files.
func TestChangedGoFilesListingFails(t *testing.T) {
	unixOnly(t)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := write(t, map[string]string{"a.go": "package m\n"})
	git(t, root, "init", "-q")
	dir := t.TempDir()
	script := `#!/bin/sh
case " $* " in
*" --cached "*) echo "fatal: listing broke" >&2; exit 128 ;;
esac
exec ` + real + ` "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if _, files, err := changedGoFiles(t.Context(), root); !errors.Is(err, errGit) || len(files) != 0 {
		t.Errorf("changedGoFiles(listing fails) = %q, %v, want no files and errGit", files, err)
	}
}

// TestChangedGoFilesUntrackedListingFails: beside a diff that worked, a failing listing of the
// untracked files is an error, not a shorter list.
func TestChangedGoFilesUntrackedListingFails(t *testing.T) {
	unixOnly(t)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	root := repo(t, map[string]string{"a.go": "package m\n"})
	writeIn(t, root, map[string]string{"a.go": "package m\n\nvar x = 1\n"})
	dir := t.TempDir()
	script := `#!/bin/sh
case " $* " in
*" --others "*) echo "fatal: listing broke" >&2; exit 128 ;;
esac
exec ` + real + ` "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if _, files, err := changedGoFiles(t.Context(), root); !errors.Is(err, errGit) || len(files) != 0 {
		t.Errorf("changedGoFiles(untracked listing fails) = %q, %v, want no files and errGit", files, err)
	}
}

func TestChangedGoFilesPathspecEnv(t *testing.T) {
	// GIT_GLOB_PATHSPECS stops "*" at a slash, GIT_LITERAL_PATHSPECS turns every pathspec into a
	// file name: with either set, the nested files must still be found.
	for _, name := range []string{"GIT_GLOB_PATHSPECS", "GIT_LITERAL_PATHSPECS"} {
		t.Run(name, func(t *testing.T) {
			committed := repo(t, map[string]string{"a.go": "package m\n", "p/q/b.go": "package q\n", "p/same.go": "package p\n"})
			writeIn(t, committed, map[string]string{"a.go": "package m // x\n", "p/q/b.go": "package q // x\n", "p/q/new.go": "package q\n"})
			unborn := write(t, map[string]string{"a.go": "package m\n", "p/q/b.go": "package q\n"})
			git(t, unborn, "init", "-q")
			git(t, unborn, "add", "-A")
			writeIn(t, unborn, map[string]string{"p/q/new.go": "package q\n"})
			t.Setenv(name, "1")
			for root, want := range map[string][]string{
				committed: {"a.go", "p/q/b.go", "p/q/new.go"},
				unborn:    {"a.go", "p/q/b.go", "p/q/new.go"},
			} {
				_, files, err := changedGoFiles(t.Context(), root)
				if diff := cmp.Diff(want, relFiles(root, files)); err != nil || diff != "" {
					t.Errorf("changedGoFiles(%s=1) error %v, mismatch (-want +got):\n%s", name, err, diff)
				}
			}
		})
	}
}

// TestChangedGoFilesAsksForGoFilesOnly: the listing calls carry the pathspec, so a large tree of
// other files is not read into memory. The result alone does not show it: the suffix is checked too.
func TestChangedGoFilesAsksForGoFilesOnly(t *testing.T) {
	unixOnly(t)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	root := write(t, map[string]string{"a.go": "package m\n"})
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git(t, root, "init", "-q") // no commit: all three listing calls run
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >>" + calls + "\nexec " + real + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if _, _, err := changedGoFiles(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	var listed int
	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.Contains(line, " diff ") && !strings.Contains(line, " ls-files ") {
			continue
		}
		listed++
		if !strings.HasSuffix(line, " -- "+goFiles) {
			t.Errorf("git %s: want the pathspec %s", line, goFiles)
		}
	}
	if listed != 3 {
		t.Errorf("%d diff and ls-files calls, want 3:\n%s", listed, data)
	}
}

func TestChangedGoFilesIgnoresOtherFiles(t *testing.T) {
	root := repo(t, map[string]string{"a.go": "package m\n", "same.go": "package m\n", "p/x.bin": "1\n"})
	breakFilter(t, root, "*.bin")
	writeIn(t, root, map[string]string{"a.go": "package m // x\n", "p/x.bin": "22\n"})
	_, files, err := changedGoFiles(t.Context(), root)
	if diff := cmp.Diff([]string{"a.go"}, relFiles(root, files)); err != nil || diff != "" {
		t.Errorf("changedGoFiles(failing filter on a .bin file) error %v, mismatch (-want +got):\n%s", err, diff)
	}
}

// fakeFinding is a staticcheck script that prints a finding on line 3 and one on line 1 of a.go
// (in its working folder) and exits 1, as staticcheck does with findings.
const fakeFinding = `d=$(pwd -P)
echo "{\"code\":\"SA4006\",\"severity\":\"error\",\"location\":{\"file\":\"$d/a.go\",\"line\":3,\"column\":2},\"message\":\"value never used\"}"
echo "{\"code\":\"ST1000\",\"severity\":\"error\",\"location\":{\"file\":\"$d/a.go\",\"line\":1,\"column\":1},\"message\":\"no package comment\"}"
exit 1
`

// commitRepo is a module repository whose a.go gained line 3 since HEAD.
func commitRepo(t *testing.T) string {
	t.Helper()
	root := repo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	writeIn(t, root, map[string]string{"a.go": "package m\n\nvar x = 1\n"})
	return root
}

func preShell(root, command string) model.Event {
	return model.Event{Kind: model.PreShell, Harness: model.Claude, Cwd: root, Root: root, SessionID: "s1", Command: command}
}

func TestHandleReportsChangedLinesOnce(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": fakeFinding})
	logs := logLines(t)
	root := commitRepo(t)
	env := model.HookEnv{DataDir: t.TempDir()}
	d, err := Handle(t.Context(), preShell(root, "git add -A && git commit -m x"), env)
	want := header + "\na.go:3: value never used (SA4006)"
	if err != nil || len(d.Context) != 1 || d.Context[0] != want {
		t.Errorf("Handle(commit) = %q, %v, want %q", d.Context, err, want)
	}
	if !hasRecord(logs(), map[string]any{"hook": hookName, "outcome": "checked", "source": string(SourcePath), "issues": float64(1), "packages": float64(1)}) {
		t.Errorf("log %v, want a checked record with 1 issue", logs())
	}
	if d, err := Handle(t.Context(), preShell(root, "git commit -m x"), env); err != nil || !slices.Equal(d.Context, []string{stillOpen}) {
		t.Errorf("Handle(second commit) = %q, %v, want %q (a finding is told once per session)", d.Context, err, stillOpen)
	}
}

// TestCommitInOtherRepository: the hook reads the repository a `cd` moves the commit to, never the
// session's in its place.
func TestCommitInOtherRepository(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": fakeFinding})
	dirty := commitRepo(t)
	clean := repo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	// The finding's path is shown from the session folder; its last part names the file.
	tests := []struct {
		name, session, command string
		found                  bool
	}{
		{"session dirty, commit in the clean one", dirty, "cd " + clean + " && git commit -am x", false},
		{"session clean, commit in the dirty one", clean, "cd " + dirty + " && git commit -am x", true},
		{"session dirty, folder not known", dirty, "cd $OTHER && git commit -am x", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d, err := Handle(t.Context(), preShell(tc.session, tc.command), model.HookEnv{DataDir: t.TempDir()})
			got := strings.Join(d.Context, "\n")
			if err != nil || strings.Contains(got, "a.go:3: value never used (SA4006)") != tc.found || !tc.found && got != "" {
				t.Errorf("Handle(%q) = %q, %v, want a finding: %v", tc.command, got, err, tc.found)
			}
		})
	}
}

// TestHandleCutFindingsComeLater: only the findings the message shows count as told; the ones
// past the cap are shown at the next commit.
func TestHandleCutFindingsComeLater(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": `d=$(pwd -P)
i=2
while [ $i -le 15 ]; do
  echo "{\"code\":\"SA4006\",\"severity\":\"error\",\"location\":{\"file\":\"$d/a.go\",\"line\":$i,\"column\":1},\"message\":\"m$i\"}"
  i=$((i+1))
done
exit 1
`})
	root := repo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	writeIn(t, root, map[string]string{"a.go": "package m\n" + strings.Repeat("var _ = 1\n", 14)})
	env := model.HookEnv{DataDir: t.TempDir()}
	first, err := Handle(t.Context(), preShell(root, "git commit -am x"), env)
	if err != nil || len(first.Context) != 1 || strings.Count(first.Context[0], "\na.go:") != maxFindings ||
		!strings.HasSuffix(first.Context[0], "\n(2 more not shown)") {
		t.Fatalf("Handle(14 findings) = %q, %v, want 12 findings and (2 more not shown)", first.Context, err)
	}
	second, err := Handle(t.Context(), preShell(root, "git commit -am x"), env)
	if err != nil || len(second.Context) != 1 || strings.Count(second.Context[0], "\na.go:") != 2 || strings.Contains(second.Context[0], "more not shown") {
		t.Errorf("Handle(second commit) = %q, %v, want the 2 findings cut before", second.Context, err)
	}
	if third, err := Handle(t.Context(), preShell(root, "git commit -am x"), env); err != nil || len(third.Context) != 1 || !strings.HasPrefix(third.Context[0], "staticcheck: 14 findings told before are still open") {
		t.Errorf("Handle(third commit) = %q, %v, want only the count of the 14 findings", third.Context, err)
	}
}

// TestRecordsOnlyShown: with room for the header, the "more" line and one of three findings, the
// message shows one and records one; a commit with ample room shows the other two.
func TestRecordsOnlyShown(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": `d=$(pwd -P)
for i in 2 3 4; do
  echo "{\"code\":\"SA4006\",\"severity\":\"error\",\"location\":{\"file\":\"$d/a.go\",\"line\":$i,\"column\":1},\"message\":\"m$i\"}"
done
exit 1
`})
	root := repo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	writeIn(t, root, map[string]string{"a.go": "package m\n" + strings.Repeat("var _ = 1\n", 4)})
	b := model.Budget{Unit: model.Bytes, Max: 10000}
	line := "\na.go:2: m2 (SA4006)"
	room := b.Len(header) + b.Len(line) + b.Len("\n(NN more not shown)")
	dataDir := t.TempDir()
	first, err := Handle(t.Context(), preShell(root, "git commit -am x"), model.HookEnv{DataDir: dataDir, Budget: b, Room: room})
	if want := header + line + "\n(2 more not shown)"; err != nil || len(first.Context) != 1 || first.Context[0] != want {
		t.Fatalf("Handle(room for 1 of 3) = %q, %v, want %q", first.Context, err, want)
	}
	// Room for the count of the open finding, not for a new one: the count alone would hide the new ones.
	none, err := Handle(t.Context(), preShell(root, "git commit -am x"), model.HookEnv{DataDir: dataDir, Budget: b, Room: b.Len(stillOpen)})
	if err != nil || len(none.Context) != 0 {
		t.Errorf("Handle(room for the count only) = %q, %v, want nothing", none.Context, err)
	}
	rest, err := Handle(t.Context(), preShell(root, "git commit -am x"), model.HookEnv{DataDir: dataDir, Budget: b, Room: 10000})
	if err != nil || len(rest.Context) != 1 || strings.Count(rest.Context[0], "\na.go:") != 2 ||
		strings.Contains(rest.Context[0], "\na.go:2:") || strings.Contains(rest.Context[0], "more not shown") {
		t.Errorf("Handle(ample room) = %q, %v, want the 2 findings cut before", rest.Context, err)
	}
}

func TestHandleNotACommit(t *testing.T) {
	unixOnly(t)
	dir := bin(t, map[string]string{"staticcheck": "touch \"$MARK\"\nexit 0\n"})
	mark := filepath.Join(dir, "ran")
	t.Setenv("MARK", mark)
	logs := logLines(t)
	root := commitRepo(t)
	for _, command := range []string{"git status", "echo git commit", ""} {
		t.Run(fmt.Sprintf("%q", command), func(t *testing.T) {
			d, err := Handle(t.Context(), preShell(root, command), model.HookEnv{})
			if err != nil || len(d.Context) != 0 {
				t.Errorf("Handle(%q) = %q, %v, want nothing", command, d.Context, err)
			}
		})
	}
	if _, err := os.Stat(mark); err == nil {
		t.Errorf("staticcheck ran for a command without git commit")
	}
	if recs := logs(); len(recs) != 0 {
		t.Errorf("log %v, want none", recs)
	}
}

func TestHandleSilentWhenSkipped(t *testing.T) {
	unixOnly(t)
	cases := []struct {
		name   string
		tools  map[string]string
		record map[string]any
	}{
		// told by the setup item go.staticcheck_tool: TestSilentReasonsAreSetupItems
		{"no tool", map[string]string{}, map[string]any{"outcome": "skipped", "reason": "no_tool"}},
		{"too old", map[string]string{"staticcheck": "echo 'could not import x (unsupported version: 2)' >&2\nexit 1\n"}, map[string]any{"outcome": "skipped", "reason": "too_old"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bin(t, c.tools)
			logs := logLines(t)
			root := commitRepo(t)
			d, err := Handle(t.Context(), preShell(root, "git commit -m x"), model.HookEnv{DataDir: t.TempDir()})
			if err != nil || len(d.Context) != 0 {
				t.Errorf("Handle(%s) = %q, %v, want nothing", c.name, d.Context, err)
			}
			if !hasRecord(logs(), c.record) {
				t.Errorf("log %v, want a record %v", logs(), c.record)
			}
		})
	}
}

func TestHandleBudget(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": "exec sleep 20\n"})
	logs := logLines(t)
	root := commitRepo(t)
	env := model.HookEnv{DataDir: t.TempDir(), Options: model.NewOptions(map[string]any{"budget_ms": 300})}
	start := time.Now()
	d, err := Handle(t.Context(), preShell(root, "git commit -m x"), env)
	want := header + "\nNot checked (time): ."
	if err != nil || len(d.Context) != 1 || d.Context[0] != want {
		t.Errorf("Handle(slow staticcheck) = %q, %v, want %q", d.Context, err, want)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("Handle(slow staticcheck) took %v, want it stopped near the 300 ms budget", took)
	}
	if !hasRecord(logs(), map[string]any{"outcome": "timeout", "packages": float64(1)}) {
		t.Errorf("log %v, want a timeout record", logs())
	}
}

// TestHandleLookupTimeoutNamesTheModule: when the changed-line lookups have no time left, the module
// is named in the "Not checked (time)" line and staticcheck is never started, instead of the run
// dropping every finding and logging 0 issues.
func TestHandleLookupTimeoutNamesTheModule(t *testing.T) {
	unixOnly(t)
	root0 := t.TempDir()
	ran := filepath.Join(root0, "ran")
	bin(t, map[string]string{"staticcheck": "touch '" + ran + "'\n" + fakeFinding})
	logs := logLines(t)
	root := commitRepo(t)
	t0 := time.Now()
	calls := 0
	clock := func() time.Time { // the deadline is set from the first reading; every later one is past it
		calls++
		if calls == 1 {
			return t0
		}
		return t0.Add(time.Hour)
	}
	env := model.HookEnv{DataDir: t.TempDir()}
	d, err := hook{clock: clock}.handle(t.Context(), preShell(root, "git commit -m x"), env)
	want := header + "\nNot checked (time): ."
	if err != nil || len(d.Context) != 1 || d.Context[0] != want {
		t.Errorf("handle(no time for lookups) = %q, %v, want %q", d.Context, err, want)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("staticcheck ran, want the lookups to come first")
	}
	if !hasRecord(logs(), map[string]any{"outcome": "timeout", "step": "changed lines"}) {
		t.Errorf("log %v, want a timeout record of the changed-lines step", logs())
	}
}

// TestRenderCapsAtTwelve: the message names at most twelve findings and counts the rest.
func TestRenderCapsAtTwelve(t *testing.T) {
	var fresh []reported.Key
	for i := 1; i <= 13; i++ {
		fresh = append(fresh, reported.Key{File: "/w/a.go", Line: i, Message: "m"})
	}
	got := render(nil, fresh, 12, "", "/w", "/w")
	if n := strings.Count(got, "\na.go:"); n != 12 || !strings.HasSuffix(got, "\n(1 more not shown)") {
		t.Errorf("render(13 findings) = %q, want 12 findings and %q", got, "(1 more not shown)")
	}
}

// TestLateLineLeavesRoomForFindings: a long list of unchecked packages takes at most half of the
// room when there are findings, and all of it when there are none.
func TestLateLineLeavesRoomForFindings(t *testing.T) {
	var late []string
	for i := range 300 {
		late = append(late, fmt.Sprintf("pkg%03d", i))
	}
	env := model.HookEnv{Budget: model.Budget{Unit: model.Bytes, Max: 1000}, Room: 1000}
	fresh := []reported.Key{{File: "/w/a.go", Line: 1, Message: "unused (U1000)"}}
	line := lateLine(env, nil, fresh, late, "/w", "/w")
	shown := fit(env, nil, fresh, line, "/w", "/w")
	text := render(nil, fresh, shown, line, "/w", "/w")
	if shown != 1 || len(text) > env.Room || len(line) > env.Room/2 || !strings.HasSuffix(line, " more)") {
		t.Errorf("render = %q (%d shown), want the finding and a cut line of unchecked packages within %d bytes", text, shown, env.Room)
	}
	alone := lateLine(env, nil, nil, late, "/w", "/w")
	if got := render(nil, nil, 0, alone, "/w", "/w"); len(got) > env.Room || len(alone) <= env.Room/2 {
		t.Errorf("render with no finding = %q, want the line over half and the message within %d bytes", got, env.Room)
	}
}

func TestHandleNoChangedGoFiles(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": fakeFinding})
	logs := logLines(t)
	root := repo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", "README.md": "x\n"})
	writeIn(t, root, map[string]string{"README.md": "y\n"})
	d, err := Handle(t.Context(), preShell(root, "git commit -am x"), model.HookEnv{})
	if err != nil || len(d.Context) != 0 {
		t.Errorf("Handle(no Go change) = %q, %v, want nothing", d.Context, err)
	}
	if !hasRecord(logs(), map[string]any{"outcome": "skipped", "reason": "no changed Go files"}) {
		t.Errorf("log %v, want the skip record", logs())
	}
}

func TestHasToolDirective(t *testing.T) {
	cases := []struct {
		name, mod string
		want      bool
	}{
		{"line", "tool honnef.co/go/tools/cmd/staticcheck\n", true},
		{"quoted", "tool \"honnef.co/go/tools/cmd/staticcheck\"\n", true},
		{"block", "tool (\n\thonnef.co/go/tools/cmd/staticcheck\n)\n", true},
		{"commented out", "// tool honnef.co/go/tools/cmd/staticcheck\n", false},
		{"require only", "require honnef.co/go/tools v0.8.2\n", false},
		{"after block", "tool (\n\texample.com/x\n)\nrequire honnef.co/go/tools/cmd/staticcheck v1\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := write(t, map[string]string{"go.mod": goMod + c.mod})
			if got := hasToolDirective(filepath.Join(dir, "go.mod")); got != c.want {
				t.Errorf("hasToolDirective(%q) = %v, want %v", c.mod, got, c.want)
			}
		})
	}
}

func TestExplainRunsNothing(t *testing.T) {
	unixOnly(t)
	dir := bin(t, map[string]string{"staticcheck": "touch \"$MARK\"\nexit 0\n"})
	mark := filepath.Join(dir, "ran")
	t.Setenv("MARK", mark)
	logs := logLines(t)
	root := commitRepo(t)
	rep := explain.New()
	d, err := Handle(t.Context(), preShell(root, "git commit -am x"), model.HookEnv{Explain: rep})
	if err != nil || len(d.Context) != 0 {
		t.Errorf("Handle(explain) = %q, %v, want nothing", d.Context, err)
	}
	text := rep.String()
	for _, want := range []string{"git commit in: " + root, "changed file: a.go", "tool: " + filepath.Join(dir, "staticcheck") + " (PATH)",
		"would run: " + filepath.Join(dir, "staticcheck") + " -f json . in " + root,
		"tool build: not probed by explain", "the setup check reports that as go.staticcheck_tool",
		"decision: if the tool runs, report the findings", "workspace: not probed by explain", "module cache: not probed by explain", "logs the cause (modules_missing", "not checked: with no go binary", "a failed run", "a run in which perhaps no package loaded", "a list of changed files that git cannot give"} {
		if !strings.Contains(text, want) {
			t.Errorf("explain report lacks %q:\n%s", want, text)
		}
	}
	if _, err := os.Stat(mark); err == nil {
		t.Errorf("explain ran staticcheck")
	}
	if recs := logs(); len(recs) != 0 {
		t.Errorf("explain logged %v, want nothing", recs)
	}
}

func TestExplainUnknownFolder(t *testing.T) {
	rep := explain.New()
	in := "cd $X && git commit"
	if _, err := Handle(t.Context(), preShell(t.TempDir(), in), model.HookEnv{Explain: rep}); err != nil {
		t.Errorf("Handle(explain %q) error = %v, want nil", in, err)
	}
	want := "the command runs no git commit in a folder the hook can tell"
	if got := rep.String(); !strings.Contains(got, want) {
		t.Errorf("explain report of %q = %q, want it to hold %q", in, got, want)
	}
}

// lookupEntry is staticcheck's compile entry for an import whose module is not in the module
// cache, under GOPROXY=off (staticcheck exits 0 then).
const lookupEntry = `echo '{"code":"compile","severity":"error","location":{"file":"a.go","line":7,"column":2},"end":{"file":"","line":0,"column":0},"message":"module lookup disabled by GOPROXY=off"}'` + "\n"

const rootNotice = "Go checks skipped in the module at the project root: its dependencies are not in the module cache (the hooks never download). Run go mod download there, then the checks resume."

const sumNotice = "Go checks skipped in the module at the project root: go.sum or go.mod is missing entries for its dependencies. Run go mod tidy there, then the checks resume."

// TestHandleModulesMissing: a run of compile entries only, one naming dependencies that cannot be
// loaded, is logged with its cause and told once per agent of a session per module; vet_changed's notice for
// the same module (the shared key) counts as told.
func TestHandleModulesMissing(t *testing.T) {
	unixOnly(t)
	cases := []struct{ name, script, notice, reason string }{
		{"lookup disabled", lookupEntry + "exit 0\n", rootNotice, "modules_missing"},
		{"go.sum entry and undefined", `echo '{"code":"compile","location":{"file":"a.go","line":3,"column":5},"message":"undefined: y"}'` + "\n" +
			`echo '{"code":"compile","location":{"file":"a.go","line":2,"column":8},"message":"missing go.sum entry for module providing package example.com/dep (imported by example.com/m); to add:\\n\\tgo get example.com/m"}'` + "\nexit 1\n",
			sumNotice, "go_sum_missing"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bin(t, map[string]string{"staticcheck": c.script})
			logs := logLines(t)
			root := commitRepo(t)
			env := model.HookEnv{DataDir: t.TempDir()}
			d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env)
			if err != nil || len(d.Context) != 1 || d.Context[0] != c.notice {
				t.Errorf("Handle(%s) = %q, %v, want [%q]", c.name, d.Context, err, c.notice)
			}
			if d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env); err != nil || len(d.Context) != 0 {
				t.Errorf("Handle(%s, again) = %q, %v, want nothing", c.name, d.Context, err)
			}
			if !hasRecord(logs(), map[string]any{"outcome": "skipped", "reason": c.reason, "packages": float64(1)}) {
				t.Errorf("log %v, want a %s record", logs(), c.reason)
			}
		})
	}
}

// TestHandleModulesMissingSharedWithVet: the notice is told on a fresh session, and not told when
// vet_changed's key for the module (gonotice.Key of the module root, as vet names it) is already
// recorded, so the two hooks tell it once between them.
func TestHandleModulesMissingSharedWithVet(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": lookupEntry + "exit 0\n"})
	root := commitRepo(t)
	fresh := model.HookEnv{DataDir: t.TempDir()}
	if d, err := Handle(t.Context(), preShell(root, "git commit -am x"), fresh); err != nil || len(d.Context) != 1 || d.Context[0] != rootNotice {
		t.Fatalf("Handle(fresh session) = %q, %v, want [%q]", d.Context, err, rootNotice)
	}
	told := model.HookEnv{DataDir: t.TempDir()}
	reported.Open(told.DataDir, "s1", "").Record(t.Context(), []reported.Key{gonotice.Key(root, gonotice.CacheMissing)})
	if d, err := Handle(t.Context(), preShell(root, "git commit -am x"), told); err != nil || len(d.Context) != 0 {
		t.Errorf("Handle(notice already told by vet) = %q, %v, want nothing", d.Context, err)
	}
}

// TestGoToolWithToolModuleMissing: `go tool staticcheck` whose tool module is not in the module
// cache fails with no output; that is the modules_missing cause, not a plain failure.
func TestGoToolWithToolModuleMissing(t *testing.T) {
	unixOnly(t)
	dir := bin(t, map[string]string{"go": "echo 'go: downloading honnef.co/go/tools v0.8.2' >&2\necho 'honnef.co/go/tools/cmd/staticcheck: module lookup disabled by GOPROXY=off' >&2\nexit 1\n"})
	mod := write(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	res, err := runStaticcheck(t.Context(), mod, gotool.Env(), []string{filepath.Join(dir, "go"), "tool", "staticcheck"}, []string{"."})
	want := "honnef.co/go/tools/cmd/staticcheck: module lookup disabled by GOPROXY=off"
	if err != nil || res.cause != gonotice.CacheMissing || res.detail != want {
		t.Errorf("runStaticcheck(tool module missing) = %q, %q, %v, want %q, %q, nil", res.cause, res.detail, err, gonotice.CacheMissing, want)
	}
}

// TestGoToolFailureStaysAnError: a failure with no output and no module-cache marker is still an
// error.
func TestGoToolFailureStaysAnError(t *testing.T) {
	unixOnly(t)
	dir := bin(t, map[string]string{"go": "echo 'boom' >&2\nexit 1\n"})
	mod := write(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	if _, err := runStaticcheck(t.Context(), mod, gotool.Env(), []string{filepath.Join(dir, "go"), "tool", "staticcheck"}, []string{"."}); !errors.Is(err, errFailed) {
		t.Errorf("runStaticcheck(boom) error = %v, want errFailed", err)
	}
}

// TestOwnPackageImportIsNoCause: an import of a missing package of the module itself is a compile
// error, as a compile entry and on stderr, not a dependency to get.
func TestOwnPackageImportIsNoCause(t *testing.T) {
	unixOnly(t)
	const msg = "no required module provides package example.com/m/nothing; to add it:"
	t.Run("compile entry", func(t *testing.T) {
		bin(t, map[string]string{"staticcheck": `echo '{"code":"compile","location":{"file":"a.go","line":3,"column":8},"message":"` + msg + `"}'` + "\nexit 1\n"})
		logs := logLines(t)
		root := commitRepo(t)
		d, err := Handle(t.Context(), preShell(root, "git commit -am x"), model.HookEnv{DataDir: t.TempDir()})
		if diff := cmp.Diff([]string{"Not checked (a package does not load): ."}, d.Context); err != nil || diff != "" {
			t.Errorf("Handle(missing own package) error %v, context (-want +got):\n%s", err, diff)
		}
		if !hasRecord(logs(), map[string]any{"outcome": "skipped", "reason": reasonNoneLoaded, "not_compiling": float64(1)}) {
			t.Errorf("log %v, want a skipped record with not_compiling 1", logs())
		}
	})
	t.Run("stderr", func(t *testing.T) {
		dir := bin(t, map[string]string{"staticcheck": "echo 'a.go:3:8: " + msg + "' >&2\nexit 1\n"})
		mod := write(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
		res, err := runStaticcheck(t.Context(), mod, gotool.Env(), []string{filepath.Join(dir, "staticcheck")}, []string{"."})
		if !errors.Is(err, errFailed) || res.cause != "" {
			t.Errorf("runStaticcheck(missing own package) = %q, %v, want no cause and errFailed", res.cause, err)
		}
	})
}

// TestHandleRealFindingWithCompileEntry: a run with a real finding and a compile entry naming the
// module cache stays checked and reports the finding.
func TestHandleRealFindingWithCompileEntry(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": lookupEntry + fakeFinding})
	logs := logLines(t)
	root := commitRepo(t)
	d, err := Handle(t.Context(), preShell(root, "git commit -am x"), model.HookEnv{DataDir: t.TempDir()})
	want := header + "\na.go:3: value never used (SA4006)\n" + partialLine + "."
	if err != nil || len(d.Context) != 1 || d.Context[0] != want {
		t.Errorf("Handle(finding + compile entry) = %q, %v, want [%q]", d.Context, err, want)
	}
	if !hasRecord(logs(), map[string]any{"outcome": "checked", "issues": float64(1), "not_compiling": float64(1)}) {
		t.Errorf("log %v, want a checked record with 1 issue and not_compiling 1", logs())
	}
}

func TestGitLinesKeepsTheCauseKind(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no git
	_, err := gitLines(t.Context(), t.TempDir(), "diff")
	if !errors.Is(err, errGit) || !errors.Is(err, exec.ErrNotFound) || errkind.Of(err) != errkind.NotFound {
		t.Errorf("gitLines(no git) = %v (kind %q); want errGit and exec.ErrNotFound, kind %q", err, errkind.Of(err), errkind.NotFound)
	}
}

// A file with a new time and the same content is not changed. A file git treats as binary (here by
// the attribute -diff) is named either way, since git does not compare its content.
func TestChangedGoFilesSkipsTouchedFile(t *testing.T) {
	root := repo(t, map[string]string{
		".gitattributes": "gen/*.go -diff\n",
		"touched.go":     "package a\n",
		"edited.go":      "package a\n",
		"old.go":         "package a\n\nfunc moved() {}\n",
		"mode.go":        "package a\n",
		"gen/edited.go":  "package g\n",
		"gen/touched.go": "package g\n",
	})
	writeIn(t, root, map[string]string{"edited.go": "package a\n\nvar x int\n", "gen/edited.go": "package g\n\nvar x int\n", "empty.go": ""})
	git(t, root, "add", "empty.go")
	git(t, root, "mv", "old.go", "new.go")
	git(t, root, "update-index", "--chmod=+x", "mode.go")
	if err := os.Chmod(filepath.Join(root, "mode.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour) // TIME-01: a file time, so that the index holds another one
	for _, name := range []string{"touched.go", "gen/touched.go"} {
		if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(name)), past, past); err != nil {
			t.Fatal(err)
		}
	}
	_, files, err := changedGoFiles(t.Context(), root)
	var got []string
	for _, f := range files {
		rel, relErr := filepath.Rel(root, f)
		if relErr != nil {
			t.Fatal(relErr)
		}
		got = append(got, filepath.ToSlash(rel))
	}
	want := []string{"edited.go", "empty.go", "gen/edited.go", "gen/touched.go", "mode.go", "new.go"}
	if diff := cmp.Diff(want, got); err != nil || diff != "" {
		t.Errorf("changedGoFiles() error = %v, files mismatch (-want +got):\n%s", err, diff)
	}
}

// goScript is a fake go that runs the host's go, for a PATH that holds only bin's folder.
func goScript(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go")
	}
	return "exec '" + p + "' \"$@\"\n"
}

// workspaceEntry is what staticcheck prints for a package of a module that go.work does not list.
const workspaceEntry = `echo '{"code":"compile","location":{"file":"","line":0},"message":"current directory is contained in a module that is not one of the workspace modules listed in go.work."}'` + "\nexit 1\n"

// TestStaticcheckModuleOutsideWorkspace: staticcheck runs with GOWORK=off exactly in a module
// that go.work does not list. The fake one loads nothing in such a module without it, as the real
// one does.
func TestStaticcheckModuleOutsideWorkspace(t *testing.T) {
	unixOnly(t)
	tests := []struct{ name, work, script string }{
		{"not listed", "go 1.22\n\nuse ./a\n", "if [ \"$GOWORK\" != off ]; then\n" + workspaceEntry + "fi\n" + fakeFinding},
		{"listed", "go 1.22\n\nuse (\n\t./a\n\t./b\n)\n", "if [ \"$GOWORK\" = off ]; then\n" + workspaceEntry + "fi\n" + fakeFinding},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bin(t, map[string]string{"go": goScript(t), "staticcheck": tc.script})
			t.Setenv("GOWORK", "")
			logs := logLines(t)
			root := repo(t, map[string]string{"go.work": tc.work, "a/go.mod": "module example.com/a\n\ngo 1.22\n",
				"b/go.mod": "module example.com/b\n\ngo 1.22\n", "b/a.go": "package b\n"})
			writeIn(t, root, map[string]string{"b/a.go": "package b\n\nvar x = 1\n"})
			d, err := Handle(t.Context(), preShell(root, "git commit -am x"), model.HookEnv{DataDir: t.TempDir()})
			want := header + "\nb/a.go:3: value never used (SA4006)"
			if err != nil || len(d.Context) != 1 || d.Context[0] != want {
				t.Errorf("Handle(finding in b) = %q, %v, want [%q]", d.Context, err, want)
			}
			if !hasRecord(logs(), map[string]any{"outcome": "checked", "issues": float64(1)}) {
				t.Errorf("log %v, want a checked record with 1 issue", logs())
			}
		})
	}
}

// TestUnknownWorkspaceKeepsTheEnvironment: when `go env GOWORK` fails, staticcheck runs with the
// user's GOWORK and one line is logged.
func TestUnknownWorkspaceKeepsTheEnvironment(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"go": "echo boom >&2\nexit 1\n", "staticcheck": "[ \"$GOWORK\" = /w/go.work ] || exit 2\n" + fakeFinding})
	t.Setenv("GOWORK", "/w/go.work")
	logs := logLines(t)
	root := commitRepo(t)
	d, err := Handle(t.Context(), preShell(root, "git commit -am x"), model.HookEnv{DataDir: t.TempDir()})
	if err != nil || len(d.Context) != 1 {
		t.Errorf("Handle(go env fails) = %q, %v, want the finding", d.Context, err)
	}
	if !hasRecord(logs(), map[string]any{"step": "go.work", "outcome": "error"}) {
		t.Errorf("log %v, want a go.work error record", logs())
	}
}

// loadEntry is one compile entry in the form staticcheck v0.8.2 prints: a package that does not
// type-check has no position and a message that starts with "# <import path>", for a test variant
// followed by " [<import path>.test]"; a missing import has the position of the import.
func loadEntry(file string, line int, message string) string {
	rec := map[string]any{"code": "compile", "severity": "error", "location": map[string]any{"file": file, "line": line, "column": 0}, "message": message}
	raw, err := json.Marshal(rec)
	if err != nil {
		panic(err) // a map of strings and numbers always encodes
	}
	return string(raw) + "\n"
}

// printEntries is the script of a staticcheck that prints entries (loadEntry lines without a single
// quote) and fails.
func printEntries(entries string) string { return "printf %s '" + entries + "'\nexit 1\n" }

// TestNoPackageLoaded: a run is logged as skipped with "no package loaded" only when its compile
// entries name every package that was asked for, with the weaker reason when an entry names
// another package, and as checked otherwise. The entries are those of staticcheck v0.8.2.
func TestNoPackageLoaded(t *testing.T) {
	unixOnly(t)
	const (
		typeError = "\np2/a.go:2:13: cannot use \"a\" (untyped string constant) as int value in variable declaration"
		testError = "\np2/a_test.go:3:38: cannot use \"a\" (untyped string constant) as int value in variable declaration"
		missing   = "no required module provides package example.com/m/nodir; to add it:\n\tgo get example.com/m/nodir"
	)
	p2 := loadEntry("", 0, "# example.com/m/p2"+typeError)
	p2InTest := loadEntry("", 0, "# example.com/m/p2 [example.com/m/p2.test]"+typeError)
	dependency := loadEntry("", 0, "# example.com/m/q\nq/a.go:2:13: undefined: y")
	noPackage := loadEntry("", 0, "stat p2: directory not found")
	tests := []struct {
		name    string
		dirs    []string
		entries string
		outcome string
		reason  any // nil = no reason in the record
		partial any // importers_unchecked in the record, nil = absent
		told    []string
	}{
		{"broken package with an in-package test", []string{"p2"}, p2 + p2InTest, "skipped", reasonNoneLoaded, nil, []string{noPackageLine + "p2"}},
		{"clean package beside it", []string{"p1", "p2"}, p2 + p2InTest, "checked", nil, true, []string{partialLine + "p2"}},
		{"both packages broken", []string{"p1", "p2"}, loadEntry("", 0, "# example.com/m/p1\np1/a.go:2:1: undefined: y") + p2 + p2InTest, "skipped", reasonNoneLoaded, nil, []string{noPackageLine + "p1, p2"}},
		{"module root and a package broken", []string{".", "p2"}, loadEntry("", 0, "# example.com/m\n./a.go:2:1: undefined: y") + p2, "skipped", reasonNoneLoaded, nil, []string{noPackageLine + "., p2"}},
		{"only the external test package broken", []string{"p2"}, loadEntry("", 0, "# example.com/m/p2_test [example.com/m/p2.test]"+testError), "checked", nil, nil, nil},
		{"only the in-package test broken", []string{"p2"}, loadEntry("", 0, "# example.com/m/p2 [example.com/m/p2.test]"+testError), "checked", nil, nil, nil},
		{"missing imports", []string{"p2"}, loadEntry("p2/a.go", 2, missing) + loadEntry("p2/a.go", 3, missing), "skipped", reasonNoneLoaded, nil, []string{noPackageLine + "p2"}},
		{"missing imports beside a clean package", []string{"p1", "p2"}, loadEntry("p2/a.go", 2, missing) + loadEntry("p2/a.go", 3, missing), "checked", nil, true, []string{partialLine + "p2"}},
		{"missing import of a test file", []string{"p2"}, loadEntry("p2/a_test.go", 3, missing), "checked", nil, nil, nil},
		{"shared broken dependency", []string{"p1", "p2"}, dependency, "skipped", reasonMaybeNoneLoaded, nil, []string{notLoadedMaybeLine + "p1, p2"}},
		{"broken dependency beside a broken package", []string{"p1", "p2"}, dependency + p2, "skipped", reasonMaybeNoneLoaded, nil, []string{notLoadedMaybeLine + "p1, p2"}},
		{"missing import of a dependency", []string{"p2"}, loadEntry("q/a.go", 2, missing), "skipped", reasonMaybeNoneLoaded, nil, []string{notLoadedMaybeLine + "p2"}},
		{"entry that names no package", []string{"p2"}, noPackage, "skipped", reasonMaybeNoneLoaded, nil, []string{notLoadedMaybeLine + "p2"}},
		{"parse error with the code config", []string{"p2"}, configEntry("p2/a.go", "expected declaration"), "skipped", reasonNoneLoaded, nil, []string{noPackageLine + "p2"}},
		{"parse error with the code config beside a clean package", []string{"p1", "p2"}, configEntry("p2/a.go", "expected declaration"), "checked", nil, true, []string{partialLine + "p2"}},
		{"excluded by build constraints", []string{"p2"}, excluded("p2"), "skipped", reasonNoneLoaded, nil, []string{excludedLine + "p2"}},
		{"excluded beside a clean package", []string{"p1", "p2"}, excluded("p2"), "checked", nil, true, []string{excludedLine + "p2"}},
		{"excluded beside a broken package", []string{"p1", "p2"}, p2 + excluded("p1"), "skipped", reasonNoneLoaded, nil, []string{noPackageLine + "p2\n" + excludedLine + "p1"}},
		{"excluded dependency", []string{"p1", "p2"}, excluded("q"), "skipped", reasonMaybeNoneLoaded, nil, []string{notLoadedMaybeLine + "p1, p2"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := logLines(t)
			root := repo(t, map[string]string{"go.mod": goMod, "q/a.go": "package q\n"})
			for _, dir := range tc.dirs {
				writeIn(t, root, map[string]string{dir + "/a.go": "package p\n"})
			}
			entries := strings.ReplaceAll(tc.entries, "ROOT", root)
			bin(t, map[string]string{"staticcheck": printEntries(entries)})
			d, err := Handle(t.Context(), preShell(root, "git commit -am x"), model.HookEnv{DataDir: t.TempDir()})
			if diff := cmp.Diff(tc.told, d.Context); err != nil || diff != "" {
				t.Errorf("Handle(%s) error %v, context (-want +got):\n%s", tc.name, err, diff)
			}
			want := map[string]any{"outcome": tc.outcome, "packages": float64(len(tc.dirs)), "not_compiling": float64(strings.Count(tc.entries, "\n"))}
			recs := logs()
			if !hasRecord(recs, want) || recs[len(recs)-1]["reason"] != tc.reason || recs[len(recs)-1]["importers_unchecked"] != tc.partial {
				t.Errorf("log %v, want a record %v with the reason %v and importers_unchecked %v", recs, want, tc.reason, tc.partial)
			}
		})
	}
}

// The heads of the lines that name what a package that did not load left unchecked.
const (
	noPackageLine      = "Not checked (a package does not load): "
	notLoadedMaybeLine = "Not checked (perhaps not loaded: a package does not load): "
	partialLine        = "Not checked (does not load, nor do packages that import it): "
	excludedLine       = "Not checked (build constraints exclude it; packages that import it are not checked either): "
	maybeLine          = "Not checked (perhaps stopped by a package that does not load): "
	configLine         = "Not checked (staticcheck.conf cannot be read): "
	configMaybeLine    = "Not checked (perhaps stopped by a staticcheck.conf that cannot be read): "
)

// configEntry is an entry with the code staticcheck gives every parse error.
func configEntry(file, message string) string {
	return strings.Replace(loadEntry(file, 1, message), `"code":"compile"`, `"code":"config"`, 1)
}

// excluded is the entry of staticcheck v0.8.2 for a folder whose files build constraints exclude
// all; it names the folder, below ROOT, in its message only.
func excluded(dir string) string {
	return loadEntry("", 0, "build constraints exclude all Go files in ROOT/"+dir)
}

// TestPartlyLoadedBesideFindings: what one package left unchecked follows the findings of another,
// only in the room they leave, and does not silence the notice that no package loaded.
func TestPartlyLoadedBesideFindings(t *testing.T) {
	unixOnly(t)
	const (
		finding = header + "\na.go:3: value never used (SA4006)"
		broken  = "# example.com/m/p2\np2/a.go:2:1: undefined: y"
		other   = "# example.com/m/q\nq/a.go:2:13: undefined: y"
	)
	tests := []struct {
		name, entries, notice string
	}{
		{"a package asked for", loadEntry("", 0, broken), partialLine + "p2"},
		// "." has a finding, so it was checked
		{"a package not asked for", loadEntry("", 0, other), maybeLine + "p2"},
		{"both", loadEntry("", 0, broken) + loadEntry("", 0, other), partialLine + "p2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bin(t, map[string]string{"staticcheck": "printf %s '" + tc.entries + "'\n" + fakeFinding})
			root := commitRepo(t)
			writeIn(t, root, map[string]string{"p2/a.go": "package p\n"})
			env := model.HookEnv{DataDir: t.TempDir(), Budget: model.Budget{Unit: model.Bytes, Max: 1000}, Room: len(finding) + 5}
			for _, want := range [][]string{{finding}, {tc.notice + "\n" + stillOpen}, {stillOpen}} {
				d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env)
				if diff := cmp.Diff(want, d.Context); err != nil || diff != "" {
					t.Errorf("Handle(%s) error %v, context (-want +got):\n%s", tc.name, err, diff)
				}
				env.Room = 1000
			}
			env = model.HookEnv{DataDir: t.TempDir()}
			d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env)
			if diff := cmp.Diff([]string{finding + "\n" + tc.notice}, d.Context); err != nil || diff != "" {
				t.Errorf("Handle(%s, no cap) error %v, context (-want +got):\n%s", tc.name, err, diff)
			}
			bin(t, map[string]string{"staticcheck": printEntries(loadEntry("", 0, "# example.com/m\na.go:3:5: undefined: y") + loadEntry("", 0, broken))})
			d, err = Handle(t.Context(), preShell(root, "git commit -am x"), env)
			if diff := cmp.Diff([]string{noPackageLine + "., p2"}, d.Context); err != nil || diff != "" {
				t.Errorf("Handle(%s, later no package) error %v, context (-want +got):\n%s", tc.name, err, diff)
			}
		})
	}
}

// TestFindingDoesNotHideANamedFolder: staticcheck also analyses the test variants of a package, so
// a folder an entry names can still have findings; it is told. A finding in a test file does not
// show that its folder's package loaded.
func TestFindingDoesNotHideANamedFolder(t *testing.T) {
	unixOnly(t)
	const (
		broken = "# example.com/m/p2\np2/a.go:2:1: undefined: help"
		other  = "# example.com/m/q\nq/a.go:2:13: undefined: y"
	)
	tests := []struct {
		name, file, entry, notice string
	}{
		{"named folder, finding in the package", "p2/a.go", broken, partialLine + "p2"},
		{"named folder, finding in a test file", "p2/a_test.go", broken, partialLine + "p2"},
		{"unclear entry, finding in a test file", "p2/a_test.go", other, maybeLine + "p2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bin(t, map[string]string{"staticcheck": ""})
			root := repo(t, map[string]string{"go.mod": goMod})
			writeIn(t, root, map[string]string{tc.file: "package p\n"})
			finding := loadFinding(root+"/"+tc.file, 1)
			bin(t, map[string]string{"staticcheck": printEntries(loadEntry("", 0, tc.entry) + finding)})
			d, err := Handle(t.Context(), preShell(root, "git commit -am x"), model.HookEnv{DataDir: t.TempDir()})
			want := []string{header + "\n" + tc.file + ":1: value never used (SA4006)\n" + tc.notice}
			if diff := cmp.Diff(want, d.Context); err != nil || diff != "" {
				t.Errorf("Handle(%s) error %v, context (-want +got):\n%s", tc.name, err, diff)
			}
		})
	}
}

// loadFinding is a staticcheck finding line.
func loadFinding(file string, line int) string {
	return strings.Replace(loadEntry(file, line, "value never used"), `"code":"compile"`, `"code":"SA4006"`, 1)
}

// TestPerhapsDoesNotSilenceNoneLoaded: the notice of a run in which perhaps no package loaded does
// not silence the certain one of a later run of the session.
func TestPerhapsDoesNotSilenceNoneLoaded(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": ""})
	root := repo(t, map[string]string{"go.mod": goMod})
	writeIn(t, root, map[string]string{"p1/a.go": "package p\n"})
	env := model.HookEnv{DataDir: t.TempDir()}
	for _, tc := range []struct{ name, output, want string }{
		{"an entry for another package", loadEntry("", 0, "# example.com/m/q\nq/a.go:2:13: undefined: y"), notLoadedMaybeLine + "p1"},
		{"an entry for the package", loadEntry("", 0, "# example.com/m/p1\np1/a.go:2:1: undefined: y"), noPackageLine + "p1"},
	} {
		bin(t, map[string]string{"staticcheck": printEntries(tc.output)})
		d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env)
		if diff := cmp.Diff([]string{tc.want}, d.Context); err != nil || diff != "" {
			t.Errorf("Handle(%s) error %v, context (-want +got):\n%s", tc.name, err, diff)
		}
	}
}

// TestPartlyLoadedDoesNotSilenceNoneLoaded: a notice of a run that checked some packages does not
// silence the one of a later run of the session in which no package is known to be loaded.
func TestPartlyLoadedDoesNotSilenceNoneLoaded(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": ""})
	root := repo(t, map[string]string{"go.mod": goMod})
	writeIn(t, root, map[string]string{"p1/a.go": "package p\n", "imp/a.go": "package p\n"})
	entry := strings.ReplaceAll(excluded("win"), "ROOT", root)
	env := model.HookEnv{DataDir: t.TempDir()}
	for _, tc := range []struct{ name, output, want string }{
		{"a finding beside it", entry + loadFinding(root+"/p1/a.go", 1), header + "\np1/a.go:1: value never used (SA4006)\n" + maybeLine + "imp"},
		{"nothing known to be loaded", entry, notLoadedMaybeLine + "imp, p1"},
	} {
		bin(t, map[string]string{"staticcheck": printEntries(tc.output)})
		d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env)
		if diff := cmp.Diff([]string{tc.want}, d.Context); err != nil || diff != "" {
			t.Errorf("Handle(%s) error %v, context (-want +got):\n%s", tc.name, err, diff)
		}
	}
}

// TestUnreadableConfig: a staticcheck.conf that cannot be read is no finding. The folders below it
// are not checked, the others without a finding perhaps not (they may import one below it). The
// entries are those of staticcheck v0.8.2.
func TestUnreadableConfig(t *testing.T) {
	unixOnly(t)
	const parse = `unexpected EOF; expected value (last key parsed: "checks")`
	config := func(file string) string { return configEntry(file, parse) }
	wrongType := loadEntry("", 0, `toml: line 1 (last key "checks"): incompatible types: TOML value has type int64; destination has type string`)
	const finding = header + "\np1/a.go:1: value never used (SA4006)"
	tests := []struct {
		name    string
		output  string // ROOT stands for the module root
		want    string
		outcome string
		reason  any
	}{
		{"at the module root", config("ROOT/staticcheck.conf"), configLine + "p1, p2", "skipped", reasonConfigUnreadable},
		{"above the module", config("ROOT/../staticcheck.conf"), configLine + "p1, p2", "skipped", reasonConfigUnreadable},
		{"below one folder", loadFinding("ROOT/p1/a.go", 1) + config("ROOT/p2/staticcheck.conf"), finding + "\n" + configLine + "p2", "checked", nil},
		{"below one folder, no finding", config("ROOT/p2/staticcheck.conf"), configMaybeLine + "p1\n" + configLine + "p2", "skipped", reasonMaybeNothingChecked},
		{"of a folder not asked for", config("ROOT/q/staticcheck.conf"), configMaybeLine + "p1, p2", "skipped", reasonMaybeNothingChecked},
		{"a value of the wrong type", wrongType, configMaybeLine + "p1, p2", "skipped", reasonMaybeNothingChecked},
		{"a value of the wrong type, a finding", wrongType + loadFinding("ROOT/p1/a.go", 1), finding + "\n" + configMaybeLine + "p2", "checked", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bin(t, map[string]string{"staticcheck": ""})
			logs := logLines(t)
			root := repo(t, map[string]string{"go.mod": goMod})
			writeIn(t, root, map[string]string{"p1/a.go": "package p\n", "p2/a.go": "package p\n"})
			// printf takes the text as an argument, so the quotes of the messages stay
			bin(t, map[string]string{"staticcheck": printEntries(strings.ReplaceAll(tc.output, "ROOT", root))})
			toldOnce(t, hook{}, root, tc.want, nil)
			recs := logs()
			if !hasRecord(recs, map[string]any{"outcome": tc.outcome, "config_unreadable": true}) || recs[len(recs)-1]["reason"] != tc.reason {
				t.Errorf("log %v, want a %s record with config_unreadable and the reason %v", recs, tc.outcome, tc.reason)
			}
			if detail, _ := recs[len(recs)-1]["detail"].(string); detail == "" || strings.HasPrefix(detail, ":") {
				t.Errorf("log detail = %q, want the message, after the file when the entry names one", detail)
			}
		})
	}
}

// TestChangedGoFilesWithoutHead: before the first commit `git diff HEAD` fails, and every file in
// the index counts as changed.
func TestChangedGoFilesWithoutHead(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := write(t, map[string]string{"a.go": "package m\n"})
	git(t, root, "init", "-q")
	git(t, root, "add", "a.go")
	top, files, err := changedGoFiles(t.Context(), root)
	if want := []string{filepath.Join(root, "a.go")}; err != nil || top != root || !slices.Equal(files, want) {
		t.Errorf("changedGoFiles(no HEAD) = %q, %q, %v, want %q, %q, nil", top, files, err, root, want)
	}
}

// TestSilentReasonsAreSetupItems: the commit check stays log-only for no tool and for a too old
// staticcheck on PATH because the setup item reports both.
func TestSilentReasonsAreSetupItems(t *testing.T) {
	unixOnly(t)
	for _, tc := range []struct {
		name, reason string
		tools        map[string]string
	}{
		{"no_tool", reasonNoTool, map[string]string{}},
		{"too_old", reasonTooOld, map[string]string{"staticcheck": "echo 'could not import x (unsupported version: 2)' >&2\nexit 1\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin(t, tc.tools)
			logs := logLines(t)
			root := commitRepo(t)
			env := model.HookEnv{DataDir: t.TempDir()}
			if d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env); err != nil || len(d.Context) != 0 {
				t.Errorf("Handle = %q, %v, want silence", d.Context, err)
			}
			if !hasRecord(logs(), map[string]any{"outcome": "skipped", "reason": tc.name}) {
				t.Errorf("log %v, want a %s record", logs(), tc.name)
			}
			res, err := detectTool(t.Context(), toolProbe(root))
			if err != nil || !res.Missing || res.Vars["reason"] != tc.reason {
				t.Errorf("detectTool = %+v, %v, want missing with reason %q", res, err, tc.reason)
			}
		})
	}
}

// noGo is what staticcheck prints without a go command (staticcheck 0.8.2 -f json).
const noGo = `echo 'err: go command required, not found: exec: "go": executable file not found in $PATH: stderr: ' >&2
exit 1
`

// TestNotCheckedIsTold: what no setup item reports is told once per agent of a session, with the
// package folders.
func TestNotCheckedIsTold(t *testing.T) {
	unixOnly(t)
	const toolchain = "echo 'go: go.mod requires go >= 1.99 (running go 1.24; GOTOOLCHAIN=local)' >&2\nexit 1\n"
	for _, tc := range []struct {
		name, notice string
		tools        map[string]string
		mod          string
		reason       string // the log reason
	}{
		{"over the cap", "Not checked (output over the cap): .", map[string]string{"staticcheck": "head -c 5000000 /dev/zero\n"}, goMod, "output over the cap"},
		{"toolchain", "Not checked (toolchain not available): .", map[string]string{"staticcheck": toolchain}, goMod, "toolchain not available"},
		{"no go", "Not checked (no go binary): .", map[string]string{"staticcheck": noGo}, goMod, "no go binary"},
		{"go tool too old", "Not checked (staticcheck is built with an older Go): .",
			map[string]string{"go": "case \"$1\" in tool) echo 'unsupported version 3 for export data' >&2; exit 1;; esac\n"}, toolDirective, "too_old"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin(t, tc.tools)
			if _, ok := tc.tools["staticcheck"]; ok {
				linkTool(t, "head")
			}
			logs := logLines(t)
			root := repo(t, map[string]string{"go.mod": tc.mod, "a.go": "package m\n"})
			writeIn(t, root, map[string]string{"a.go": "package m\n\nvar x = 1\n"})
			env := model.HookEnv{DataDir: t.TempDir()}
			d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env)
			if err != nil || len(d.Context) != 1 || d.Context[0] != tc.notice {
				t.Errorf("Handle = %q, %v, want [%q]", d.Context, err, tc.notice)
			}
			if !hasRecord(logs(), map[string]any{"outcome": "skipped", "reason": tc.reason}) {
				t.Errorf("log %v, want a skipped record with reason %q", logs(), tc.reason)
			}
			if d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env); err != nil || len(d.Context) != 0 {
				t.Errorf("Handle(again) = %q, %v, want silence", d.Context, err)
			}
			if tc.name == "no go" { // the setup probe fails there, so the item does not report it
				if res, err := detectTool(t.Context(), toolProbe(root)); err == nil {
					t.Errorf("detectTool = %+v, nil, want the probe to fail", res)
				}
			}
		})
	}
}

// TestNotCheckedBesideFindings: a module that was checked keeps its findings; the notice of the
// other one follows them, and only when it fits.
func TestNotCheckedBesideFindings(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": "case $(pwd -P) in */sub) head -c 5000000 /dev/zero; exit 0;; esac\n" + fakeFinding})
	linkTool(t, "head")
	root := repo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", "sub/go.mod": goMod, "sub/b.go": "package b\n"})
	writeIn(t, root, map[string]string{"a.go": "package m\n\nvar x = 1\n", "sub/b.go": "package b\n\nvar y = 1\n"})
	finding := header + "\na.go:3: value never used (SA4006)"
	const notice = "Not checked (output over the cap): sub"
	env := model.HookEnv{DataDir: t.TempDir()}
	d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env)
	if want := finding + "\n" + notice; err != nil || len(d.Context) != 1 || d.Context[0] != want {
		t.Errorf("Handle = %q, %v, want [%q]", d.Context, err, want)
	}
	env = model.HookEnv{DataDir: t.TempDir(), Budget: model.Budget{Unit: model.Bytes, Max: 1000}, Room: len(finding) + 5}
	d, err = Handle(t.Context(), preShell(root, "git commit -am x"), env)
	if err != nil || len(d.Context) != 1 || d.Context[0] != finding {
		t.Errorf("Handle(room for the finding) = %q, %v, want [%q]", d.Context, err, finding)
	}
	env.Room = 1000
	if d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env); err != nil || len(d.Context) != 1 || d.Context[0] != notice+"\n"+stillOpen {
		t.Errorf("Handle(next run) = %q, %v, want the notice %q and the open finding", d.Context, err, notice)
	}
	// no room for the finding: the notice alone, without a header over nothing
	env = model.HookEnv{DataDir: t.TempDir(), Budget: model.Budget{Unit: model.Bytes, Max: 1000}, Room: len(notice)}
	if d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env); err != nil || len(d.Context) != 1 || d.Context[0] != notice {
		t.Errorf("Handle(room for the notice only) = %q, %v, want [%q]", d.Context, err, notice)
	}
}

// linkTool links a host tool into the fake bin folder that PATH is.
func linkTool(t *testing.T, name string) {
	t.Helper()
	old := os.Getenv("PATH")
	p, err := exec.LookPath(name)
	if err != nil {
		for _, dir := range []string{"/usr/bin", "/bin"} {
			if _, serr := os.Stat(filepath.Join(dir, name)); serr == nil {
				p, err = filepath.Join(dir, name), nil
				break
			}
		}
	}
	if err != nil {
		t.Skipf("no %s", name)
	}
	if err := os.Symlink(p, filepath.Join(old, name)); err != nil {
		t.Fatal(err)
	}
}

// TestOverCapOfBothHooksIsTold: what the vet hook told does not silence this hook.
func TestOverCapOfBothHooksIsTold(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": "head -c 5000000 /dev/zero\n"})
	linkTool(t, "head")
	root := commitRepo(t)
	env := model.HookEnv{DataDir: t.TempDir()}
	reported.Open(env.DataDir, "s1", "").Record(t.Context(), []reported.Key{gonotice.Key(root, gonotice.VetOverCap)})
	want := "Not checked (output over the cap): ."
	if d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env); err != nil || len(d.Context) != 1 || d.Context[0] != want {
		t.Errorf("Handle = %q, %v, want [%q]", d.Context, err, want)
	}
}

// stillOpen is the line of a commit whose one finding was told before.
const stillOpen = "staticcheck: 1 finding told before is still open on the lines this commit changes."

// toldOnce runs the commit check twice with one data folder: the first run says want, the second
// nothing, or only that the finding in want is still open.
func toldOnce(t *testing.T, h hook, root, want string, options map[string]any) {
	t.Helper()
	env := model.HookEnv{DataDir: t.TempDir(), Options: model.NewOptions(options)}
	var again []string
	if strings.HasPrefix(want, header) {
		again = []string{stillOpen}
	}
	for _, wanted := range [][]string{{want}, again} {
		d, err := h.handle(t.Context(), preShell(root, "git commit -am x"), env)
		if diff := cmp.Diff(wanted, d.Context); err != nil || diff != "" {
			t.Errorf("handle error %v, context (-want +got):\n%s", err, diff)
		}
	}
}

// TestListingFailureIsTold: a git that cannot list the changed files leaves the commit unchecked,
// although the commit itself may work.
func TestListingFailureIsTold(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": fakeFinding})
	logs := logLines(t)
	root := commitRepo(t)
	breakFilter(t, root, "*.go")
	writeIn(t, root, map[string]string{"a.go": "package m\n\nvar y = 1\n"})
	toldOnce(t, hook{}, root, "Not checked (git failed): .", nil)
	if !hasRecord(logs(), map[string]any{"outcome": "error", "step": "changed files"}) {
		t.Errorf("log %v, want an error record of the listing", logs())
	}
}

// TestUnknownRootIsTold: a repository whose root git cannot name is not a folder outside Git.
func TestUnknownRootIsTold(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": fakeFinding})
	root := commitRepo(t)
	if err := os.Remove(filepath.Join(root, ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	toldOnce(t, hook{}, root, "Not checked (git failed): .", nil)
}

// failingGit puts a git first on PATH that ends with exit 128 when arg is one of its arguments.
func failingGit(t *testing.T, arg string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake git is a shell script")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\" " + arg + " \"*) exit 128;; esac\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(filepath.ListSeparator)+os.Getenv("PATH"))
}

// TestGitFailureIsTold: a file that git cannot compare with HEAD is named, not read as unchanged or
// as changed in every line.
func TestGitFailureIsTold(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": fakeFinding})
	root := commitRepo(t)
	failingGit(t, "-U0")
	toldOnce(t, hook{}, root, "Not checked (git failed): a.go", nil)
}

// TestExcludedFileIsTold: staticcheck does not see a file that this host does not build. When the
// whole folder is excluded, the folder is named and not the file too.
func TestExcludedFileIsTold(t *testing.T) {
	unixOnly(t)
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on PATH")
	}
	for _, tc := range []struct{ name, file, output, want string }{
		{"beside a file that is built", "b.go", "exit 0\n", "Not checked (not in this host's build): b.go"},
		// as when staticcheck used up the time: go list no longer answers after it
		{"whatever happens during the run", "b.go", "echo broken > go.mod\nexit 0\n", "Not checked (not in this host's build): b.go"},
		{"alone in its folder", "p1/b.go", excluded("p1"), excludedLine + "p1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := commitRepo(t)
			writeIn(t, root, map[string]string{"a.go": "package m\n\nvar z = 1\n", tc.file: "//go:build ignore\n\npackage p\n"})
			staticcheck := tc.output
			if strings.HasPrefix(tc.output, "{") {
				staticcheck = printEntries(strings.ReplaceAll(tc.output, "ROOT", root))
			}
			bin(t, map[string]string{
				"go":          "exec '" + goTool + "' \"$@\"\n",
				"staticcheck": staticcheck,
			})
			toldOnce(t, hook{}, root, tc.want, nil)
		})
	}
}

// TestListingTimeoutIsTold: the budget ends in the listing, or before git has named the root.
func TestListingTimeoutIsTold(t *testing.T) {
	unixOnly(t)
	for _, tc := range []struct {
		name    string
		h       hook
		sleeps  bool
		options map[string]any
	}{
		{"in the diff", hook{}, true, map[string]any{"budget_ms": 500}},
		{"before the root is known", hook{clock: func() time.Time { return time.Now().Add(-time.Hour) }}, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin(t, map[string]string{"staticcheck": fakeFinding})
			logs := logLines(t)
			root := commitRepo(t)
			if tc.sleeps {
				breakFilter(t, root, "*.go")
				git(t, root, "config", "filter.broken.clean", "sleep 20")
				writeIn(t, root, map[string]string{"a.go": "package m\n\nvar y = 1\n"})
			}
			start := time.Now()
			toldOnce(t, tc.h, root, "Not checked (time): .", tc.options)
			if took := time.Since(start); took > 10*time.Second {
				t.Errorf("handle took %v, want it stopped near the budget", took)
			}
			if !hasRecord(logs(), map[string]any{"outcome": "timeout", "step": "changed files"}) {
				t.Errorf("log %v, want a timeout record of the listing", logs())
			}
		})
	}
}

func TestListingCause(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ended bool
		top   string
		err   error
		want  gonotice.Cause
	}{
		{"listed", false, "/r", nil, ""},
		{"listed as the time ran out", true, "/r", nil, ""},
		{"outside Git", false, "", nil, ""},
		{"no root in time", true, "", nil, gonotice.StaticcheckListTimeout},
		{"diff out of time", true, "/r", errGit, gonotice.StaticcheckListTimeout},
		{"diff fails", false, "/r", errGit, gonotice.StaticcheckListFailed},
		{"no root in a repository", false, "", errGit, gonotice.StaticcheckListFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := listingCause(tc.ended, tc.top, tc.err); got != tc.want {
				t.Errorf("listingCause(%v, %q, %v) = %q, want %q", tc.ended, tc.top, tc.err, got, tc.want)
			}
		})
	}
}

// TestFailedRunIsTold: a staticcheck that fails without output checked nothing.
func TestFailedRunIsTold(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": "echo boom >&2\nexit 2\n"})
	logs := logLines(t)
	root := commitRepo(t)
	toldOnce(t, hook{}, root, "Not checked (staticcheck failed): .", nil)
	if !hasRecord(logs(), map[string]any{"outcome": "error"}) {
		t.Errorf("log %v, want an error record", logs())
	}
}

// TestNoPackageLoadedIsTold: at the commit, a package that does not compile is named.
func TestNoPackageLoadedIsTold(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": printEntries(loadEntry("", 0, "# example.com/m\na.go:3:5: undefined: y"))})
	logs := logLines(t)
	root := commitRepo(t)
	toldOnce(t, hook{}, root, "Not checked (a package does not load): .", nil)
	want := map[string]any{"outcome": "skipped", "reason": reasonNoneLoaded, "detail": "# example.com/m", "not_compiling": float64(1)}
	if !hasRecord(logs(), want) {
		t.Errorf("log %v, want a record %v", logs(), want)
	}
}
