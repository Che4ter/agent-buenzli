package pycompat

import (
	"fmt"
	"testing"
)

func TestSplitLinesStr(t *testing.T) {
	cases := map[string][]string{
		"":          nil,
		"a":         {"a"},
		"a\n":       {"a"},
		"a\n\nb":    {"a", "", "b"},
		"a\rb\r\nc": {"a", "b", "c"},
		"a\vb\fc\x1cd\x1de\x1ef\u0085g\u2028h\u2029i": {"a", "b", "c", "d", "e", "f", "g", "h", "i"},
		"a\x1fb": {"a\x1fb"},
		"\n":     {""},
	}
	for in, want := range cases {
		t.Run(fmt.Sprintf("%q", in), func(t *testing.T) {
			got := SplitLines(in)
			if len(got) != len(want) {
				t.Errorf("SplitLines(%q) = %q, want %q", in, got, want)
				return
			}
			for i := range got {
				if got[i] != want[i] {
					t.Errorf("SplitLines(%q) = %q, want %q", in, got, want)
				}
			}
		})
	}
}

func TestSplitLinesBytes(t *testing.T) {
	got := SplitLinesBytes([]byte("a\vb\rc\r\nd\n"))
	want := []string{"a\vb", "c", "d"}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range got {
		if string(got[i]) != want[i] {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestIsPySpace(t *testing.T) {
	for _, r := range []rune{' ', '\t', 0x1c, 0x1f, 0x85, 0xa0, 0x2028} {
		t.Run(fmt.Sprintf("%U", r), func(t *testing.T) {
			if !IsPySpace(r) {
				t.Errorf("IsPySpace(%U) = false", r)
			}
		})
	}
	for _, r := range []rune{'a', '#', 0x1b} {
		t.Run(fmt.Sprintf("%U", r), func(t *testing.T) {
			if IsPySpace(r) {
				t.Errorf("IsPySpace(%U) = true", r)
			}
		})
	}
}
