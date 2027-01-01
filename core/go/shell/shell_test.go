package shell

import (
	"bufio"
	"context"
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

	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

var suffixes = []string{".ex", ".exs"}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=demo", "GIT_AUTHOR_EMAIL=demo@example.invalid",
		"GIT_COMMITTER_NAME=demo", "GIT_COMMITTER_EMAIL=demo@example.invalid")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// project makes a project: two committed source files, one of them dirty.
func newProject(t *testing.T) (root, data, logPath string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(base, "demo_app")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "init", "-q")
	writeFile(t, filepath.Join(root, "lib/clean.ex"), "clean\n")
	writeFile(t, filepath.Join(root, "lib/dirty.ex"), "dirty\n")
	writeFile(t, filepath.Join(root, "README.md"), "readme\n")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "init")
	writeFile(t, filepath.Join(root, "lib/dirty.ex"), "dirty before the call\n")
	logPath = filepath.Join(base, "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	return root, filepath.Join(base, "plugin-data"), logPath
}

func event(root string, kind model.EventKind, session, tool string) model.Event {
	return model.Event{Kind: kind, Harness: "codex", Cwd: root, Start: root, Root: root, SessionID: session, ToolUseID: tool}
}

func env(data string) model.HookEnv {
	return model.HookEnv{PluginRoot: "/tmp/plugin/hooks", DataDir: data}
}

func logged(t *testing.T, path string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var rec map[string]any
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatalf("log line %q: %v", sc.Text(), err)
		}
		out = append(out, rec)
	}
	return out
}

func lastReason(t *testing.T, logPath string) string {
	t.Helper()
	recs := logged(t, logPath)
	if len(recs) == 0 {
		t.Fatal("nothing was logged")
	}
	reason, _ := recs[len(recs)-1]["reason"].(string)
	return reason
}

