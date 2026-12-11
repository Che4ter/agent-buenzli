package setup

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// rawOptions decodes the options object {rest, "name": value} as dispatch.json is decoded
// (json.Number for numbers); value "" leaves the option out.
func rawOptions(t *testing.T, name, value, rest string) map[string]any {
	t.Helper()
	parts := []string{}
	if rest != "" {
		parts = append(parts, rest)
	}
	if value != "" {
		parts = append(parts, `"`+name+`": `+value)
	}
	text := "{" + strings.Join(parts, ", ") + "}"
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("rawOptions(%s) = %v", text, err)
	}
	return m
}

// optionValues are the JSON values every option is tried with; "" leaves the option out.
var optionValues = []string{`-1`, `0`, `true`, `false`, `"100"`, `"x"`, `1.5`, `null`, `[]`, `{}`, ``}

// itemView is what the setup check takes from one element of options.setup_items; OptionV is
// what a detector reading the item's options.v as a string sees.
type itemView struct {
	ID, Stack, Detect, Scope, Message, Fix string
	Optional                               bool
	Requires                               []string
	OptionV                                string
}

// TestOptionCoercionSetupItemsList pins options.setup_items: a list is read element by element;
// any other value is no items.
func TestOptionCoercionSetupItemsList(t *testing.T) {
	one := `[{"id": "core.a", "stack": "core", "detect": "core.a", "scope": "project", "message": "m"}]`
	for _, v := range append(optionValues, one, `[1, "x", null]`) {
		want := 0
		if v == one {
			want = 1
		}
		if diff := cmp.Diff(want, len(parsedItems(rawOptions(t, "setup_items", v, "")))); diff != "" {
			t.Errorf("parseItems(setup_items=%s) count (-want +got):\n%s", v, diff)
		}
	}
}

// TestOptionCoercionSetupItemFields pins each field of a setup item for each JSON value: id, stack,
// detect, scope and message must be strings (id an item id, scope project or machine) or the item
// is skipped; fix is a string or ""; optional is true only for true; requires keeps the string
// items of a list; options is an object or none.
func TestOptionCoercionSetupItemFields(t *testing.T) {
	base := map[string]string{"id": `"core.a"`, "stack": `"core"`, "detect": `"core.a"`, "scope": `"project"`, "message": `"m"`}
	baseView := itemView{ID: "core.a", Stack: "core", Detect: "core.a", Scope: "project", Message: "m"}
	with := func(f func(v *itemView)) *itemView {
		v := baseView
		f(&v)
		return &v
	}
	fields := []struct {
		name        string
		othersTaken bool                 // a value not in accept: the base item (true) or skipped (false)
		accept      map[string]*itemView // value -> the item taken
	}{
		{"id", false, map[string]*itemView{`"core.b"`: with(func(v *itemView) { v.ID = "core.b" })}},
		{"stack", false, map[string]*itemView{`"100"`: with(func(v *itemView) { v.Stack = "100" }), `"x"`: with(func(v *itemView) { v.Stack = "x" }), `""`: with(func(v *itemView) { v.Stack = "" })}},
		{"detect", false, map[string]*itemView{`"100"`: with(func(v *itemView) { v.Detect = "100" }), `"x"`: with(func(v *itemView) { v.Detect = "x" }), `""`: with(func(v *itemView) { v.Detect = "" })}},
		{"scope", false, map[string]*itemView{`"machine"`: with(func(v *itemView) { v.Scope = "machine" })}},
		{"message", false, map[string]*itemView{`"100"`: with(func(v *itemView) { v.Message = "100" }), `"x"`: with(func(v *itemView) { v.Message = "x" }), `""`: with(func(v *itemView) { v.Message = "" })}},
		{"fix", true, map[string]*itemView{`"100"`: with(func(v *itemView) { v.Fix = "100" }), `"x"`: with(func(v *itemView) { v.Fix = "x" })}},
		{"optional", true, map[string]*itemView{`true`: with(func(v *itemView) { v.Optional = true })}},
		{"requires", true, map[string]*itemView{`["a", 1, "b", null]`: with(func(v *itemView) { v.Requires = []string{"a", "b"} })}},
		{"options", true, map[string]*itemView{`{"v": "x"}`: with(func(v *itemView) { v.OptionV = "x" }), `{"v": 1}`: &baseView}},
	}
	for _, f := range fields {
		values := append([]string{}, optionValues...)
		for v := range f.accept {
			values = append(values, v)
		}
		for _, v := range values {
			parts := []string{}
			for _, k := range []string{"id", "stack", "detect", "scope", "message"} {
				if k != f.name {
					parts = append(parts, `"`+k+`": `+base[k])
				}
			}
			if v != "" {
				parts = append(parts, `"`+f.name+`": `+v)
			}
			items := parsedItems(rawOptions(t, "setup_items", "[{"+strings.Join(parts, ", ")+"}]", ""))
			var want []itemView
			if taken, ok := f.accept[v]; ok {
				want = []itemView{*taken}
			} else if f.othersTaken {
				want = []itemView{baseView}
			}
			if diff := cmp.Diff(want, items); diff != "" {
				t.Errorf("parseItems(item %s=%s) (-want +got):\n%s", f.name, v, diff)
			}
		}
	}
}

