package hooklog

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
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
	Event(map[string]any{"outcome": "skipped"}, "buenzli_hooks")
	Event(map[string]any{"outcome": "error", "hook": "own"}, "buenzli_hooks")
	lines := readLines(t, path)
	if len(lines) != 2 || lines[0]["hook"] != "buenzli_hooks" || lines[0]["outcome"] != "skipped" || lines[1]["hook"] != "own" {
		t.Errorf("lines %v", lines)
	}
}

func TestEventWithoutLogVariableWritesNothing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BUENZLI_CREDO_LOG", "")
	t.Chdir(dir)
	Event(map[string]any{"outcome": "skipped"}, "x")
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("wrote %v", entries)
	}
}

func TestEventNeverFailsOnAnUnwritablePathOrValue(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-dir")
	t.Setenv("BUENZLI_CREDO_LOG", filepath.Join(missing, "hook.log"))
	Event(map[string]any{"outcome": "skipped"}, "x")
	if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the missing folder was created: %v", err) // GO-18: the test asserted nothing
	}
	ok := filepath.Join(t.TempDir(), "ok.log")
	t.Setenv("BUENZLI_CREDO_LOG", ok)
	Event(map[string]any{"outcome": "first"}, "x")
	Event(map[string]any{"bad": make(chan int)}, "x") // not encodable: dropped, no panic
	if lines := readLines(t, ok); len(lines) != 1 || lines[0]["outcome"] != "first" {
		t.Errorf("a record that cannot be encoded wrote a line: %v", lines)
	}
}

// TestLogFileIsPrivate: the hook log names project paths, so it is created 0600 like the
// instruction log (GO-15: it was 0644).
func TestLogFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	path := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", path)
	Event(map[string]any{"outcome": "skipped"}, "x")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v", info.Mode().Perm(), err)
	}
}

func TestEventCarriesTheBinaryVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", path)
	old := Version
	Version = "9.8.7"
	t.Cleanup(func() { Version = old })
	Event(map[string]any{"outcome": "skipped"}, "x")
	// the binary's version wins over a record key of the same name
	Event(map[string]any{"outcome": "skipped", "version": "from-record"}, "x")
	for i, line := range readLines(t, path) {
		if line["version"] != "9.8.7" {
			t.Errorf("line %d version = %v", i, line["version"])
		}
	}
}