func stateFiles(t *testing.T, data string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(data, "shell-snapshots"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}

func rel(root string, files []string) []string {
	out := []string{}
	for _, f := range files {
		r, _ := filepath.Rel(root, f)
		out = append(out, filepath.ToSlash(r))
	}
	return out
}

// TestStateName: one name per (root, session, call), whatever way the root is written.
func TestStateName(t *testing.T) {
	name := StateName("/tmp/demo_app", "s1", "t1")
	if got := StateName("/tmp//demo_app/", "s1", "t1"); got != name {
		t.Errorf("StateName of the root written another way = %q, want %q", got, name)
	}
	for _, c := range [][3]string{{"/tmp/demo", "s1", "t1"}, {"/tmp/demo_app", "s2", "t1"}, {"/tmp/demo_app", "s1", "t2"}, {"/tmp/demo_app", "s1t1", ""}} {
		if got := StateName(c[0], c[1], c[2]); got == name {
			t.Errorf("StateName(%q) is the name of another call", c)
		}
	}
}

func TestNewAndModifiedFilesReported(t *testing.T) {
	root, data, _ := newProject(t)
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	writeFile(t, filepath.Join(root, "lib/dirty.ex"), "dirty, changed again by the call\n")
	writeFile(t, filepath.Join(root, "lib/clean.ex"), "clean, now changed\n")
	writeFile(t, filepath.Join(root, "lib/deep/new.exs"), "new\n")
	got := Changed(context.Background(), event(root, "post_shell", "s1", "t1"), env(data), suffixes)
	if want := []string{"lib/clean.ex", "lib/deep/new.exs", "lib/dirty.ex"}; !slices.Equal(rel(root, got), want) {
		t.Errorf("changed %v, want %v", rel(root, got), want)
	}
}

// The caller's pathspec variables must not hide a changed file from the check.
func TestChangedUnderPathspecVars(t *testing.T) {
	for _, name := range []string{"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS"} {
		t.Run(name, func(t *testing.T) {
			root, data, _ := newProject(t)
			t.Setenv(name, "1")
			Snapshot(t.Context(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
			writeFile(t, filepath.Join(root, "lib/deep/new.exs"), "new\n")
			got := Changed(t.Context(), event(root, "post_shell", "s1", "t1"), env(data), suffixes)
			if want := []string{"lib/deep/new.exs"}; !slices.Equal(rel(root, got), want) {
				t.Errorf("Changed() = %v, want %v", rel(root, got), want)
			}
		})
	}
}

func TestSnapshotConsumedOnce(t *testing.T) {
	root, data, logPath := newProject(t)
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	if n := len(stateFiles(t, data)); n != 1 {
		t.Fatalf("%d state files after the snapshot", n)
	}
	writeFile(t, filepath.Join(root, "lib/clean.ex"), "changed\n")
	post := event(root, "post_shell", "s1", "t1")
	if got := Changed(context.Background(), post, env(data), suffixes); !slices.Equal(rel(root, got), []string{"lib/clean.ex"}) {
		t.Errorf("changed %v", got)
	}
	if n := len(stateFiles(t, data)); n != 0 {
		t.Errorf("%d state files after the read", n)
	}
	if got := Changed(context.Background(), post, env(data), suffixes); got != nil {
		t.Errorf("a second read gave %v", got)
	}
	if r := lastReason(t, logPath); r != "no shell snapshot for this tool call" {
		t.Errorf("reason %q", r)
	}
}

func TestChangedFilesSortedByNameBytes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file names are UTF-16: a name with an undecodable byte cannot exist")
	}
	// bytewise order: an undecodable byte 0xff sorts after U+E000 (0xee 0x80 0x80)
	root, data, _ := newProject(t)
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	writeFile(t, filepath.Join(root, "lib/\xff.ex"), "a\n")
	writeFile(t, filepath.Join(root, "lib/.ex"), "b\n")
	got := Changed(context.Background(), event(root, "post_shell", "s1", "t1"), env(data), suffixes)
	want := []string{"lib/.ex", "lib/\xff.ex"}
	if !slices.Equal(rel(root, got), want) {
		t.Errorf("changed %q, want %q", rel(root, got), want)
	}
}

func TestMissingPartsSkipped(t *testing.T) {
	for _, missing := range []string{"tool_use_id", "session_id", "data_dir", "root"} {
		t.Run(missing, func(t *testing.T) {
			root, data, logPath := newProject(t)
			pre := event(root, "pre_shell", "s1", "t1")
			hook := env(data)
			switch missing {
			case "tool_use_id":
				pre.ToolUseID = ""
			case "session_id":
				pre.SessionID = ""
			case "data_dir":
				hook = env("")
			case "root":
				pre.Root = ""
			}
			Snapshot(context.Background(), pre, hook, suffixes)
			if _, err := os.Stat(filepath.Join(data, "shell-snapshots")); err == nil {
				t.Errorf("%s: a state folder was written", missing)
			}
			post := pre
			post.Kind = "post_shell"
			if got := Changed(context.Background(), post, hook, suffixes); got != nil {
				t.Errorf("%s: changed %v", missing, got)
			}
			recs := logged(t, logPath)
			if len(recs) != 2 {
				t.Fatalf("%s: %d log lines", missing, len(recs))
			}
			for _, rec := range recs {
				if r, _ := rec["reason"].(string); !strings.HasPrefix(r, "shell check without") {
					t.Errorf("%s: reason %q", missing, r)
				}
			}
		})
	}
}

func TestMissingPartsAreNamedInOrder(t *testing.T) {
	_, data, logPath := newProject(t)
	Snapshot(context.Background(), model.Event{Kind: "pre_shell", Cwd: "/x"}, env(data), suffixes)
	if r := lastReason(t, logPath); r != "shell check without Git worktree, session_id, tool_use_id" {
		t.Errorf("reason %q", r)
	}
	Snapshot(context.Background(), model.Event{Kind: "pre_shell", Root: "/x"}, env(""), suffixes)
	if r := lastReason(t, logPath); r != "shell check without data_dir, session_id, tool_use_id" {
		t.Errorf("reason %q", r)
	}
}

func TestGitStatusFailureSkippedAndSnapshotConsumed(t *testing.T) {
	root, data, logPath := newProject(t)
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	fakegit.Install(t, fakegit.Rule{Sub: "status", Exit: 128})
	if got := Changed(context.Background(), event(root, "post_shell", "s1", "t1"), env(data), suffixes); got != nil {
		t.Errorf("changed %v", got)
	}
	if n := len(stateFiles(t, data)); n != 0 {
		t.Errorf("%d state files left", n)
	}
	if r := lastReason(t, logPath); r != "git status failed" {
		t.Errorf("reason %q", r)
	}
	// without a working git, no snapshot is written either
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t2"), env(data), suffixes)
	if n := len(stateFiles(t, data)); n != 0 {
		t.Errorf("%d state files after a failed snapshot", n)
	}
}

func TestGitMissingSkipped(t *testing.T) {
	root, data, logPath := newProject(t)
	t.Setenv("PATH", t.TempDir())
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	if n := len(stateFiles(t, data)); n != 0 {
		t.Errorf("%d state files", n)
	}
	if got := Changed(context.Background(), event(root, "post_shell", "s1", "t1"), env(data), suffixes); got != nil {
		t.Errorf("changed %v", got)
	}
	var reasons []string
	for _, rec := range logged(t, logPath) {
		reasons = append(reasons, rec["reason"].(string))
	}
	if want := []string{"git status failed", "no shell snapshot for this tool call"}; !slices.Equal(reasons, want) {
		t.Errorf("reasons %v, want %v", reasons, want)
	}
}

func TestGitStatusTimeoutSkipped(t *testing.T) {
	root, data, logPath := newProject(t)
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	fakegit.Install(t, fakegit.Rule{Sub: "status", Sleep: 30 * time.Second})
	if got := changed(context.Background(), event(root, "post_shell", "s1", "t1"), env(data), suffixes, 500*time.Millisecond); got != nil {
		t.Errorf("changed %v", got)
	}
	if r := lastReason(t, logPath); r != "git status timed out" {
		t.Errorf("reason %q", r)
	}
}

// A caller that cancels its context during git status takes the timeout branch.
func TestGitStatusCancelSkippedAsTimeout(t *testing.T) {
	root, data, logPath := newProject(t)
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	fakegit.Install(t, fakegit.Rule{Sub: "status", Sleep: 30 * time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	timer := time.AfterFunc(300*time.Millisecond, cancel)
	defer timer.Stop()
	if got := Changed(ctx, event(root, "post_shell", "s1", "t1"), env(data), suffixes); got != nil {
		t.Errorf("changed %v", got)
	}
	if r := lastReason(t, logPath); r != "git status timed out" {
		t.Errorf("reason %q", r)
	}
}

func TestUnwritableStateDirLogged(t *testing.T) {
	root, data, logPath := newProject(t)
	writeFile(t, filepath.Join(data, "shell-snapshots"), "a file where the state folder belongs\n")
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	rec := logged(t, logPath)[0]
	if rec["outcome"] != "error" || rec["reason"] != "shell snapshot not written" || rec["error"] == nil {
		t.Errorf("log %v", rec)
	}
}

func TestStalePrunedFreshKept(t *testing.T) {
	root, data, _ := newProject(t)
	folder := filepath.Join(data, "shell-snapshots")
	writeFile(t, filepath.Join(folder, "stale"), "{}")
	writeFile(t, filepath.Join(folder, "fresh"), "{}")
	old := time.Now().Add(-StaleAfter - time.Minute) // TIME-01: file mtimes are wall-clock, so is their age
	if err := os.Chtimes(filepath.Join(folder, "stale"), old, old); err != nil {
		t.Fatal(err)
	}
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	names := stateFiles(t, data)
	if slices.Contains(names, "stale") || !slices.Contains(names, "fresh") || len(names) != 2 {
		t.Errorf("state files %v", names)
	}
}

func TestTwoCallsSameSessionKeptApart(t *testing.T) {
	root, data, _ := newProject(t)
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	writeFile(t, filepath.Join(root, "lib/a.ex"), "a\n")
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t2"), env(data), suffixes)
	writeFile(t, filepath.Join(root, "lib/b.ex"), "b\n")
	post := func(id string) []string {
		return rel(root, Changed(context.Background(), event(root, "post_shell", "s1", id), env(data), suffixes))
	}
	if got := post("t2"); !slices.Equal(got, []string{"lib/b.ex"}) {
		t.Errorf("t2: %v", got)
	}
	if got := post("t1"); !slices.Equal(got, []string{"lib/a.ex", "lib/b.ex"}) {
		t.Errorf("t1: %v", got)
	}
}

func TestOtherSessionDoesNotReadTheSnapshot(t *testing.T) {
	root, data, _ := newProject(t)
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	if got := Changed(context.Background(), event(root, "post_shell", "s2", "t1"), env(data), suffixes); got != nil {
		t.Errorf("changed %v", got)
	}
	if n := len(stateFiles(t, data)); n != 1 {
		t.Errorf("%d state files", n)
	}
}

func TestStateDirMode0700(t *testing.T) {
	root, data, _ := newProject(t)
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	folder := filepath.Join(data, "shell-snapshots")
	if info, err := os.Stat(folder); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o700) { // Windows has no POSIX modes
		t.Errorf("folder %v %v", info, err)
	}
	names := stateFiles(t, data)
	if len(names) != 1 {
		t.Fatalf("state files %v", names)
	}
	if names[0] != StateName(root, "s1", "t1") {
		t.Errorf("state name %s", names[0])
	}
	info, err := os.Stat(filepath.Join(folder, names[0]))
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Errorf("file %v %v", info, err)
	}
	raw, _ := os.ReadFile(filepath.Join(folder, names[0]))
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc) != 2 || doc["lib/dirty.ex"] == nil || doc[takenAt] == nil {
		t.Errorf("snapshot %s (%v)", raw, err)
	}
	// nothing written outside the data dir's state folder
	entries, _ := os.ReadDir(data)
	if len(entries) != 1 || entries[0].Name() != "shell-snapshots" {
		t.Errorf("data dir holds %v", entries)
	}
}

