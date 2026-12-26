package mdscan

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestLinks(t *testing.T) {
	cases := map[string]struct {
		text string
		want []Link
	}{
		"plain":                 {"[a](b.md)", []Link{{"b.md", 1}}},
		"percent encoded":       {"[a](my%20doc.md)", []Link{{"my doc.md", 1}}},
		"bad percent":           {"[a](100%.md) [b](a%zz.md)", []Link{{"100%.md", 1}, {"a%zz.md", 1}}},
		"angle brackets":        {"[b](<other doc.md>)", []Link{{"other doc.md", 1}}},
		"single quoted":         {"[c](c.md 'title')", []Link{{"c.md", 1}}},
		"double quoted":         {`[c](c.md "a ) title")`, []Link{{"c.md", 1}}},
		"paren title":           {"[c](c.md (title))", []Link{{"c.md", 1}}},
		"title next line":       {"[c](c.md\n'title')", []Link{{"c.md", 1}}},
		"balanced parens":       {"[c](a_(b).md)", []Link{{"a_(b).md", 1}}},
		"paren after space":     {"[c](spec (draft).md)", []Link{{"spec (draft).md", 1}}},
		"anchor":                {"[c](c.md#part) [d](d.md#a-(b)) [e](#only)", []Link{{"c.md", 1}, {"d.md", 1}, {"", 1}}},
		"escaped brackets":      {`[a \[b\]](c.md) [d\](e.md)`, []Link{{"c.md", 1}}},
		"escaped paren":         {`[a](c\).md)`, []Link{{"c).md", 1}}},
		"image in a link":       {"[![i](i.png)](p.md)", []Link{{"i.png", 1}, {"p.md", 1}}},
		"fenced block":          {"```\n[x](nowhere.md)\n```\n[y](y.md)", []Link{{"y.md", 4}}},
		"tilde fence CRLF":      {"~~~\r\n[x](nowhere.md)\r\n~~~\r\n[y](y.md)\r\n", []Link{{"y.md", 4}}},
		"code span":             {"`[x](nowhere.md)` [`code`](y.md)", []Link{{"y.md", 1}}},
		"wrapped text":          {"see\n[a long\ntext](y.md)", []Link{{"y.md", 3}}},
		"no closing paren":      {"[a](b.md and text", nil},
		"empty":                 {"[a]() [b]( )", nil},
		"text in between":       {"[a](b c.md)", nil},
		"past the cap":          {"[a](" + strings.Repeat("x", maxLinkTail) + ".md)", nil},
		"list items":            {"- use the ` key\n- [a](gone.md) and `x`", []Link{{"gone.md", 2}}},
		"ordered items":         {"1. use the ` key\n2) [a](gone.md) and `x`", []Link{{"gone.md", 2}}},
		"heading":               {"# The ` sign\n[a](gone.md) `x`", []Link{{"gone.md", 2}}},
		"setext heading":        {"The ` sign\n===\n[a](gone.md) `x`", []Link{{"gone.md", 3}}},
		"thematic break":        {"a ` b\n***\n[a](gone.md) `x`", []Link{{"gone.md", 3}}},
		"table rows":            {"| ` | [a](gone.md) |\n| `x` | b |", []Link{{"gone.md", 1}}},
		"quote starts":          {"a ` b\n> [a](gone.md) `x`", []Link{{"gone.md", 2}}},
		"quote goes deeper":     {"> a ` b\n>> [a](gone.md) `x`", []Link{{"gone.md", 2}}},
		"quoted blank line":     {"> a ` b\n>\n> [a](gone.md) `x`", []Link{{"gone.md", 3}}},
		"quoted list":           {"> - a ` b\n> - [a](gone.md) `x`", []Link{{"gone.md", 2}}},
		"quoted title":          {"> [c](c.md\n> 'title')", []Link{{"c.md", 1}}},
		"lazy quote line":       {"> a `b\n[x](nowhere.md)` c", nil},
		"fence in a list":       {"- ```sh\n  make\n  ```\n\n[a](gone.md)", []Link{{"gone.md", 5}}},
		"open fence in a list":  {"- ```sh\n  make\n\n[a](gone.md)", []Link{{"gone.md", 4}}},
		"pipe table header":     {"` | b\n--- | ---\n[a](gone.md) | `x`", []Link{{"gone.md", 3}}},
		"pipe table rows":       {"a | b\n:-|-:\nc ` | d\n[a](gone.md) | `x`", []Link{{"gone.md", 4}}},
		"pipe table row, span":  {"a | b\n--|--\n` | [a](gone.md)\n`x` | b", []Link{{"gone.md", 3}}},
		"quoted pipe table":     {"> a | b\n> -|-\n> ` | c\n> [a](gone.md) `", []Link{{"gone.md", 4}}},
		"table ends at blank":   {"a|b\n-|-\n\nx `\n[n](nowhere.md) `", nil},
		"table ends at a list":  {"a|b\n-|-\n- x `\n  [n](nowhere.md) `", nil},
		"pipe without table":    {"a ` | b\n[n](nowhere.md) `", nil},
		"cell count differs":    {"a ` | b | c\n-|-\n[n](nowhere.md) `", nil},
		"fence in item 10":      {"10. ```\n    [x](nowhere.md)\n    ```\n[a](gone.md)", []Link{{"gone.md", 4}}},
		"title CRLF":            {"[c](c.md 'title'\r\n)\r\n", []Link{{"c.md", 1}}},
		"blank line ends spans": {"a ` b\n\n[a](x.md) ` c", []Link{{"x.md", 3}}},
		"two backslashes":       {`[a\\](b.md)`, []Link{{"b.md", 1}}},
		"newline in angles":     {"[a](<b\nc.md>)", nil},
		"angles, paren title":   {"[a](<a.md> (title))", []Link{{"a.md", 1}}},
		"space after title":     {"[a](b.md 'title' )", []Link{{"b.md", 1}}},
		"escaped quote":         {`[a](b.md "x \" y")`, []Link{{"b.md", 1}}},
		"spaces in angles":      {"[a](< b.md >)", []Link{{"b.md", 1}}},
		"space in parens":       {"[a](x(y z).md)", []Link{{"x(y z).md", 1}}},
		"two-line code span":    {"`a\nb` [c](c.md)", []Link{{"c.md", 2}}},
		"escaped punctuation":   {`[a](my\_doc.md) [b](<a\>b.md>) [c](a\b.md)`, []Link{{"my_doc.md", 1}, {"a>b.md", 1}, {`a\b.md`, 1}}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := Links(c.text); !slices.Equal(got, c.want) {
				t.Errorf("Links(%q) = %+v, want %+v", c.text, got, c.want)
			}
		})
	}
}

