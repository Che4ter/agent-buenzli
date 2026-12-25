package speccheck

import (
	"encoding/json"
	"os"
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

// TestOptionCoercionBundledRulesFile pins options.file: a JSON string other than "" names the
// bundled rule file; any other value (and "") is core-spec.md.
func TestOptionCoercionBundledRulesFile(t *testing.T) {
	plugin, root := t.TempDir(), t.TempDir()
	for _, name := range []string{"x", "100", bundledRules} {
		if err := os.WriteFile(filepath.Join(plugin, name), []byte("rules "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("BUENZLI_CREDO_LOG", filepath.Join(t.TempDir(), "hook.log"))
	want := map[string]string{`"100"`: "100", `"x"`: "x"}
	for _, v := range []string{`-1`, `0`, `true`, `false`, `"100"`, `"x"`, `1.5`, `null`, `[]`, `{}`, ``, `""`} {
		_, got, _, _ := bundledRulesToSend(t.Context(), specEnv(rawOptions(t, "file", v, ""), plugin), root, false, nil)
		wanted, ok := want[v]
		if !ok {
			wanted = bundledRules
		}
		if diff := cmp.Diff(wanted, got); diff != "" {
			t.Errorf("bundledRulesToSend(file=%s) file (-want +got):\n%s", v, diff)
		}
	}
}
