package ruleids

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestPrefixesMatchIDPrefixesFile(t *testing.T) {
	data, err := os.ReadFile("../../id-prefixes.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for _, l := range strings.Split(string(data), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Fields(l)
		if len(f) < 2 {
			t.Fatalf("bad row %q", l)
		}
		want[f[0]] = f[1]
	}
	if diff := cmp.Diff(want, prefixes); diff != "" {
		t.Errorf("prefixes vs core/id-prefixes.txt mismatch (-want +got):\n%s", diff)
	}
}

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []Line
	}{
		{"plain", "- **ECTO-11** Use changesets.", []Line{{ID: "ECTO-11", Prefix: "ECTO", Text: "Use changesets.", No: 1, End: 1}}},
		{"star bullet", "* **OTP-17** Supervise.", []Line{{ID: "OTP-17", Prefix: "OTP", Text: "Supervise.", No: 1, End: 1}}},
		{"indented", "  - **LV-01** Text", []Line{{ID: "LV-01", Prefix: "LV", Text: "Text", No: 1, End: 1}}},
		{"crlf", "- **LV-01** Text\r\n- **LV-02** More\r\n", []Line{
			{ID: "LV-01", Prefix: "LV", Text: "Text", No: 1, End: 1}, {ID: "LV-02", Prefix: "LV", Text: "More", No: 2, End: 2}}},
		{"bom", "\xef\xbb\xbf- **LV-01** Text", []Line{{ID: "LV-01", Prefix: "LV", Text: "Text", No: 1, End: 1}}},
		{"fenced", "```\n- **LV-01** Text\n```\n- **LV-02** Out", []Line{{ID: "LV-02", Prefix: "LV", Text: "Out", No: 4, End: 4}}},
		{"in a comment", "<!--\n- **LV-01** Text\n-->\n- **LV-02** Out", []Line{{ID: "LV-02", Prefix: "LV", Text: "Out", No: 4, End: 4}}},
		{"in a comment of one line", "<!-- - **LV-01** Text -->\n- **LV-02** Out", []Line{{ID: "LV-02", Prefix: "LV", Text: "Out", No: 2, End: 2}}},
		{"in a comment after an item", "- **LV-01** In\n<!--\n- **LV-02** Text\n-->\n", []Line{{ID: "LV-01", Prefix: "LV", Text: "In", No: 1, End: 1}}},
		{"a comment behind the text stays in it", "- **LV-01** In <!-- why -->\n", []Line{{ID: "LV-01", Prefix: "LV", Text: "In <!-- why -->", No: 1, End: 1}}},
		{"in a comment indented below an item, which is part of it", "- **LV-01** In\n\n  <!-- off for now:\n  - **LV-02** Text\n  -->\n- **LV-03** Out",
			[]Line{{ID: "LV-01", Prefix: "LV", Text: "In", No: 1, End: 5, Body: []string{"<!-- off for now:", "- **LV-02** Text", "-->"}},
				{ID: "LV-03", Prefix: "LV", Text: "Out", No: 6, End: 6}}},
		{"in a comment that begins below an item and holds more", "- **LV-01** In\n  <!-- not closed\n- **LV-02** Text\n\n<!-- note -->\n- **LV-03** Out",
			[]Line{{ID: "LV-01", Prefix: "LV", Text: "In", No: 1, End: 1}, {ID: "LV-03", Prefix: "LV", Text: "Out", No: 6, End: 6}}},
		{"below an opener in the middle of a line", "- **LV-01** Opens with <!-- in HTML.\n- **LV-02** Text\n\nArrow --> here\n",
			[]Line{{ID: "LV-01", Prefix: "LV", Text: "Opens with <!-- in HTML.", No: 1, End: 1}, {ID: "LV-02", Prefix: "LV", Text: "Text", No: 2, End: 2}}},
		{"after a comment that is never closed", "<!--\n- **LV-01** Text\n", []Line{{ID: "LV-01", Prefix: "LV", Text: "Text", No: 2, End: 2}}},
		{"tilde fenced", "~~~md\n- **LV-01** Text\n~~~\n", nil},
		{"prose citation", "Prose, see ECTO-11 for more.\n- see **ECTO-11** x", nil},
		{"paren", "(OTP-17)\n- (**OTP-17**) x", nil},
		{"four digits", "- **ECTO-1234** Text", nil},
		{"unregistered", "- **APP-01** Text", []Line{{ID: "APP-01", Prefix: "APP", Text: "Text", No: 1, End: 1}}},
		{"whitespace", "- **LV-03**   a \t b   c  ", []Line{{ID: "LV-03", Prefix: "LV", Text: "a b c", No: 1, End: 1}}},
		{"retired", "- **ANDUI-50** Retired: merged into ANDUI-29; see ANDUI-29.", []Line{{
			ID: "ANDUI-50", Prefix: "ANDUI", Text: "Retired: merged into ANDUI-29; see ANDUI-29.", No: 1, End: 1, Retired: true, See: []string{"ANDUI-29"}}}},
		{"retired many", "- **LV-09** Retired: see LV-01, LV-02 and WEB-03.", []Line{{
			ID: "LV-09", Prefix: "LV", Text: "Retired: see LV-01, LV-02 and WEB-03.", No: 1, End: 1, Retired: true, See: []string{"LV-01", "LV-02", "WEB-03"}}}},
		{"retired no see", "- **LV-09** Retired: gone.", []Line{{ID: "LV-09", Prefix: "LV", Text: "Retired: gone.", No: 1, End: 1, Retired: true}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Parse(tc.in)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("Parse(text) %s mismatch (-want +got):\n%s", tc.name, diff)
			}
		})
	}
}

