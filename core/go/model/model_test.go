package model

import (
	"encoding/json"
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

func TestTablesMatchJSON(t *testing.T) {
	raw, err := os.ReadFile("../../../harnesses/hook-events.json")
	if err != nil {
		t.Fatal(err)
	}
	var j jsonTables
	if err := json.Unmarshal(raw, &j); err != nil {
		t.Fatal(err)
	}
	for name, pair := range map[string][2][]string{
		"events":          {j.Events, Events},
		"harnesses":       {j.Harnesses, Harnesses},
		"session_sources": {j.SessionSources, SessionSources},
		"context_events":  {j.ContextEvents, ContextEvents},
	} {
		if !reflect.DeepEqual(pair[0], pair[1]) {
			t.Errorf("%s: json %v, go %v", name, pair[0], pair[1])
		}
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
	if !reflect.DeepEqual(want, HarnessEvents) {
		t.Errorf("harness_events: json %v, go %v", want, HarnessEvents)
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
