package refresh

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestReplaceRef(t *testing.T) {
	const to = "v0.8.0"
	// {} is the value that changes; every other byte stays.
	edited := []struct{ name, text string }{
		{"plain", "repo = \"../p\"\nref = \"{}\"\nstacks = [\"go\"]\n"},
		{"CRLF", "repo = \"../p\"\r\nref = \"{}\"\r\nstacks = [\"go\"]\r\n"},
		{"a comment behind the value", "ref = \"{}\" # was \"v0.7.0\"\n"},
		{"single quotes", "ref = '{}'\n"},
		{"spaces and tabs", "\t ref\t=   \"{}\"  \n"},
		{"no newline at the end", "ref = \"{}\""},
		{"a byte order mark", "\uFEFFref = \"{}\"\n"},
		{"ref in another table too", "ref = \"{}\"\n[docs]\nref = \"v0.7.0\"\n"},
		{"a multi-line string holding ref", "note = \"\"\"\nref = \"v0.7.0\"\n\"\"\"\nref = \"{}\"\n"},
		{"many keys that end in ref", "note = \"\"\"\n" + strings.Repeat("xref = \"v0.7.0\"\n", maxRefLines+1) + "\"\"\"\nref = \"{}\"\n"},
		{"many values that start with the old one", "note = \"\"\"\n" + strings.Repeat("ref = \"v0.7.0-rc\"\n", maxRefLines+1) + "\"\"\"\nref = \"{}\"\n"},
		{"the value elsewhere", "repo = \"v0.7.0\"\nref = \"{}\"\n# ref = \"v0.7.0\"\n"},
	}
	for _, tc := range edited {
		t.Run(tc.name, func(t *testing.T) {
			got, err := replaceRef([]byte(strings.Replace(tc.text, "{}", "v0.7.0", 1)), to)
			if err != nil {
				t.Fatalf("replaceRef: %v", err)
			}
			if diff := cmp.Diff(strings.Replace(tc.text, "{}", to, 1), string(got)); diff != "" {
				t.Errorf("replaceRef (-want +got):\n%s", diff)
			}
		})
	}
	// The old value is text, not a pattern.
	for _, old := range []string{"v0.7.0+build.1", "a(", "[x]"} {
		t.Run("old value "+old, func(t *testing.T) {
			got, err := replaceRef([]byte("ref = \""+old+"\"\n"), to)
			if want := "ref = \"" + to + "\"\n"; err != nil || string(got) != want {
				t.Errorf("replaceRef = %q, %v, want %q, nil", got, err, want)
			}
		})
	}
	refused := []struct{ name, text, reason string }{
		{"no ref", "repo = \"../p\"\n", "no top-level `ref`"},
		{"ref that is no string", "ref = 7\n", "no top-level `ref`"},
		{"ref only in a table", "[docs]\nref = \"v0.7.0\"\n", "no top-level `ref`"},
		{"a quoted key", "\"ref\" = \"v0.7.0\"\n", "one line"},
		{"an escape in the value", "ref = \"v0.7.\\u0030\"\n", "one line"},
		{"a multi-line value", "ref = \"\"\"v0.7.0\"\"\"\n", "one line"},
		{"only a multi-line string holds the line", "\"ref\" = \"v0.7.0\"\nnote = \"\"\"\nref = \"v0.7.0\"\n\"\"\"\n", "one line"},
		{"too many such lines", "ref = \"v0.7.0\"\nnote = \"\"\"\n" + strings.Repeat("ref = \"v0.7.0\"\n", maxRefLines) + "\"\"\"\n", "lines that look like"},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			got, err := replaceRef([]byte(tc.text), to)
			var r *Refused
			if !errors.As(err, &r) || got != nil {
				t.Fatalf("replaceRef = %q, %v, want nil and a *Refused", got, err)
			}
			if !strings.Contains(r.Reason, tc.reason) || r.Error() != r.Reason {
				t.Errorf("reason = %q (Error %q), want it to hold %q", r.Reason, r.Error(), tc.reason)
			}
			want := []string{
				`set ref = "v0.8.0" in buenzli.toml`,
				"run `buenzli fetch-rules --root .`",
				"commit buenzli.toml and .claude/rules/",
			}
			if diff := cmp.Diff(want, r.Steps); diff != "" {
				t.Errorf("steps (-want +got):\n%s", diff)
			}
		})
	}
}

// Text that is no TOML is an error, not a refusal.
func TestReplaceRefOfBrokenText(t *testing.T) {
	for name, text := range map[string]string{"two ref lines": "ref = \"a\"\nref = \"b\"\n", "no TOML": "ref = \n"} {
		t.Run(name, func(t *testing.T) {
			got, err := replaceRef([]byte(text), "v0.8.0")
			var r *Refused
			if got != nil || err == nil || errors.As(err, &r) || !strings.HasPrefix(err.Error(), "read buenzli.toml: ") {
				t.Errorf("replaceRef = %q, %v, want nil and a read error", got, err)
			}
		})
	}
}