func TestRegistered(t *testing.T) {
	if !Registered("ECTO") || Registered("APP") {
		t.Error("Registered wrong")
	}
	if StackOf("WRITE") != "core" || StackOf("KT") != "android" || StackOf("APP") != "" {
		t.Error("StackOf wrong")
	}
}

// The Go stack's prefixes are registered for stack go; GOMOD (a go env variable) is not one.
func TestGoPrefixes(t *testing.T) {
	for _, p := range []string{"GO", "GOERR", "GOCONC", "GOTEST", "GODEP", "GOSEC", "GODESIGN"} {
		if got := StackOf(p); got != "go" {
			t.Errorf("StackOf(%q) = %q, want %q", p, got, "go")
		}
	}
	if Registered("GOMOD") {
		t.Error(`Registered("GOMOD") = true, want false`)
	}
}

// The Rust stack's prefixes are registered for stack rust.
func TestRustPrefixes(t *testing.T) {
	for _, p := range []string{"RS", "RSERR", "RSASYNC", "RSTEST", "RSDEP", "RSSEC", "RSDESIGN", "ICED"} {
		if got := StackOf(p); got != "rust" {
			t.Errorf("StackOf(%q) = %q, want %q", p, got, "rust")
		}
	}
	if Registered("RSX") {
		t.Error(`Registered("RSX") = true, want false`)
	}
}

