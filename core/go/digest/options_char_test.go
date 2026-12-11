package digest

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

// TestOptionCoercionBundleLists pins options.bundle_stacks (with a stacks-declaring dispatch.json)
// and options.bundle_markers (without one): a list counts its string items, a value that is not a
// list counts as no names.
func TestOptionCoercionBundleLists(t *testing.T) {
	base := sandbox(t)
	start := filepath.Join(base, "work")
	write(t, filepath.Join(start, "x"), "")
	extra := []struct {
		value string
		want  bool
	}{{`["x"]`, true}, {`[1, "x"]`, true}, {`[1, null]`, false}, {`["y"]`, false}}
	for _, name := range []string{"bundle_stacks", "bundle_markers"} {
		var stacks []string
		if name == "bundle_stacks" {
			stacks = []string{"x"}
		}
		cases := extra
		for _, v := range optionValues {
			cases = append(cases, struct {
				value string
				want  bool
			}{v, false})
		}
		for _, c := range cases {
			env := digestEnv(rawOptions(t, name, c.value, ""), "", stacks)
			got := bundleApplies(event(start, ""), env)
			if diff := cmp.Diff(c.want, got); diff != "" {
				t.Errorf("bundleApplies(%s=%s) (-want +got):\n%s", name, c.value, diff)
			}
		}
	}
}

// bundledOutcome is the digest file a HandleBundled decision sends ("nothing" for none).
func bundledOutcome(t *testing.T, env func() (string, error)) string {
	t.Helper()
	text, err := env()
	if err != nil {
		return "error: " + err.Error()
	}
	if text == "" {
		return "nothing"
	}
	if _, rest, ok := strings.Cut(text, "# bundled "); ok {
		return strings.TrimSpace(rest)
	}
	return "other: " + text
}

// TestOptionCoercionBundledFileAndMarker pins options.file and options.marker of HandleBundled: a
// JSON string is the name; any other value is no name, and the hook sends nothing.
func TestOptionCoercionBundledFileAndMarker(t *testing.T) {
	base := sandbox(t)
	hooks := filepath.Join(base, "plugin", "hooks")
	start := filepath.Join(base, "work")
	for _, name := range []string{"x", "100"} {
		write(t, filepath.Join(hooks, name), "# bundled "+name+"\n")
		write(t, filepath.Join(start, name), "")
	}
	want := map[string]map[string]string{
		"file":   {`"100"`: "100", `"x"`: "x"},
		"marker": {`"100"`: "x", `"x"`: "x"},
	}
	for _, name := range []string{"file", "marker"} {
		rest, stacks := `"marker": "x"`, []string{"elixir"} // file: the stack is present, no marker walk
		if name == "marker" {
			rest, stacks = `"file": "x"`, nil
		}
		for _, v := range append(optionValues, `""`) {
			env := digestEnv(rawOptions(t, name, v, rest), hooks, stacks)
			got := bundledOutcome(t, func() (string, error) {
				d, err := HandleBundled(t.Context(), event(start, ""), env)
				return strings.Join(d.Context, "\n\n"), err
			})
			wanted, ok := want[name][v]
			if !ok {
				wanted = "nothing"
			}
			if diff := cmp.Diff(wanted, got); diff != "" {
				t.Errorf("HandleBundled(%s=%s) (-want +got):\n%s", name, v, diff)
			}
		}
	}
}
