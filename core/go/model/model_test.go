package model

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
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
			if diff := cmp.Diff(pair[0], pair[1]); diff != "" {
				t.Errorf("%s: json table vs Go table mismatch (-want +got):\n%s", name, diff)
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
				got[string(kind)][string(h)] = HarnessEvent{Name: e.Name, Matcher: e.Matcher} // Tool is compared below
				if (e.Tool == nil) != (e.Matcher == "") {
					t.Errorf("HarnessEventOf(%q, %q).Tool = %v for matcher %q: nil exactly when there is no matcher", kind, h, e.Tool, e.Matcher)
				}
			}
		}
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("harness_events: json table vs Go table mismatch (-want +got):\n%s", diff)
	}
}

// TestEveryEventAndHarnessHasAConstant: the named constants are exactly the tables of
// hook-events.json, and each parses back to itself.
func TestEveryEventAndHarnessHasAConstant(t *testing.T) {
	j := readTables(t)
	kinds := []EventKind{SessionStart, SubagentStart, InstructionsLoaded, PreShell, PostEdit, PostShell}
	if diff := cmp.Diff(j.Events, names(kinds)); diff != "" {
		t.Errorf("event constants vs json events mismatch (-want +got):\n%s", diff)
	}
	for _, s := range j.Events {
		if k, ok := ParseEventKind(s); !ok || string(k) != s {
			t.Errorf("ParseEventKind(%q) = %q, %v", s, k, ok)
		}
	}
	hs := []Harness{Claude, Codex}
	if diff := cmp.Diff(j.Harnesses, names(hs)); diff != "" {
		t.Errorf("harness constants vs json harnesses mismatch (-want +got):\n%s", diff)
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
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Merge(decisions) mismatch (-want +got):\n%s", diff)
	}
}

func TestParseHarnessEvent(t *testing.T) {
	tests := []struct {
		h    Harness
		name string
		want EventKind
		ok   bool
	}{
		{Claude, "SessionStart", SessionStart, true},
		{Claude, "InstructionsLoaded", InstructionsLoaded, true},
		{Codex, "SubagentStart", SubagentStart, true},
		{Claude, "PostToolUse", "", false},
		{Claude, "PreToolUse", PreShell, true},
		{Codex, "InstructionsLoaded", "", false},
		{Claude, "session_start", "", false},
		{Claude, "", "", false},
	}
	for _, tt := range tests {
		t.Run(string(tt.h)+"/"+tt.name, func(t *testing.T) {
			if got, ok := ParseHarnessEvent(tt.h, tt.name); got != tt.want || ok != tt.ok {
				t.Errorf("ParseHarnessEvent(%q, %q) = %q, %v, want %q, %v", tt.h, tt.name, got, ok, tt.want, tt.ok)
			}
		})
	}
	if got, want := HarnessEventKinds(Claude, "PostToolUse"), []EventKind{PostEdit, PostShell}; !slices.Equal(got, want) {
		t.Errorf("HarnessEventKinds(claude, PostToolUse) = %v, want %v", got, want)
	}
}

func TestBudgetFit(t *testing.T) {
	tests := []struct {
		name   string
		b      Budget
		pieces []string
		sep    string
		room   int
		want   int
	}{
		{"no cap keeps all", Budget{Unit: Bytes}, []string{"aaaa", "bbbb", "cccc"}, "\n", 0, 3},
		{"room for two of three", Budget{Unit: Bytes, Max: 100}, []string{"aaaa", "bbbb", "cccc"}, "\n", 9, 2},
		{"room smaller than the first", Budget{Unit: Bytes, Max: 100}, []string{"aaaa", "bbbb"}, "\n", 3, 0},
		{"separator counted between pieces", Budget{Unit: Bytes, Max: 100}, []string{"aaaa", "bbbb"}, "\n", 8, 1},
		{"separator not counted before the first", Budget{Unit: Bytes, Max: 100}, []string{"aaaa", "bbbb"}, "\n", 9, 2},
		{"negative room", Budget{Unit: Bytes, Max: 100}, []string{"a"}, "", -5, 0},
		{"utf16 surrogate pair counts 2", Budget{Unit: UTF16, Max: 100}, []string{"\U0001F600", "a"}, "", 2, 1},
		{"utf16 surrogate pair does not fit in 1", Budget{Unit: UTF16, Max: 100}, []string{"\U0001F600"}, "", 1, 0},
		{"bytes count the pair as 4", Budget{Unit: Bytes, Max: 100}, []string{"\U0001F600", "a"}, "", 4, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.b.Fit(tc.pieces, tc.sep, tc.room); got != tc.want {
				t.Errorf("Fit(%q, %q, %d) = %d, want %d", tc.pieces, tc.sep, tc.room, got, tc.want)
			}
		})
	}
}
