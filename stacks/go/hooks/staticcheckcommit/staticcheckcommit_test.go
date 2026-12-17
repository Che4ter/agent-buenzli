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
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/modcache"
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
			if _, err := runStaticcheck(t.Context(), mod, []string{filepath.Join(dir, "staticcheck")}, []string{"."}); !errors.Is(err, ErrToolTooOld) {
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
			rel = append(rel, relTo(root, f))
		}
		have = append(have, got{relTo(root, m.root), rel, m.patterns()})
	}
	want := []got{
		{"a", []string{filepath.Join("a", "x.go")}, []string{"."}},
		{"b", []string{filepath.Join("b", "sub", "z.go"), filepath.Join("b", "y.go")}, []string{"./sub", "."}},
	}
	if diff := cmp.Diff(want, have); diff != "" || len(orphans) != 0 {
		t.Errorf("byModule(changedGoFiles) mismatch (-want +got):\n%s\norphans %v", diff, orphans)
	}
}

func TestCommitDirs(t *testing.T) {
	abs := "/x" // absolute on this host: Windows needs a volume
	if runtime.GOOS == "windows" {
		abs = "C:/x"
	}
	cases := []struct {
		name, command string
		want          []string
	}{
		{"plain", "git commit -m x", []string{"/w"}},
		{"relative -C", "git -C sub commit", []string{filepath.Join("/w", "sub")}},
		{"absolute -C", "git -C " + abs + " commit", []string{filepath.Clean(abs)}},
		{"twice", "git commit && git commit --amend", []string{"/w"}},
		{"no commit", "git status", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := commitDirs(model.Event{Kind: model.PreShell, Cwd: "/w", Command: c.command})
			if !slices.Equal(got, c.want) {
				t.Errorf("commitDirs(%q) = %v, want %v", c.command, got, c.want)
			}
		})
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
	if d, err := Handle(t.Context(), preShell(root, "git commit -m x"), env); err != nil || len(d.Context) != 0 {
		t.Errorf("Handle(second commit) = %q, %v, want nothing (reported once per session)", d.Context, err)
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
	if third, err := Handle(t.Context(), preShell(root, "git commit -am x"), env); err != nil || len(third.Context) != 0 {
		t.Errorf("Handle(third commit) = %q, %v, want nothing", third.Context, err)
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
		{"no tool", map[string]string{}, map[string]any{"outcome": "skipped", "reason": "no_tool"}},
		{"too old", map[string]string{"staticcheck": "echo 'could not import x (unsupported version: 2)' >&2\nexit 1\n"}, map[string]any{"outcome": "skipped", "reason": "too_old"}},
		{"toolchain", map[string]string{"staticcheck": "echo 'go: go.mod requires go >= 1.99 (running go 1.24; GOTOOLCHAIN=local)' >&2\nexit 1\n"}, map[string]any{"outcome": "skipped", "reason": "toolchain not available"}},
		{"not compiling", map[string]string{"staticcheck": `echo '{"code":"compile","location":{"file":"","line":0},"message":"a.go:3:5: undefined: y"}'` + "\nexit 1\n"}, map[string]any{"outcome": "checked", "issues": float64(0), "not_compiling": float64(1)}},
		{"failing run", map[string]string{"staticcheck": "echo boom >&2\nexit 2\n"}, map[string]any{"outcome": "error"}},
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
	got := render(nil, fresh, 12, nil, "/w", "/w")
	if n := strings.Count(got, "\na.go:"); n != 12 || !strings.HasSuffix(got, "\n(1 more not shown)") {
		t.Errorf("render(13 findings) = %q, want 12 findings and %q", got, "(1 more not shown)")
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
		"decision: if the tool runs, report the findings", "module cache: not probed by explain", "logs modules_missing"} {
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

// lookupEntry is staticcheck's compile entry for an import whose module is not in the module
// cache, under GOPROXY=off (staticcheck exits 0 then).
const lookupEntry = `echo '{"code":"compile","severity":"error","location":{"file":"a.go","line":7,"column":2},"end":{"file":"","line":0,"column":0},"message":"module lookup disabled by GOPROXY=off"}'` + "\n"

const rootNotice = "Go checks skipped in the module at the project root: its dependencies are not in the module cache (the hooks never download). Run go mod download there, then the checks resume."

// TestHandleModulesMissing: a run of compile entries only, one naming the missing module cache, is
// logged modules_missing and told once per agent of a session per module; vet_changed's notice for
// the same module (the shared key) counts as told.
func TestHandleModulesMissing(t *testing.T) {
	unixOnly(t)
	cases := []struct{ name, script string }{
		{"lookup disabled", lookupEntry + "exit 0\n"},
		{"go.sum entry and undefined", `echo '{"code":"compile","location":{"file":"a.go","line":3,"column":5},"message":"undefined: y"}'` + "\n" +
			`echo '{"code":"compile","location":{"file":"a.go","line":2,"column":8},"message":"missing go.sum entry for module providing package example.com/dep (imported by example.com/m); to add:\\n\\tgo get example.com/m"}'` + "\nexit 1\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bin(t, map[string]string{"staticcheck": c.script})
			logs := logLines(t)
			root := commitRepo(t)
			env := model.HookEnv{DataDir: t.TempDir()}
			d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env)
			if err != nil || len(d.Context) != 1 || d.Context[0] != rootNotice {
				t.Errorf("Handle(%s) = %q, %v, want [%q]", c.name, d.Context, err, rootNotice)
			}
			if d, err := Handle(t.Context(), preShell(root, "git commit -am x"), env); err != nil || len(d.Context) != 0 {
				t.Errorf("Handle(%s, again) = %q, %v, want nothing", c.name, d.Context, err)
			}
			if !hasRecord(logs(), map[string]any{"outcome": "skipped", "reason": "modules_missing", "packages": float64(1)}) {
				t.Errorf("log %v, want a modules_missing record", logs())
			}
		})
	}
}

// TestHandleModulesMissingSharedWithVet: the notice is told on a fresh session, and not told when
// vet_changed's key for the module (modcache.Key of the module root, as vet names it) is already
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
	reported.Open(told.DataDir, "s1", "").Record(t.Context(), []reported.Key{modcache.Key(root)})
	if d, err := Handle(t.Context(), preShell(root, "git commit -am x"), told); err != nil || len(d.Context) != 0 {
		t.Errorf("Handle(notice already told by vet) = %q, %v, want nothing", d.Context, err)
	}
}

// TestGoToolWithToolModuleMissing: `go tool staticcheck` whose tool module is not in the module
// cache fails with no output; that is the modules_missing cause, not a plain failure.
func TestGoToolWithToolModuleMissing(t *testing.T) {
	unixOnly(t)
	dir := bin(t, map[string]string{"go": "echo 'go: downloading honnef.co/go/tools v0.8.2' >&2\necho 'cannot find module providing package honnef.co/go/tools/cmd/staticcheck: module lookup disabled by GOPROXY=off' >&2\nexit 1\n"})
	mod := write(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	res, err := runStaticcheck(t.Context(), mod, []string{filepath.Join(dir, "go"), "tool", "staticcheck"}, []string{"."})
	want := "cannot find module providing package honnef.co/go/tools/cmd/staticcheck: module lookup disabled by GOPROXY=off"
	if err != nil || res.missing != want {
		t.Errorf("runStaticcheck(tool module missing) = %q, %v, want missing %q, nil", res.missing, err, want)
	}
}

// TestGoToolFailureStaysAnError: a failure with no output and no module-cache marker is still an
// error.
func TestGoToolFailureStaysAnError(t *testing.T) {
	unixOnly(t)
	dir := bin(t, map[string]string{"go": "echo 'boom' >&2\nexit 1\n"})
	mod := write(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	if _, err := runStaticcheck(t.Context(), mod, []string{filepath.Join(dir, "go"), "tool", "staticcheck"}, []string{"."}); !errors.Is(err, errFailed) {
		t.Errorf("runStaticcheck(boom) error = %v, want errFailed", err)
	}
}

// TestHandleRealFindingWithCompileEntry: a run with a real finding and a compile entry naming the
// module cache stays checked and reports the finding.
func TestHandleRealFindingWithCompileEntry(t *testing.T) {
	unixOnly(t)
	bin(t, map[string]string{"staticcheck": lookupEntry + fakeFinding})
	logs := logLines(t)
	root := commitRepo(t)
	d, err := Handle(t.Context(), preShell(root, "git commit -am x"), model.HookEnv{DataDir: t.TempDir()})
	want := header + "\na.go:3: value never used (SA4006)"
	if err != nil || len(d.Context) != 1 || d.Context[0] != want {
		t.Errorf("Handle(finding + compile entry) = %q, %v, want [%q]", d.Context, err, want)
	}
	if !hasRecord(logs(), map[string]any{"outcome": "checked", "issues": float64(1), "not_compiling": float64(1)}) {
		t.Errorf("log %v, want a checked record with 1 issue and not_compiling 1", logs())
	}
}

func TestGitLinesKeepsTheCauseKind(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no git
	_, _, err := gitLines(t.Context(), t.TempDir(), "diff")
	if !errors.Is(err, errGit) || !errors.Is(err, exec.ErrNotFound) || errkind.Of(err) != errkind.NotFound {
		t.Errorf("gitLines(no git) = %v (kind %q); want errGit and exec.ErrNotFound, kind %q", err, errkind.Of(err), errkind.NotFound)
	}
}