func TestCorruptSnapshotSkipped(t *testing.T) {
	for _, content := range []string{"not json", "[]", "1", "null", "\xff\xfe", "{}}", "{} {}", "{} ]", "{\"a\":1}x"} {
		t.Run(fmt.Sprintf("%q", content), func(t *testing.T) {
			root, data, logPath := newProject(t)
			Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
			names := stateFiles(t, data)
			if len(names) != 1 {
				t.Fatalf("state files %v", names)
			}
			writeFile(t, filepath.Join(data, "shell-snapshots", names[0]), content)
			if got := Changed(context.Background(), event(root, "post_shell", "s1", "t1"), env(data), suffixes); got != nil {
				t.Errorf("%q: changed %v", content, got)
			}
			if n := len(stateFiles(t, data)); n != 0 {
				t.Errorf("%q: %d state files left", content, n)
			}
			if r := lastReason(t, logPath); r != "unreadable shell snapshot" {
				t.Errorf("%q: reason %q", content, r)
			}
		})
	}
}

func TestWithoutSuffixesSkipped(t *testing.T) {
	root, data, logPath := newProject(t)
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), nil)
	if n := len(stateFiles(t, data)); n != 0 {
		t.Errorf("%d state files", n)
	}
	if r := lastReason(t, logPath); r != "shell check without suffixes" {
		t.Errorf("reason %q", r)
	}
}

