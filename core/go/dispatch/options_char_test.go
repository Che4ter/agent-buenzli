package dispatch

import (
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/google/go-cmp/cmp"
)

// optionValues are the JSON values every option is tried with; "" leaves the option out.
var optionValues = []string{`-1`, `0`, `true`, `false`, `"100"`, `"x"`, `1.5`, `null`, `[]`, `{}`, ``}

// entryText is a core entry for post_edit with options {"name": value} (value "" leaves it out).
func entryText(name, value string) string {
	options := `{}`
	if value != "" {
		options = `{"` + name + `": ` + value + `}`
	}
	return `{"name": "a", "call": "t.ok", "events": ["post_edit"], "options": ` + options + `}`
}

// TestOptionCoercionEntryOptions pins the entry's "options" value: an object or absent is taken,
// any other JSON value refuses the entry.
func TestOptionCoercionEntryOptions(t *testing.T) {
	for _, v := range optionValues {
		text := `{"name": "a", "call": "t.ok", "events": ["post_edit"]}`
		if v != "" {
			text = `{"name": "a", "call": "t.ok", "events": ["post_edit"], "options": ` + v + `}`
		}
		want := "shell is not a boolean or options not an object"
		if v == `{}` || v == "" {
			want = "taken"
		}
		got := "taken"
		if _, err := parseEntry(decodeJSON(t, text), baseHandlers(), model.Harnesses(), nil); err != nil {
			got = err.Error()
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("parseEntry(options=%s) (-want +got):\n%s", v, diff)
		}
	}
}

// TestOptionCoercionDetectionKeys pins options.bundle_stacks and options.setup_items as dispatch
// reads them: their presence alone (any JSON value, null too) makes a core entry ask for the stack
// detection.
func TestOptionCoercionDetectionKeys(t *testing.T) {
	ev := model.Event{Kind: model.PostEdit, Harness: model.Claude, Cwd: t.TempDir()}
	ev.Start = ev.Cwd
	for _, name := range []string{"bundle_stacks", "setup_items"} {
		for _, v := range optionValues {
			e, err := parseEntry(decodeJSON(t, entryText(name, v)), baseHandlers(), model.Harnesses(), nil)
			if err != nil {
				t.Fatalf("parseEntry(%s=%s) = %v", name, v, err)
			}
			got := detect(t.Context(), nil, ev, Doc{Entries: []Entry{e}, Declared: true}).ran
			if diff := cmp.Diff(v != "", got); diff != "" {
				t.Errorf("detect(%s=%s) ran (-want +got):\n%s", name, v, diff)
			}
		}
	}
}
