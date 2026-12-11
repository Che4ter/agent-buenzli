package adapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// FuzzToEvent: the payload path of Run (decodePayload, then toEvent for every event of both
// harnesses) never panics on any bytes: a payload is skipped for one of the decode problems, or
// every harness event maps it to its own event or skips it as not this event's. git is kept off
// PATH, so the root lookup fails at once and the fuzzer runs the decode, not git.
func FuzzToEvent(f *testing.F) {
	f.Setenv("PATH", f.TempDir())
	f.Setenv("HOME", f.TempDir())
	f.Setenv("BUENZLI_PROJECT_ROOT", "")
	for _, b := range characterizationBases() {
		raw, err := json.Marshal(basePayload(b.tool))
		if err != nil {
			f.Fatalf("Marshal(basePayload(%q)): %v", b.tool, err)
		}
		f.Add(raw)
	}
	fixtures, err := filepath.Glob(filepath.Join("..", "..", "..", "harnesses", "test", "fixtures", "*", "*.json"))
	if err != nil || len(fixtures) == 0 {
		f.Fatalf("payload fixtures: %v, %v", fixtures, err)
	}
	for _, path := range fixtures {
		raw, err := os.ReadFile(path)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(raw)
	}
	for _, s := range []string{``, `{`, `{} {}`, `[]`, `null`, `"s"`, `{"tool_input":"x","cwd":5}`, `{"tool_input":{"edits":{}}}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		payload, problem := decodePayload(raw)
		switch problem {
		case notJSON, trailingData, notObject:
			if payload != nil {
				t.Errorf("decodePayload(%q) = %v with problem %d, want no object", raw, payload, problem)
			}
			return
		case payloadOK:
			if payload == nil {
				t.Fatalf("decodePayload(%q) = nil object without a problem", raw)
			}
		default:
			t.Fatalf("decodePayload(%q) problem %d, want a known one", raw, problem)
		}
		for _, harness := range model.Harnesses() {
			for _, kind := range model.Events() {
				if _, ok := model.HarnessEventOf(kind, harness); !ok {
					continue
				}
				ev, ok := toEvent(t.Context(), harness, kind, payload)
				if ok && (ev.Kind != kind || ev.Harness != harness || ev.Record == nil) {
					t.Errorf("toEvent(%s, %s, %q) = %+v, want an event of that kind and harness with a record", harness, kind, raw, ev)
				}
			}
		}
	})
}