func TestSuffixesComeFromTheHookEntry(t *testing.T) {
	root, data, _ := newProject(t)
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), []string{".md"})
	writeFile(t, filepath.Join(root, "README.md"), "changed\n")
	writeFile(t, filepath.Join(root, "lib/clean.ex"), "changed\n")
	got := Changed(context.Background(), event(root, "post_shell", "s1", "t1"), env(data), []string{".md"})
	if !slices.Equal(rel(root, got), []string{"README.md"}) {
		t.Errorf("changed %v", got)
	}
}

func TestSymlinkAndOutsideRootIgnored(t *testing.T) {
	root, data, _ := newProject(t)
	outside := filepath.Join(filepath.Dir(root), "outside.ex")
	writeFile(t, outside, "outside\n")
	Snapshot(context.Background(), event(root, "pre_shell", "s1", "t1"), env(data), suffixes)
	if err := os.Symlink(outside, filepath.Join(root, "lib/link.ex")); err != nil {
		t.Skip("no symlinks:", err)
	}
	if err := os.Symlink(filepath.Join(root, "lib/clean.ex"), filepath.Join(root, "lib/inner_link.ex")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, outside, "outside, changed\n")
	if got := Changed(context.Background(), event(root, "post_shell", "s1", "t1"), env(data), suffixes); len(got) != 0 {
		t.Errorf("changed %v", got)
	}
}

