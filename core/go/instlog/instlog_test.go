package instlog

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// clean gives a test an empty environment for the log's variables and a fresh home.
func clean(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", home)
	return filepath.Dir(home)
}

func lines(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		out = append(out, rec)
	}
	return out
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestAppendsOneLinePerRecord(t *testing.T) {
	tmp := clean(t)
	log := filepath.Join(tmp, "override.log")
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", log)
	Append(context.Background(), map[string]any{"file": "a", "note": "two\nlines"})
	Append(context.Background(), map[string]any{"file": "b"})
	got := lines(t, log)
	if len(got) != 2 || got[0]["file"] != "a" || got[0]["note"] != "two\nlines" || got[1]["file"] != "b" {
		t.Errorf("lines = %v", got)
	}
	if LogPath() != log {
		t.Errorf("LogPath = %q", LogPath())
	}
	// ensure_ascii=False: non-ASCII and HTML characters are written as they are
	Append(context.Background(), map[string]any{"file": "ü<&>"})
	data, _ := os.ReadFile(log)
	if !bytes.Contains(data, []byte(`"file":"ü<&>"`)) {
		t.Errorf("log = %q", data)
	}
}

func TestHandleLogsTheEventRecord(t *testing.T) {
	tmp := clean(t)
	log := filepath.Join(tmp, "handled.log")
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", log)
	ev := model.Event{Kind: "instructions_loaded", Harness: "claude",
		Record: map[string]any{"file_path": "/tmp/demo_app/CLAUDE.md", "load_reason": "session_start"}}
	d := handled(t)(Handle(context.Background(), ev, model.HookEnv{}))
	if len(d.Context) != 0 || len(d.Block) != 0 {
		t.Errorf("decision = %+v", d)
	}
	got := lines(t, log)
	if len(got) != 1 || got[0]["file_path"] != "/tmp/demo_app/CLAUDE.md" || got[0]["load_reason"] != "session_start" || len(got[0]) != 3 { // + version
		t.Errorf("lines = %v", got)
	}
	// no record: an object with only the version
	_ = handled(t)(Handle(context.Background(), model.Event{}, model.HookEnv{}))
	if got := lines(t, log); len(got) != 2 || len(got[1]) != 1 { // only the version
		t.Errorf("lines = %v", got)
	}
}

func TestCreatesPrivateDirAndFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the mode calls carry no permissions on Windows (documented in the package comment)")
	}
	tmp := clean(t)
	state := filepath.Join(tmp, "state")
	t.Setenv("XDG_STATE_HOME", state)
	Append(context.Background(), map[string]any{"file": "a"})
	log := filepath.Join(state, "agent-buenzli", "instructions.log")
	if got := lines(t, log); len(got) != 1 || got[0]["file"] != "a" {
		t.Errorf("lines = %v", got)
	}
	if m := mode(t, filepath.Join(state, "agent-buenzli")); m != 0o700 {
		t.Errorf("folder mode %o", m)
	}
	if m := mode(t, log); m != 0o600 {
		t.Errorf("file mode %o", m)
	}
	// without XDG_STATE_HOME the default is ~/.local/state
	t.Setenv("XDG_STATE_HOME", "")
	Append(context.Background(), map[string]any{"file": "b"})
	if got := lines(t, filepath.Join(tmp, "home", ".local", "state", "agent-buenzli", "instructions.log")); len(got) != 1 || got[0]["file"] != "b" {
		t.Errorf("lines = %v", got)
	}
}

func TestExistingDirModeKept(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modes are not enforced on Windows")
	}
	tmp := clean(t)
	folder := filepath.Join(tmp, "shared")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", filepath.Join(folder, "instructions.log"))
	Append(context.Background(), map[string]any{"file": "a"})
	if m := mode(t, folder); m != 0o755 {
		t.Errorf("folder mode %o", m)
	}
	if m := mode(t, filepath.Join(folder, "instructions.log")); m != 0o600 {
		t.Errorf("file mode %o", m)
	}
}

