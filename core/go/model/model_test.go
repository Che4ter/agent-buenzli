package model

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
)

type jsonEvent struct {
	Event   string  `json:"event"`
	Matcher *string `json:"matcher"`
}

type jsonTables struct {
	Events         []string                        `json:"events"`
	Harnesses      []string                        `json:"harnesses"`
	SessionSources []string                        `json:"session_sources"`
	ContextEvents  []string                        `json:"context_events"`
	HarnessEvents  map[string]map[string]jsonEvent `json:"harness_events"`
}

func readTables(t *testing.T) jsonTables {
	t.Helper()
	raw, err := os.ReadFile("../../../harnesses/hook-events.json")
	if err != nil {
		t.Fatal(err)
	}
	var j jsonTables
	if err := json.Unmarshal(raw, &j); err != nil {
		t.Fatal(err)
	}
	return j
}

func names[T ~string](values []T) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

func TestTablesMatchJSON(t *testing.T) {
	j := readTables(t)
	for name, pair := range map[string][2][]string{
		"events":          {j.Events, names(Events())},
		"harnesses":       {j.Harnesses, names(Harnesses())},
		"session_sources": {j.SessionSources, SessionSources()},
		"context_events":  {j.ContextEvents, names(ContextEvents())},
	} {
		t.Run(name, func(t *testing.T) {
			if !reflect.DeepEqual(pair[0], pair[1]) {
				t.Errorf("%s: json %v, go %v", name, pair[0], pair[1])
			}
		})
	}
	want := map[string]map[string]HarnessEvent{}
	for kind, hs := range j.HarnessEvents {
		want[kind] = map[string]HarnessEvent{}
		for h, e := range hs {
			m := ""
			if e.Matcher != nil {
				m = *e.Matcher
			}
			want[kind][h] = HarnessEvent{Name: e.Event, Matcher: m}
		}
	}
	got := map[string]map[string]HarnessEvent{}
	for _, kind := range Events() {
		for _, h := range Harnesses() {
			if e, ok := HarnessEventOf(kind, h); ok {
				if got[string(kind)] == nil {
					got[string(kind)] = map[string]HarnessEvent{}
				}
				got[string(kind)][string(h)] = e
			}
		}
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("harness_events: go %v, json %v", got, want)
	}
}

// TestEveryEventAndHarnessHasAConstant: the named constants are exactly the tables of
// hook-events.json, and each parses back to itself.
func TestEveryEventAndHarnessHasAConstant(t *testing.T) {
	j := readTables(t)
	kinds := []EventKind{SessionStart, SubagentStart, InstructionsLoaded, PreShell, PostEdit, PostShell}
	if !reflect.DeepEqual(names(kinds), j.Events) {
		t.Errorf("event constants %v, json %v", kinds, j.Events)
	}
	for _, s := range j.Events {
		if k, ok := ParseEventKind(s); !ok || string(k) != s {
			t.Errorf("ParseEventKind(%q) = %q, %v", s, k, ok)
		}
	}
	hs := []Harness{Claude, Codex}
	if !reflect.DeepEqual(names(hs), j.Harnesses) {
		t.Errorf("harness constants %v, json %v", hs, j.Harnesses)
	}
	for _, s := range j.Harnesses {
		if h, ok := ParseHarness(s); !ok || string(h) != s {
			t.Errorf("ParseHarness(%q) = %q, %v", s, h, ok)
		}
	}
}

func TestParseRejectsUnknownNames(t *testing.T) {
	for _, s := range []string{"", "nope", "Post_edit", "post_edit ", "SessionStart", "claude"} {
		t.Run(fmt.Sprintf("%q", s), func(t *testing.T) {
			if k, ok := ParseEventKind(s); ok || k != "" {
				t.Errorf("ParseEventKind(%q) = %q, %v", s, k, ok)
			}
		})
	}
	for _, s := range []string{"", "vim", "Claude", "codex ", "post_edit"} {
		t.Run(fmt.Sprintf("%q", s), func(t *testing.T) {
			if h, ok := ParseHarness(s); ok || h != "" {
				t.Errorf("ParseHarness(%q) = %q, %v", s, h, ok)
			}
		})
	}
	if _, ok := HarnessEventOf(InstructionsLoaded, Codex); ok {
		t.Error("codex has no instructions_loaded")
	}
	if _, ok := HarnessEventOf("nope", Claude); ok {
		t.Error("an unknown kind has no harness event")
	}
}

// TestTablesAreCopies: a caller cannot change the tables through a returned slice.
func TestTablesAreCopies(t *testing.T) {
	Events()[0] = "x"
	Harnesses()[0] = "x"
	SessionSources()[0] = "x"
	ContextEvents()[0] = "x"
	if Events()[0] != SessionStart || Harnesses()[0] != Claude || SessionSources()[0] != "startup" || ContextEvents()[0] != SessionStart {
		t.Error("a returned table is shared")
	}
}

func TestBudgetUnits(t *testing.T) {
	if UTF16 != "utf16" || Bytes != "bytes" {
		t.Errorf("units %q %q", UTF16, Bytes)
	}
	if got := (Budget{Unit: UTF16}).Len("a\U0001F600"); got != 3 {
		t.Errorf("utf16 len %d", got)
	}
	if got := (Budget{Unit: Bytes}).Len("a\U0001F600"); got != 5 {
		t.Errorf("bytes len %d", got)
	}
}

func TestMergeKeepsOrder(t *testing.T) {
	got := Merge([]Decision{
		{Context: []string{"a"}, Block: []string{"x"}},
		{Context: []string{"b", "c"}, Block: []string{"y"}},
	})
	want := Decision{Context: []string{"a", "b", "c"}, Block: []string{"x", "y"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