func TestRow(t *testing.T) {
	for line, want := range map[string][]string{
		"| a | b |":      {"a", "b"},
		"| a | b":        {"a", "b"}, // the trailing pipe is optional
		"a | b":          {"a", "b"}, // and the leading one
		`| a | b \|`:     {"a", "b |"},
		`| a \| b | c |`: {"a | b", "c"},
		"|a||":           {"a", ""},
		"| a |   |":      {"a", ""},
		"  |x|  ":        {"x"},
		"|":              {""},
		"":               {""},
	} {
		t.Run(line, func(t *testing.T) {
			if got := Row(line); !slices.Equal(got, want) {
				t.Errorf("Row(%q) = %q, want %q", line, got, want)
			}
		})
	}
}

// Damaged or generated text: no destination is read far past the place where it is rejected, so
// what is read does not grow with maxLinkTail for every "](". Bytes are counted, not time.
func TestLinksOnManyUnclosedTargets(t *testing.T) {
	const size, perByte = 200_000, 40 // maxParenDepth openings of two bytes, less than one per byte read
	for name, unit := range map[string]string{
		"parentheses":   "](",
		"angle":         "](<",
		"paren title":   "](a (",
		"paren in text": "]( x ](",
	} {
		t.Run(name, func(t *testing.T) {
			text := strings.Repeat(unit, size/len(unit))
			if got := Links(text); len(got) != 0 {
				t.Errorf("Links(%q repeated) = %v, want none", unit, got)
			}
			read := 0
			for i := range text {
				if strings.HasPrefix(text[i:], "](") {
					_, n, _ := destination(tail(text, i+2))
					read += n
				}
			}
			if read > perByte*len(text) {
				t.Errorf("destination reads %d bytes of the %d of %q repeated, want at most %d per byte", read, len(text), unit, perByte)
			}
		})
	}
}

// The bounds are CommonMark's: at most 32 nested parentheses, no unescaped "<" in an angle
// destination and no unescaped "(" in a title in parentheses.
func TestLinksDestinationLimits(t *testing.T) {
	deep := func(n int) string { return "a" + strings.Repeat("(", n) + strings.Repeat(")", n) }
	for name, tc := range map[string]struct {
		text string
		want []Link
	}{
		"32 parentheses":       {"[a](" + deep(32) + ")", []Link{{deep(32), 1}}},
		"33 parentheses":       {"[a](" + deep(33) + ")", nil},
		"angle with <":         {"[a](<b<c>)", nil},
		"angle with escaped <": {`[a](<b\<c>)`, []Link{{"b<c", 1}}},
		"title with (":         {"[a](b (c(d))", nil},
		"title with escaped (": {`[a](b (c\(d))`, []Link{{"b", 1}}},
		"quoted title with (":  {`[a](b "c(d")`, []Link{{"b", 1}}},
	} {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(tc.want, Links(tc.text)); diff != "" {
				t.Errorf("Links(%q) mismatch (-want +got):\n%s", tc.text, diff)
			}
		})
	}
}
