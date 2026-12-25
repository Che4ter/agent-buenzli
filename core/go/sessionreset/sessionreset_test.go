package sessionreset

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/core/go/sentstate"
)

var finding = reported.Key{File: "a.go", Line: 1, Message: "x"}

// kept is which state of session s1 is still there.
type kept struct{ Reported, Sent bool }

func fill(t *testing.T, data, root string) {
	t.Helper()
	reported.Open(data, "s1", "").Record(t.Context(), []reported.Key{finding})
	sentstate.Open(data, sentstate.PathRules, "test", root, "s1").Add(t.Context(), map[string]string{"a.md": "1"})
	if got, want := state(t, data, root), (kept{true, true}); got != want {
		t.Fatalf("state after the setup = %+v, want %+v", got, want)
	}
}

func state(t *testing.T, data, root string) kept {
	t.Helper()
	return kept{
		Reported: len(reported.Open(data, "s1", "").Unseen(t.Context(), []reported.Key{finding})) == 0,
		Sent:     len(sentstate.Open(data, sentstate.PathRules, "test", root, "s1").Sent()) != 0,
	}
}

func TestHandle(t *testing.T) {
	for _, c := range []struct {
		name, source string
		explain      *explain.Report
		want         kept
	}{
		{"clear", "clear", nil, kept{false, false}},
		{"compact", "compact", nil, kept{false, false}},
		{"startup", "startup", nil, kept{true, true}},
		{"resume", "resume", nil, kept{true, true}},
		{"explain of clear", "clear", explain.New(), kept{true, true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			data, root := t.TempDir(), t.TempDir()
			fill(t, data, root)
			d, err := Handle(t.Context(), model.Event{SessionID: "s1", Source: c.source}, model.HookEnv{DataDir: data, Explain: c.explain})
			if err != nil {
				t.Fatalf("Handle(%s) = %v", c.source, err)
			}
			if diff := cmp.Diff(model.Decision{}, d); diff != "" {
				t.Errorf("Handle(%s) decision mismatch (-want +got):\n%s", c.source, diff)
			}
			if got := state(t, data, root); got != c.want {
				t.Errorf("state after Handle(%s) = %+v, want %+v", c.source, got, c.want)
			}
		})
	}
}

// logged is what a hook log line says about a failed reset.
type logged struct {
	Hook    string `json:"hook"`
	Outcome string `json:"outcome"`
}

func readLog(t *testing.T, path string) []logged {
	t.Helper()
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // nothing was logged
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []logged
	for line := range strings.Lines(string(raw)) {
		var l logged
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		out = append(out, l)
	}
	return out
}

// TestHandleOneFailureKeepsTheOther: a state that cannot be cleared is logged under its name and does
// not stop the other.
func TestHandleOneFailureKeepsTheOther(t *testing.T) {
	handle := func(t *testing.T, data, failed string) {
		t.Helper()
		log := filepath.Join(t.TempDir(), "hook.log")
		t.Setenv("BUENZLI_CREDO_LOG", log)
		if _, err := Handle(t.Context(), model.Event{SessionID: "s1", Source: "clear"}, model.HookEnv{DataDir: data}); err != nil {
			t.Errorf("Handle(clear) = %v, want nil (fail open)", err)
		}
		if diff := cmp.Diff([]logged{{failed, "reset_failed"}}, readLog(t, log)); diff != "" {
			t.Errorf("log of Handle(clear) mismatch (-want +got):\n%s", diff)
		}
	}
	t.Run("reported fails", func(t *testing.T) {
		data, root := t.TempDir(), t.TempDir()
		fill(t, data, root)
		// a folder with content where the state file was: os.Remove fails on every OS
		files, err := filepath.Glob(filepath.Join(data, "reported", "*.json"))
		if err != nil || len(files) != 1 {
			t.Fatalf("reported files = %v, %v, want one", files, err)
		}
		if err := os.Remove(files[0]); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(files[0], "x"), 0o700); err != nil {
			t.Fatal(err)
		}
		handle(t, data, "reported")
		if state(t, data, root).Sent {
			t.Error("the sent state is still there after a failed reset of the reported findings")
		}
	})
	t.Run("sent state fails", func(t *testing.T) {
		data, root := t.TempDir(), t.TempDir()
		fill(t, data, root)
		dir := filepath.Join(data, string(sentstate.PathRules))
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		handle(t, data, "sentstate")
		if state(t, data, root).Reported {
			t.Error("the reported findings are still there after a failed reset of the sent state")
		}
	})
}
