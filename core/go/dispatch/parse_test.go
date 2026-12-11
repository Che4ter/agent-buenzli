package dispatch

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
	"github.com/google/go-cmp/cmp"
)

// decodeJSON decodes text as Read does (json.Number for numbers).
func decodeJSON(t *testing.T, text string) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader([]byte(text)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// The refusal reason of every malformed entry, byte for byte, and the precedence of two faults in
// one entry (parseEntry reads the JSON object key by key into the
// typed Entry, so the reasons the hook log records and their order hold).
func TestParseEntryReasons(t *testing.T) {
	declared := []stacks.Def{{Name: "elixir"}}
	cases := []struct{ name, entry, want string }{
		{"not an object", `[]`, "entry is not an object"},
		{"no name", `{"call": "t.ok", "events": ["post_edit"]}`, "entry without name or call"},
		{"empty name", `{"name": "", "call": "t.ok", "events": ["post_edit"]}`, "entry without name or call"},
		{"call not a string", `{"name": "a", "call": 1, "events": ["post_edit"]}`, "entry without name or call"},
		{"call shape", `{"name": "a", "call": "T.ok", "events": ["post_edit"]}`, "call is not a handler name like core.digest"},
		{"stack not a string", `{"name": "a", "call": "t.ok", "stack": 1, "events": ["post_edit"]}`, "stack is not core or a declared stack"},
		{"stack undeclared", `{"name": "a", "call": "t.ok", "stack": "go", "events": ["post_edit"]}`, "stack is not core or a declared stack"},
		{"events absent", `{"name": "a", "call": "t.ok"}`, "not a list of names"},
		{"events empty", `{"name": "a", "call": "t.ok", "events": []}`, "not a list of names"},
		{"events unknown", `{"name": "a", "call": "t.ok", "events": ["post_edit", "nope"]}`, "unknown name in post_edit, nope"},
		{"harnesses unknown", `{"name": "a", "call": "t.ok", "events": ["post_edit"], "harnesses": ["vim"]}`, "unknown name in vim"},
		{"sources unknown", `{"name": "a", "call": "t.ok", "events": ["session_start"], "sources": ["boot"]}`, "unknown name in boot"},
		{"guidance not a boolean", `{"name": "a", "call": "t.ok", "events": ["post_edit"], "guidance": 1}`, "guidance is not a boolean"},
		{"shell not a boolean", `{"name": "a", "call": "t.ok", "events": ["post_edit"], "shell": null}`, "shell is not a boolean or options not an object"},
		{"options not an object", `{"name": "a", "call": "t.ok", "events": ["post_edit"], "options": []}`, "shell is not a boolean or options not an object"},
		{"suffixes not a list", `{"name": "a", "call": "t.ok", "events": ["post_edit"], "suffixes": "ex"}`, "not a list of names"},
		{"suffix without dot", `{"name": "a", "call": "t.ok", "events": ["post_edit"], "suffixes": [".ex", "ex"]}`, "a suffix does not start with '.'"},
		{"suffix only a dot", `{"name": "a", "call": "t.ok", "events": ["post_edit"], "suffixes": ["."]}`, "a suffix does not start with '.'"},
		{"unknown handler", `{"name": "a", "call": "t.nothing", "events": ["post_edit"]}`, "unknown handler"},
		// two faults: the first check wins
		{"name before call shape", `{"call": "T.ok", "events": []}`, "entry without name or call"},
		{"call shape before stack", `{"name": "a", "call": "T.ok", "stack": "go"}`, "call is not a handler name like core.digest"},
		{"stack before events", `{"name": "a", "call": "t.ok", "stack": "go", "events": []}`, "stack is not core or a declared stack"},
		{"events before harnesses", `{"name": "a", "call": "t.ok", "events": [], "harnesses": ["vim"]}`, "not a list of names"},
		{"harnesses before sources", `{"name": "a", "call": "t.ok", "events": ["post_edit"], "harnesses": ["vim"], "sources": ["boot"]}`, "unknown name in vim"},
		{"sources before guidance", `{"name": "a", "call": "t.ok", "events": ["post_edit"], "sources": ["boot"], "guidance": 1}`, "unknown name in boot"},
		{"guidance before shell", `{"name": "a", "call": "t.ok", "events": ["post_edit"], "guidance": 1, "shell": 1}`, "guidance is not a boolean"},
		{"shell before suffixes", `{"name": "a", "call": "t.ok", "events": ["post_edit"], "shell": 1, "suffixes": ["ex"]}`, "shell is not a boolean or options not an object"},
		{"suffixes before handler", `{"name": "a", "call": "t.nothing", "events": ["post_edit"], "suffixes": ["ex"]}`, "a suffix does not start with '.'"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := parseEntry(decodeJSON(t, c.entry), baseHandlers(), model.Harnesses(), declared)
			if err == nil || err.Error() != c.want {
				t.Errorf("parseEntry(%s) error = %v, want %s", c.entry, err, c.want)
			}
		})
	}
}

