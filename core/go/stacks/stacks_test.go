package stacks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// markerDetector finds a file named marker in start itself (a stand-in for a real detector).
func markerDetector(marker string) Detector {
	return func(_ context.Context, start, _ string) (string, error) {
		if _, err := os.Stat(filepath.Join(start, marker)); err == nil {
			return start, nil
		}
		return "", nil
	}
}

func withDetectors(t *testing.T, d map[string]Detector) {
	t.Helper()
	registryMu.Lock()
	old := registry
	registry = d
	registryMu.Unlock()
	t.Cleanup(func() { registryMu.Lock(); registry = old; registryMu.Unlock() })
}

func logLines(t *testing.T) (path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", path)
	return path
}

func TestPresentOrderIsDefOrderNotDetectionOrder(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(a, "A"), nil, 0o644)
	os.WriteFile(filepath.Join(b, "B"), nil, 0o644)
	withDetectors(t, map[string]Detector{"t.a": markerDetector("A"), "t.b": markerDetector("B")})
	defs := []Def{{Name: "first", Detect: "t.a"}, {Name: "second", Detect: "t.b"}}
	if got := present([]string{b, a}, "", defs); !slices.Equal(got, []string{"first", "second"}) {
		t.Errorf("got %v", got)
	}
}

func TestPresentNeedsOneStartToHit(t *testing.T) {
	hit, miss := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(hit, "A"), nil, 0o644)
	withDetectors(t, map[string]Detector{"t.a": markerDetector("A")})
	defs := []Def{{Name: "a", Detect: "t.a"}}
	if got := present([]string{miss, hit}, "", defs); !slices.Equal(got, []string{"a"}) {
		t.Errorf("a later start hits: got %v", got)
	}
	if got := present([]string{miss}, "", defs); len(got) != 0 {
		t.Errorf("no hit: got %v", got)
	}
	if got := present(nil, "", defs); len(got) != 0 {
		t.Errorf("no starts: got %v", got)
	}
}

func TestPresentSkipsEmptyAndRepeatedStartsAndPassesTop(t *testing.T) {
	var seen []string
	withDetectors(t, map[string]Detector{"t.a": func(_ context.Context, start, top string) (string, error) {
		seen = append(seen, start+"|"+top)
		return "", nil
	}})
	present([]string{"", "/x", "/x", "/y"}, "/top", []Def{{Name: "a", Detect: "t.a"}})
	if !slices.Equal(seen, []string{"/x|/top", "/y|/top"}) {
		t.Errorf("seen %v", seen)
	}
}

func TestStackWithoutDetectorIsAlwaysOn(t *testing.T) {
	withDetectors(t, map[string]Detector{})
	if got := present(nil, "", []Def{{Name: "always"}}); !slices.Equal(got, []string{"always"}) {
		t.Errorf("got %v", got)
	}
}

// rule INPUT-01: a detector error counts as absent and is logged once per stack, not per start.
func TestDetectorErrorIsAbsentAndLoggedOnce(t *testing.T) {
	log := logLines(t)
	withDetectors(t, map[string]Detector{"t.bad": func(context.Context, string, string) (string, error) {
		return "", errors.New("boom")
	}})
	if got := present([]string{"/x", "/y", "/z"}, "", []Def{{Name: "bad", Detect: "t.bad"}}); len(got) != 0 {
		t.Errorf("got %v", got)
	}
	data, _ := os.ReadFile(log)
	if n := strings.Count(string(data), "\n"); n != 1 || !strings.Contains(string(data), `"stack":"bad"`) ||
		!strings.Contains(string(data), `"reason":"stack detection"`) {
		t.Errorf("log: %q", data)
	}
}

func TestErrorOnOneStartDoesNotHideAHitOnAnother(t *testing.T) {
	log := logLines(t)
	hit := t.TempDir()
	withDetectors(t, map[string]Detector{"t.a": func(_ context.Context, start, _ string) (string, error) {
		if start == "/bad" {
			return "", errors.New("boom")
		}
		return start, nil
	}})
	if got := present([]string{"/bad", hit}, "", []Def{{Name: "a", Detect: "t.a"}}); !slices.Equal(got, []string{"a"}) {
		t.Errorf("got %v", got)
	}
	if data, _ := os.ReadFile(log); len(data) != 0 {
		t.Errorf("a stack that is present logs nothing: %q", data)
	}
}

func TestUnknownDetectorIsAbsentAndLogged(t *testing.T) {
	log := logLines(t)
	withDetectors(t, map[string]Detector{})
	if got := present([]string{"/x"}, "", []Def{{Name: "a", Detect: "t.nothing"}}); len(got) != 0 {
		t.Errorf("got %v", got)
	}
	if data, _ := os.ReadFile(log); !strings.Contains(string(data), `"reason":"unknown detector"`) {
		t.Errorf("log: %q", data)
	}
}

func TestDetectorPanicIsAnError(t *testing.T) {
	log := logLines(t)
	withDetectors(t, map[string]Detector{"t.p": func(context.Context, string, string) (string, error) { panic("x") }})
	if got := present([]string{"/x"}, "", []Def{{Name: "p", Detect: "t.p"}}); len(got) != 0 {
		t.Errorf("got %v", got)
	}
	if data, _ := os.ReadFile(log); !strings.Contains(string(data), `"stack":"p"`) || !strings.Contains(string(data), `"error":"panic"`) {
		t.Errorf("log: %q", data)
	}
}

func TestDetectSaysWhyAndPresentAgrees(t *testing.T) {
	a := t.TempDir()
	os.WriteFile(filepath.Join(a, "A"), nil, 0o644)
	withDetectors(t, map[string]Detector{"t.a": markerDetector("A"), "t.b": markerDetector("B")})
	defs := []Def{{Name: "a", Detect: "t.a", Markers: []string{"A", "A2"}}, {Name: "b", Detect: "t.b", Markers: []string{"B"}}, {Name: "always"}}
	got := Detect(context.Background(), []string{"", a, a}, "", defs)
	if len(got) != 3 || !got[0].Present || got[0].Root != a || got[0].Start != a || !slices.Equal(got[0].Markers, []string{"A"}) {
		t.Fatalf("a: %+v", got)
	}
	if got[1].Present || got[1].Err != nil || !got[2].Present || got[2].Detect != "" {
		t.Fatalf("b/always: %+v", got)
	}
	if names := present([]string{a}, "", defs); !slices.Equal(names, []string{"a", "always"}) {
		t.Fatalf("Present %v", names)
	}
}

// present is the names of the present stacks of Detect, in defs order: the reading every caller of
// Detect makes.
func present(starts []string, top string, defs []Def) []string {
	out := []string{}
	for _, f := range Detect(context.Background(), starts, top, defs) {
		if f.Present {
			out = append(out, f.Name)
		}
	}
	return out
}