// TestOptionCoercionItemVars pins an item's options.vars: the string items of a list name the vars
// a placeholder may use; any other value names none.
func TestOptionCoercionItemVars(t *testing.T) {
	t.Setenv("BUENZLI_CREDO_LOG", filepath.Join(t.TempDir(), "hook.log"))
	for _, v := range append(optionValues, `["x"]`, `[1, "x"]`, `["y"]`) {
		want := "{x}"
		if v == `["x"]` || v == `[1, "x"]` {
			want = "VAL"
		}
		if diff := cmp.Diff(want, expandVar(rawOptions(t, "vars", v, ""), "{x}", map[string]string{"x": "VAL"})); diff != "" {
			t.Errorf("expandText(vars=%s, {x}) (-want +got):\n%s", v, diff)
		}
	}
}

// ciOutcome is how detectCICommand answers: "error", "missing" or "silent".
func ciOutcome(t *testing.T, p Probe) string {
	t.Helper()
	res, err := detectCICommand(t.Context(), p)
	switch {
	case err != nil:
		return "error"
	case res.Missing:
		return "missing"
	}
	return "silent"
}

// TestOptionCoercionCICommand pins the options of core.ci_command: pattern a string other than ""
// (else the detector fails); stack a string naming a found stack root (an unknown name is silent,
// a non-string means the Git root); config_gate true only for true; extra_files the non-empty
// string items of a list.
func TestOptionCoercionCICommand(t *testing.T) {
	t.Setenv("BUENZLI_CREDO_LOG", filepath.Join(t.TempDir(), "hook.log"))
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(top, ".github", "workflows", "ci.yml"), "run: other\n")
	put(t, filepath.Join(top, "x"), "run: pat-xyz\n")
	put(t, filepath.Join(top, "100"), "run: pat-xyz\n")
	const pattern = `"pattern": "pat-xyz"`
	cases := []struct {
		name, rest string
		others     string            // the outcome of a value not in want
		want       map[string]string // value -> outcome
	}{
		{"pattern", "", "error", map[string]string{`"100"`: "missing", `"x"`: "missing"}},
		{"stack", pattern, "missing", map[string]string{`"100"`: "silent", `""`: "missing"}},
		{"config_gate", pattern, "missing", map[string]string{`true`: "silent"}},
		{"extra_files", pattern, "missing", map[string]string{`["x"]`: "silent", `[1, "x"]`: "silent", `["", "100"]`: "silent", `[""]`: "missing"}},
	}
	for _, c := range cases {
		values := append([]string{`""`}, optionValues...)
		for v := range c.want {
			values = append(values, v)
		}
		for _, v := range values {
			want, ok := c.want[v]
			if !ok {
				want = c.others
			}
			if diff := cmp.Diff(want, ciOutcome(t, ciProbe(rawOptions(t, c.name, v, c.rest), top))); diff != "" {
				t.Errorf("detectCICommand(%s=%s) (-want +got):\n%s", c.name, v, diff)
			}
		}
	}
}

// TestOptionCoercionUpdateCommand pins options.update_<harness> of core.rules_ref: a string other
// than "" is the text; any other value fails the detector.
func TestOptionCoercionUpdateCommand(t *testing.T) {
	for _, v := range append(optionValues, `""`) {
		want := "error"
		if v == `"100"` || v == `"x"` {
			want = strings.Trim(v, `"`)
		}
		got, err := updateCommand(ciProbe(rawOptions(t, "update_claude", v, `"update_codex": "c"`), t.TempDir()))
		if err != nil {
			got = "error"
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("updateCommand(update_claude=%s) (-want +got):\n%s", v, diff)
		}
	}
}
