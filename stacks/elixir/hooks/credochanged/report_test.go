package credochanged

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestParseIssues(t *testing.T) {
	for _, tc := range []struct {
		name, out string
		want      []issue
		found     bool
	}{
		{"among other output with braces", "warning {oops} text\n{\"issues\":[{\"line_no\":3,\"check\":\"A.X\",\"message\":\"m\"}],\"n\":1}\ntrailing {",
			[]issue{{Line: 3, Check: "A.X", Message: "m"}}, true},
		{"none", "{\"note\": 1}\n{\n  \"issues\": []\n}", []issue{}, true},
		{"an issue of the file", `{"issues":[{"line_no":null,"check":"X","message":"m"}]}`, []issue{{Check: "X", Message: "m"}}, true},
		{"a list after what is none", `{"issues": null} {"issues": {}} {"issues": []}`, []issue{}, true},
		{"a crash", "** (Mix) crashed {", nil, false},
		{"issues of another shape", `{"issues":[1]}`, nil, false},
		{"a cut report", `{"issues":[{"line_no":3`, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, found := parseIssues(tc.out)
			if diff := cmp.Diff(tc.want, got); diff != "" || found != tc.found {
				t.Errorf("parseIssues(%q) found %v, want %v; issues (-want +got):\n%s", tc.out, found, tc.found, diff)
			}
		})
	}
}

func TestParseFiles(t *testing.T) {
	for name, tc := range map[string]struct {
		out  string
		want []string
	}{
		"after the compiler's text": {"Compiling 1 file (.ex)\n{\"config\":{\"checks\":[{\"name\":\"A\",\"params\":{\"x\":[1,\"b\"]}}],\"files\":[\"lib/a.ex\"],\"plugins\":[]},\"system\":{}}\n", []string{"lib/a.ex"}},
		"system first":              {`{"system":{"credo":"1.7.19"},"config":{"files":["lib/a.ex"]}}`, []string{"lib/a.ex"}},
		"not verbose":               {`{"system":{"credo":"1.7.19"}}`, nil},
		"cut off":                   {`{"config":{"files":["lib/a.ex"`, nil},
		"an issue report":           {`{"issues":[]}`, nil},
		"nothing":                   {"", nil},
	} {
		t.Run(name, func(t *testing.T) {
			if got := parseFiles(tc.out); !slices.Equal(got, tc.want) {
				t.Errorf("parseFiles(%q) = %q, want %q", tc.out, got, tc.want)
			}
		})
	}
}