func TestRotatesOnceAbove5mb(t *testing.T) {
	tmp := clean(t)
	if RotateBytes != 5*1024*1024 {
		t.Fatalf("RotateBytes = %d", RotateBytes)
	}
	log := filepath.Join(tmp, "big", "instructions.log")
	if err := os.Mkdir(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, bytes.Repeat([]byte("x"), 5200*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", log)
	Append(context.Background(), map[string]any{"file": "d"})
	if st, err := os.Stat(log + ".1"); err != nil || st.Size() != 5200*1024 {
		t.Errorf("rotated file: %v %v", st, err)
	}
	if got := lines(t, log); len(got) != 1 || got[0]["file"] != "d" {
		t.Errorf("lines = %v", got)
	}
	Append(context.Background(), map[string]any{"file": "e"})
	if got := lines(t, log); len(got) != 2 || got[1]["file"] != "e" {
		t.Errorf("lines = %v", got)
	}
	// exactly 5 MB is not above the limit
	edge := filepath.Join(tmp, "edge.log")
	if err := os.WriteFile(edge, bytes.Repeat([]byte("y"), 5242880), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", edge)
	Append(context.Background(), map[string]any{"file": "f"})
	if _, err := os.Stat(edge + ".1"); err == nil {
		t.Error("a log of exactly 5 MB was rotated")
	}
}

func TestNeverRaisesOnUnwritablePath(t *testing.T) {
	tmp := clean(t)
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "no-such-root", "x", "state"))
	if runtime.GOOS != "windows" {
		t.Setenv("XDG_STATE_HOME", "/proc/none/x")
	}
	Append(context.Background(), map[string]any{"file": "f"})
	blocker := filepath.Join(tmp, "file")
	if err := os.WriteFile(blocker, []byte("not a folder"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", filepath.Join(blocker, "sub", "instructions.log"))
	Append(context.Background(), map[string]any{"file": "g"})
	Append(context.Background(), map[string]any{"unserialisable": make(chan int)})
	if data, _ := os.ReadFile(blocker); string(data) != "not a folder" {
		t.Errorf("blocker = %q", data)
	}
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	Append(context.Background(), map[string]any{"file": "h"})
	Append(context.Background(), nil)
}

// TestHookLogLineAndNeverFails is the hook log's line shape.
func TestHookLogLineAndNeverFails(t *testing.T) {
	tmp := clean(t)
	t.Setenv("BUENZLI_CREDO_LOG", "")
	hooklog.Event(context.Background(), map[string]any{"outcome": "skipped"}, "buenzli_hooks") // unset: nothing written
	target := filepath.Join(tmp, "hooks.log")
	t.Setenv("BUENZLI_CREDO_LOG", target)
	hooklog.Event(context.Background(), map[string]any{"outcome": "skipped", "reason": "no snapshot"}, "buenzli_hooks")
	hooklog.Event(context.Background(), map[string]any{"hook": "codex", "outcome": "error"}, "buenzli_hooks")
	got := lines(t, target)
	if len(got) != 2 || got[0]["hook"] != "buenzli_hooks" || got[0]["reason"] != "no snapshot" || got[1]["hook"] != "codex" || got[1]["outcome"] != "error" {
		t.Errorf("lines = %v", got)
	}
	t.Setenv("BUENZLI_CREDO_LOG", filepath.Join(tmp, "missing", "dir", "hooks.log"))
	hooklog.Event(context.Background(), map[string]any{"outcome": "skipped"}, "buenzli_hooks")
}

func TestAppendCarriesTheBinaryVersion(t *testing.T) {
	tmp := clean(t)
	log := filepath.Join(tmp, "v.log")
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", log)
	Append(context.Background(), map[string]any{"file": "a"})
	Append(context.Background(), map[string]any{"file": "b", "version": "from-payload"})
	for i, line := range lines(t, log) {
		if line["version"] != version.String() {
			t.Errorf("line %d version = %v", i, line["version"])
		}
	}
}

// handled is the decision of a handler call; a handler error fails the test.
func handled(t *testing.T) func(model.Decision, error) model.Decision {
	t.Helper()
	return func(d model.Decision, err error) model.Decision {
		t.Helper()
		if err != nil {
			t.Fatalf("handler error: %v", err)
		}
		return d
	}
}

// A relative HOME stands for "no home known": nothing may be written below the working folder.
func TestNoHome(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "rel")
	Append(context.Background(), map[string]any{"file": "a"})
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("working folder = %v, %v, want empty", entries, err)
	}
	if got := LogPath(); got != "" {
		t.Errorf("LogPath = %q, want none", got)
	}
}