func TestParseBody(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want map[string][]string // id -> Body
	}{
		{"single line has no body", "- **LV-01** a\n- **LV-02** b\n", map[string][]string{"LV-01": nil, "LV-02": nil}},
		{"sub-bullets and an indented paragraph after a blank line",
			"- **UNSAFE-02** One grammar:\n  - first;\n  -   second  one;\n\n  A paragraph\n  over two lines.\n\n## Next\n",
			map[string][]string{"UNSAFE-02": {"- first;", "- second one;", "A paragraph", "over two lines."}}},
		{"lazy continuation without indent", "- **LV-01** a\ncontinued here\n- **LV-02** b\n",
			map[string][]string{"LV-01": {"continued here"}, "LV-02": nil}},
		{"blank line then unindented prose ends the item", "- **LV-01** a\n\nProse after.\n", map[string][]string{"LV-01": nil}},
		{"a heading ends the item", "- **LV-01** a\n# Head\n", map[string][]string{"LV-01": nil}},
		{"a sibling list item ends the item", "- **LV-01** a\n- other item\n", map[string][]string{"LV-01": nil}},
		{"an indented fence belongs to the body", "- **LV-01** a\n  ```\n  - **LV-02** in code\n  ```\n",
			map[string][]string{"LV-01": {"```", "- **LV-02** in code", "```"}}},
		{"a blank line inside a body fence is no body line", "- **LV-01** a\n  ```\n  x\n\n  y\n  ```\n",
			map[string][]string{"LV-01": {"```", "x", "y", "```"}}},
		{"crlf body", "- **LV-01** a\r\n  - b\r\n", map[string][]string{"LV-01": {"- b"}}},
		{"indented item: deeper lines only", "  - **LV-01** a\n    - b\n  - c\n", map[string][]string{"LV-01": {"- b"}}},
		{"tab indent", "- **LV-01** a\n\t- b\n", map[string][]string{"LV-01": {"- b"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := map[string][]string{}
			for _, l := range Parse(tc.in) {
				got[l.ID] = l.Body
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("case %s mismatch (-want +got):\n%s", tc.name, diff)
			}
		})
	}
}

func TestItemText(t *testing.T) {
	l := Parse("- **LV-01** a  b\n  - c\n")[0]
	if l.Text != "a b" || l.Item() != "a b\n- c" {
		t.Fatalf("Text %q Item %q", l.Text, l.Item())
	}
	if one := Parse("- **LV-01** a\n")[0]; one.Item() != "a" {
		t.Fatalf("single-line Item %q", one.Item())
	}
}

func TestParseEnd(t *testing.T) {
	text := "# T\n\n- **LV-01** a\n  - b\n\n  c\n\n- **LV-02** one line\n\nprose\n- **LV-03** x\n  ```\n  code\n  ```\n"
	got := map[string][2]int{}
	for _, l := range Parse(text) {
		got[l.ID] = [2]int{l.No, l.End}
	}
	want := map[string][2]int{"LV-01": {3, 6}, "LV-02": {8, 8}, "LV-03": {11, 14}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Parse(text) end lines mismatch (-want +got):\n%s", diff)
	}
}

func TestParseEndPastBlankFenceLine(t *testing.T) {
	ls := Parse("- **LV-01** a\n  ```\n  x\n\n  y\n  ```\n- **LV-02** b\n")
	if len(ls) != 2 || ls[0].End != 6 || ls[1].No != 7 {
		t.Errorf("End must pass the blank fence line: %+v", ls)
	}
}

// A fence in an item body ends with the item (CommonMark: fenced code is never a lazy
// continuation): an unclosed body fence stops at the first non-blank line at the bullet's indent
// or less, so the rule lines after it are parsed and stay outside the item's No..End.
func TestParseUnclosedBodyFenceEndsWithTheItem(t *testing.T) {
	ls := Parse("- **LV-01** a\n  ```elixir\n  x\n\n- **APP-01** ours\ntext\n- **LV-02** b\n")
	if len(ls) != 3 {
		t.Fatalf("want LV-01, APP-01, LV-02: %+v", ls)
	}
	if ls[0].End != 3 || !slices.Equal(ls[0].Body, []string{"```elixir", "x"}) {
		t.Errorf("LV-01 ends at its last fence line: %+v", ls[0])
	}
	if ls[1].ID != "APP-01" || ls[1].No != 5 || ls[1].End != 6 || ls[2].ID != "LV-02" || ls[2].No != 7 {
		t.Errorf("the lines after the unclosed fence: %+v", ls[1:])
	}
}

