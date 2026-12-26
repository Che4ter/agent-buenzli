package setupcheck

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

// TestOptionCoercionVersionUpdate pins options.update_<harness> of elixir.version for a pin newer
// than the plugin: a string other than "" is the fix; any other value fails the detector.
func TestOptionCoercionVersionUpdate(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), dep)
	write(t, filepath.Join(p, "mix.lock"), lockWithTag("v0.10.0"))
	for _, v := range []string{`-1`, `0`, `true`, `false`, `"100"`, `"x"`, `1.5`, `null`, `[]`, `{}`, ``, `""`} {
		want := "error"
		if v == `"100"` || v == `"x"` {
			want = strings.Trim(v, `"`)
		}
		got := "error"
		if res, err := detectVersion(t.Context(), versionProbe(p, rawOptions(t, "update_claude", v, `"update_codex": "c"`))); err == nil {
			got = res.Vars["fix"]
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("detectVersion(update_claude=%s) fix (-want +got):\n%s", v, diff)
		}
	}
}