func TestSameFingerprint(t *testing.T) {
	fp := [4]string{"1", "2", "3", "4"}
	nums := func(s ...string) []any {
		out := make([]any, len(s))
		for i, v := range s {
			out[i] = json.Number(v)
		}
		return out
	}
	cases := []struct {
		name string
		prev any
		want bool
	}{
		{"equal", nums("1", "2", "3", "4"), true},
		{"missing entry", nil, false},
		{"first differs", nums("9", "2", "3", "4"), false},
		{"last differs", nums("1", "2", "3", "9"), false},
		{"too short", nums("1", "2", "3"), false},
		{"too long", nums("1", "2", "3", "4", "5"), false},
		{"empty list", []any{}, false},
		{"strings, not numbers", []any{"1", "2", "3", "4"}, false},
		{"floats, not numbers", []any{1.0, 2.0, 3.0, 4.0}, false},
		{"one null", []any{json.Number("1"), nil, json.Number("3"), json.Number("4")}, false},
		{"a string", "1234", false},
		{"an object", map[string]any{"0": json.Number("1")}, false},
		{"a number", json.Number("1"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sameFingerprint(tc.prev, fp); got != tc.want {
				t.Errorf("sameFingerprint(%#v, %v) = %v, want %v", tc.prev, fp, got, tc.want)
			}
		})
	}
}

// A file whose text the call left alone is not changed by it, though Git calls it changed now.
func TestMovedHeadChangesNoFile(t *testing.T) {
	root, data, _ := newProject(t)
	writeFile(t, filepath.Join(root, "lib/one.ex"), "one\n")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-qm", "one")
	time.Sleep(20 * time.Millisecond) // past the coarse clock of the file system
	Snapshot(t.Context(), event(root, model.PreShell, "s", "t"), env(data), []string{".ex"})
	time.Sleep(20 * time.Millisecond)
	gitIn(t, root, "reset", "-q", "--soft", "HEAD~1")
	writeFile(t, filepath.Join(root, "lib/two.ex"), "two\n")
	got := rel(root, Changed(t.Context(), event(root, model.PostShell, "s", "t"), env(data), []string{".ex"}))
	want := []string{"lib/two.ex"}
	if runtime.GOOS == "windows" { // no time of a file's last change there: too many rather than too few
		want = []string{"lib/dirty.ex", "lib/one.ex", "lib/two.ex"}
	}
	if !slices.Equal(got, want) {
		t.Errorf("Changed = %q, want %q", got, want)
	}
}

// A file that the call brings into the project counts, also when its text is older than the call.
func TestOlderFilesThatAppearAreChanged(t *testing.T) {
	for _, tt := range []struct {
		name string
		call func(root string) error
	}{
		{"a folder moved out of an ignored one", func(root string) error {
			return os.Rename(filepath.Join(root, "tmp/gen"), filepath.Join(root, "lib/gen"))
		}},
		{"a folder no longer ignored", func(root string) error {
			return os.WriteFile(filepath.Join(root, ".gitignore"), nil, 0o644)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, data, _ := newProject(t)
			writeFile(t, filepath.Join(root, ".gitignore"), "tmp/\n")
			writeFile(t, filepath.Join(root, "tmp/gen/a.ex"), "a\n")
			time.Sleep(20 * time.Millisecond) // past the coarse clock of the file system
			Snapshot(t.Context(), event(root, model.PreShell, "s", "t"), env(data), []string{".ex"})
			if err := tt.call(root); err != nil {
				t.Fatal(err)
			}
			got := Changed(t.Context(), event(root, model.PostShell, "s", "t"), env(data), []string{".ex"})
			if len(got) != 1 || filepath.Base(got[0]) != "a.ex" {
				t.Errorf("Changed = %q, want the one a.ex", got)
			}
		})
	}
}