// TestParseEntryLeniency pins what parseEntry accepts: an empty suffix list, a null suffix list,
// absent optional keys and their defaults.
func TestParseEntryLeniency(t *testing.T) {
	for _, text := range []string{
		`{"name": "a", "call": "t.ok", "events": ["post_edit"], "suffixes": []}`,
		`{"name": "a", "call": "t.ok", "events": ["post_edit"], "suffixes": null}`,
		`{"name": "a", "call": "t.ok", "events": ["post_edit"], "extra": 1}`,
	} {
		t.Run(text, func(t *testing.T) {
			e, err := parseEntry(decodeJSON(t, text), baseHandlers(), model.Harnesses(), nil)
			if err != nil {
				t.Fatalf("parseEntry(%s) error = %v, want nil", text, err)
			}
			if e.Stack != Core || e.Shell || e.Guidance || e.Suffixes != nil || e.Sources != nil || e.Options.Len() != 0 {
				t.Errorf("parseEntry(%s) = %+v, want the defaults", text, e)
			}
		})
	}
	e, err := parseEntry(decodeJSON(t, `{"name": "a", "call": "t.ok", "events": ["post_edit"], "harnesses": ["codex"], "options": {"n": 1.50}}`), baseHandlers(), []model.Harness{model.Claude}, nil)
	if err != nil || e.Harnesses != nil {
		t.Errorf("parseEntry = %+v, %v, want no harness left", e, err)
	}
	want := model.NewOptions(map[string]any{"n": json.Number("1.50")})
	if diff := cmp.Diff(want, e.Options, cmp.AllowUnexported(model.Options{})); diff != "" {
		t.Errorf("parseEntry options, the option's exact digits (-want +got):\n%s", diff)
	}
}

func TestParseStackReasons(t *testing.T) {
	taken := []stacks.Def{{Name: "elixir"}}
	cases := []struct{ name, stack, want string }{
		{"not an object", `1`, "stack is not an object"},
		{"no name", `{"markers": ["A"]}`, "stack name is empty, core or repeated"},
		{"core", `{"name": "core"}`, "stack name is empty, core or repeated"},
		{"repeated", `{"name": "elixir"}`, "stack name is empty, core or repeated"},
		{"detect shape", `{"name": "go", "detect": "Go"}`, "detect is not a detector name like elixir.mix_root"},
		{"markers", `{"name": "go", "markers": [""]}`, "not a list of names"},
		{"name before detect", `{"name": "", "detect": "Go"}`, "stack name is empty, core or repeated"},
		{"detect before markers", `{"name": "go", "detect": 1, "markers": []}`, "detect is not a detector name like elixir.mix_root"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := parseStack(decodeJSON(t, c.stack), taken)
			if err == nil || err.Error() != c.want {
				t.Errorf("parseStack(%s) error = %v, want %s", c.stack, err, c.want)
			}
		})
	}
}

// TestContextLimitsSkipUnknownKinds: a key no event kind has is not turned into a model.EventKind
// (model.ParseEventKind decides), so the map holds only valid kinds.
func TestContextLimitsSkipUnknownKinds(t *testing.T) {
	dir, _ := setup(t, `{"hooks": [], "context_limits": {"post_edit": 5, "nope": 7, "Post_Edit": 9}}`)
	got := Read(dir).ContextLimits()
	want := map[model.EventKind]int{model.PostEdit: 5}
	if len(got) != len(want) || got[model.PostEdit] != 5 {
		t.Errorf("ContextLimits() = %v, want %v", got, want)
	}
}
