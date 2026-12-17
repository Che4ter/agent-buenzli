package hooklog

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
)

func readLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("not a JSON line: %q", line)
		}
		out = append(out, m)
	}
	return out
}

func TestEventAppendsOneLineWithHook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", path)
	Event(context.Background(), map[string]any{"outcome": "skipped"}, "buenzli_hooks")
	Event(context.Background(), map[string]any{"outcome": "error", "hook": "own"}, "buenzli_hooks")
	lines := readLines(t, path)
	if len(lines) != 2 || lines[0]["hook"] != "buenzli_hooks" || lines[0]["outcome"] != "skipped" || lines[1]["hook"] != "own" {
		t.Errorf("lines %v", lines)
	}
}

func TestEventWithoutLogVariableWritesNothing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BUENZLI_CREDO_LOG", "")
	t.Chdir(dir)
	Event(context.Background(), map[string]any{"outcome": "skipped"}, "x")
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("wrote %v", entries)
	}
}

func TestEventNeverFailsOnAnUnwritablePathOrValue(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-dir")
	t.Setenv("BUENZLI_CREDO_LOG", filepath.Join(missing, "hook.log"))
	Event(context.Background(), map[string]any{"outcome": "skipped"}, "x")
	if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the missing folder was created: %v", err)
	}
	ok := filepath.Join(t.TempDir(), "ok.log")
	t.Setenv("BUENZLI_CREDO_LOG", ok)
	Event(context.Background(), map[string]any{"outcome": "first"}, "x")
	Event(context.Background(), map[string]any{"bad": make(chan int)}, "x") // not encodable: dropped, no panic
	if lines := readLines(t, ok); len(lines) != 1 || lines[0]["outcome"] != "first" {
		t.Errorf("a record that cannot be encoded wrote a line: %v", lines)
	}
}

// TestLogFileIsPrivate: the hook log names project paths, so it is created 0600 like the
// instruction log.
func TestLogFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	path := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", path)
	Event(context.Background(), map[string]any{"outcome": "skipped"}, "x")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v", info.Mode().Perm(), err)
	}
}

func TestEventCarriesTheBinaryVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", path)
	Event(context.Background(), map[string]any{"outcome": "skipped"}, "x")
	// the binary's version wins over a record key of the same name
	Event(context.Background(), map[string]any{"outcome": "skipped", "version": "from-record"}, "x")
	for i, line := range readLines(t, path) {
		if line["version"] != version.String() {
			t.Errorf("line %d version = %v", i, line["version"])
		}
	}
}

// A muted Logger writes nothing, and only the context that carries it is muted: a sibling context
// (another run in the same process) still logs. There is no process-wide switch.
func TestMutedLoggerWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", path)
	muted := NewContext(context.Background(), Logger{Muted: true})
	if !FromContext(muted).Muted || FromContext(context.Background()).Muted {
		t.Fatal("FromContext does not answer the context's own logger")
	}
	Event(muted, map[string]any{"outcome": "muted"}, "x")
	Logger{Muted: true}.Event(map[string]any{"outcome": "muted"}, "x")
	Event(context.Background(), map[string]any{"outcome": "logged"}, "x")
	if lines := readLines(t, path); len(lines) != 1 || lines[0]["outcome"] != "logged" {
		t.Errorf("lines %v", lines)
	}
}

func TestEventToWritesTheNamedLogOnly(t *testing.T) {
	dir := t.TempDir()
	goLog, credoLog := filepath.Join(dir, "go.log"), filepath.Join(dir, "credo.log")
	t.Setenv("BUENZLI_GO_LOG", goLog)
	t.Setenv("BUENZLI_CREDO_LOG", credoLog)
	EventTo(t.Context(), "BUENZLI_GO_LOG", map[string]any{"outcome": "checked"}, "go")
	EventTo(hooklogMuted(t), "BUENZLI_GO_LOG", map[string]any{"outcome": "muted"}, "go")
	lines := readLines(t, goLog)
	if len(lines) != 1 || lines[0]["hook"] != "go" || lines[0]["outcome"] != "checked" {
		t.Errorf("EventTo(BUENZLI_GO_LOG) wrote %v, want one checked line", lines)
	}
	if _, err := os.Stat(credoLog); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("EventTo(BUENZLI_GO_LOG) touched BUENZLI_CREDO_LOG: %v", err)
	}
}

func hooklogMuted(t *testing.T) context.Context {
	t.Helper()
	return NewContext(t.Context(), Logger{Muted: true})
}