// A closing fence is the same character, at least as long as the opener, with nothing after it
// but blanks (CommonMark); a line with an info string or the other character does not close it.
func TestParseClosingFenceRules(t *testing.T) {
	for name, tc := range map[string]struct {
		text string
		end  int
		next int // No of LV-02, 0 for none
	}{
		"info string does not close": {"- **LV-01** a\n  ```\n  ```elixir\n  - **LV-09** in code\n  ```\n- **LV-02** b\n", 5, 6},
		"shorter does not close":     {"- **LV-01** a\n  ````\n  ```\n  - **LV-09** in code\n  ````\n- **LV-02** b\n", 5, 6},
		"other char does not close":  {"- **LV-01** a\n  ```\n  ~~~\n  - **LV-09** in code\n  ```\n- **LV-02** b\n", 5, 6},
		"longer closes":              {"- **LV-01** a\n  ```\n  - **LV-09** in code\n  `````\n- **LV-02** b\n", 4, 5},
		"top-level info closer":      {"```\n```go\n- **LV-09** in code\n```\n- **LV-02** b\n", 0, 5},
	} {
		t.Run(name, func(t *testing.T) {
			ls := Parse(tc.text)
			var ids []string
			for _, l := range ls {
				ids = append(ids, l.ID)
			}
			if slices.Contains(ids, "LV-09") {
				t.Errorf("%s: a line inside the fence is no rule line: %v", name, ids)
			}
			if tc.end > 0 && (len(ls) == 0 || ls[0].ID != "LV-01" || ls[0].End != tc.end) {
				t.Errorf("%s: LV-01 End, want %d: %+v", name, tc.end, ls)
			}
			if last := ls[len(ls)-1]; last.ID != "LV-02" || last.No != tc.next {
				t.Errorf("%s: LV-02 at %d: %+v", name, tc.next, ls)
			}
		})
	}
}

func TestReplaces(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"one id", "- **OWN-01** own text *(replaces KT-01)*", []string{"KT-01"}},
		{"several ids", "- **OWN-01** own text *(replaces KT-01, KT-02,KT-03)* *(review: does it?)*", []string{"KT-01", "KT-02", "KT-03"}},
		{"broken over two lines", "- **OWN-01** own text *(replaces KT-01,\n  KT-02)*", []string{"KT-01", "KT-02"}},
		{"in the body", "- **OWN-01** own text\n\n  Why: a reason. *(replaces KT-01)*", []string{"KT-01"}},
		{"twice", "- **OWN-01** a *(replaces KT-01)* b *(replaces KT-02)*", []string{"KT-01", "KT-02"}},
		{"no id is kept as written", "- **OWN-01** own text *(replaces KT-01 and KT-02, the old one)*", []string{"KT-01 and KT-02", "the old one"}},
		{"nothing between commas", "- **OWN-01** own text *(replaces KT-01, ,)*", []string{"KT-01"}},
		{"plain words", "- **OWN-01** this replaces KT-01 (replaces KT-02)", nil},
		{"another annotation", "- **OWN-01** own text *(review: what replaces KT-01)*", nil},
		{"a code span", "- **OWN-01** write `*(replaces KT-01)*`", nil},
		{"a fence in the body", "- **OWN-01** write\n    ```text\n    *(replaces KT-01)*\n    ```\n  and *(replaces KT-02)*", []string{"KT-02"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lines := Parse(tt.text)
			if len(lines) != 1 {
				t.Fatalf("Parse(%q) = %d lines, want 1", tt.text, len(lines))
			}
			if diff := cmp.Diff(tt.want, lines[0].Replaces()); diff != "" {
				t.Errorf("Replaces of %q (-want +got):\n%s", tt.text, diff)
			}
		})
	}
}

