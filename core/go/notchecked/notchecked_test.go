package notchecked

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOneLine(t *testing.T) {
	cases := []struct {
		name, in string
		limit    int
		want     string
	}{
		{"as it is", "a b/ü.rs", 20, "a b/ü.rs"},
		{"at the limit", "abcde", 5, "abcde"},
		{"over the limit", "abcdef", 5, "abcd…"},
		{"line breaks and controls", " a\nb\r\x00c\u2028d\u200be ", 20, "a b  c d e"},
		{"not UTF-8", "a\xff\xfeb", 20, "a\ufffdb"},
		{"no room", "abc", 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := OneLine(tc.in, tc.limit); got != tc.want {
				t.Errorf("OneLine(%q, %d) = %q, want %q", tc.in, tc.limit, got, tc.want)
			}
		})
	}
}

func TestWhere(t *testing.T) {
	top := t.TempDir()
	base := filepath.Join(top, "p")
	below := filepath.Join(base, "crates", "app")
	odd := filepath.Join(base, "a\nb")
	for _, d := range []string{below, odd} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Skip("cannot make the folder:", err)
		}
	}
	cases := []struct{ name, base, root, want string }{
		{"the base", base, base, "the project root"},
		{"below", base, below, "crates/app"},
		{"above", base, top, top},
		{"beside", below, odd, filepath.Join(base, "a b")},
		{"no base", "", base, base},
		{"a line break below", base, odd, "a b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Where(tc.base, tc.root); got != tc.want {
				t.Errorf("Where(%q, %q) = %q, want %q", tc.base, tc.root, got, tc.want)
			}
		})
	}
}