// The note of a generated file is no part of the rule: a line with it reads as the one without.
func TestNoteIsNoPartOfTheRule(t *testing.T) {
	for _, item := range []string{"text *(check: x)*", "`(policy)` text", "*(replaces KT-01)* text"} {
		plain := "- **RS-67** " + item + "\n  - body\n"
		noted, _ := Annotate(plain, map[string]string{"RS-67": "OWN-01 in `a (b).md`"})
		if want := "- **RS-67** *(replaced by OWN-01 in `a (b).md`: follow that one)* " + item + "\n  - body\n"; noted != want {
			t.Errorf("Annotate(%q) = %q, want %q", plain, noted, want)
		}
		if diff := cmp.Diff(Parse(plain), Parse(noted)); diff != "" {
			t.Errorf("Parse of the line with a note (-without +with):\n%s", diff)
		}
	}
}

func TestWithoutNotes(t *testing.T) {
	const rules, digest = "# T\r\n- **RS-01** `(policy)` a\r\n- **RS-02** *(replaces x)* b", "1. One. (RS-01, RS-02)\r\n2. Two.\n"
	by := map[string]string{"RS-01": "OWN-01 in `a (b).md`, OWN-02 in `c.md`", "RS-02": "OWN-01 in `a.md`"}
	noted, _ := Annotate(rules, by)
	for noted, want := range map[string]string{noted: rules, AnnotateDigest(digest, by): digest, rules: rules} {
		if got := WithoutNotes(noted); got != want {
			t.Errorf("WithoutNotes(%q) = %q, want %q", noted, got, want)
		}
	}
}

func TestAnnotate(t *testing.T) {
	const text = "# T\r\n\r\n  * **RS-01** a RS-02\r\n- **RS-02** b\n```\n- **RS-01** code\n```\n- **RS-03** Retired: see RS-01.\n- **RS-011** c"
	const want = "# T\r\n\r\n  * **RS-01** *(replaced by OWN-01 in `a.md`: follow that one)* a RS-02\r\n- **RS-02** b\n```\n- **RS-01** code\n```\n- **RS-03** Retired: see RS-01.\n- **RS-011** c"
	got, found := Annotate(text, map[string]string{"RS-01": "OWN-01 in `a.md`", "RS-03": "OWN-02 in `a.md`", "RS-99": "OWN-03 in `a.md`"})
	if got != want {
		t.Errorf("Annotate = %q\nwant %q", got, want)
	}
	if diff := cmp.Diff([]string{"RS-01", "RS-02", "RS-03", "RS-011"}, found); diff != "" {
		t.Errorf("Annotate, the ids of the text (-want +got):\n%s", diff)
	}
}

// A digest line that cites a replaced rule, by its id or in a range, says so at its end.
func TestAnnotateDigest(t *testing.T) {
	const text = "<!-- cites (RS-67)\n1. RS-67\n-->\n# Digest (RS-67)\n\n1. One. (RS-68, RS-67)\r\n2. Two. (RSDESIGN-01 to RSDESIGN-20)\n- Three. (RS-670, XRS-67)\n3. Four. (RS-60 to RSDESIGN-70)\n"
	const want = "<!-- cites (RS-67)\n1. RS-67\n-->\n# Digest (RS-67)\n\n1. One. (RS-68, RS-67) *(RS-67 replaced by OWN-01 in `a.md`: follow that one)* *(RS-68 replaced by OWN-01 in `a.md`: follow that one)*\r\n" +
		"2. Two. (RSDESIGN-01 to RSDESIGN-20) *(RSDESIGN-07 replaced by OWN-02 in `a.md`: follow that one)*\n- Three. (RS-670, XRS-67)\n3. Four. (RS-60 to RSDESIGN-70)\n"
	by := map[string]string{"RS-67": "OWN-01 in `a.md`", "RS-68": "OWN-01 in `a.md`", "RSDESIGN-07": "OWN-02 in `a.md`", "RSDESIGN-21": "OWN-02 in `a.md`"}
	if got := AnnotateDigest(text, by); got != want {
		t.Errorf("AnnotateDigest = %q\nwant %q", got, want)
	}
	if got := AnnotateDigest(text, nil); got != text {
		t.Errorf("AnnotateDigest without a replaced rule = %q, want the text", got)
	}
}
