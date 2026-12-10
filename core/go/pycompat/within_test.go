package pycompat

import "testing"

func TestWithinOS(t *testing.T) {
	cases := []struct {
		goos, root, path string
		want             bool
	}{
		{"windows", `C:\p`, `c:\p\lib\a.ex`, true},
		{"windows", `D:/a/p`, `D:\a\p\lib\a.ex`, true},
		{"windows", `D:\a\p`, `D:\a\pq\x`, false},
		{"windows", `C:\p`, `D:\p\x`, false},
		{"windows", `D:\a\p`, `D:\a\p`, true},
		{"windows", `D:\a\Proj`, `d:/a/proj/lib/x.ex`, true},
		{"windows", `D:\a\Proj`, `d:/a/projx/lib/x.ex`, false},
		{"windows", `\\srv\sh\p`, `\\srv\sh\p\x`, true},
		{"windows", `\\srv\sh\p`, `\\srv\sh\pq\x`, false},
		{"windows", `D:\a\p\`, `D:/a/p/x/../y`, true},
		{"windows", `D:\a\p`, `D:\a\p\..\q`, false},
		{"linux", "/p", "/p/lib/a.ex", true},
		{"linux", "/p", "/p", true},
		{"linux", "/p", "/pq/a.ex", false},
		{"linux", "/p", "/P/lib/a.ex", false},
		{"linux", "/", "/a", true},
		{"linux", "/p/", "/p/x/../y", true},
		{"linux", "/p", "/p/../q", false},
		{"linux", `/p`, `\p\a`, false},
	}
	for _, c := range cases {
		if got := withinOS(c.goos, c.root, c.path); got != c.want {
			t.Errorf("withinOS(%s, %q, %q) = %v, want %v", c.goos, c.root, c.path, got, c.want)
		}
	}
}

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
		got := SplitLines(in)
		if len(got) != len(want) {
			t.Errorf("SplitLines(%q) = %q, want %q", in, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("SplitLines(%q) = %q, want %q", in, got, want)
			}
		}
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
		if !IsPySpace(r) {
			t.Errorf("IsPySpace(%U) = false", r)
		}
	}
	for _, r := range []rune{'a', '#', 0x1b} {
		if IsPySpace(r) {
			t.Errorf("IsPySpace(%U) = true", r)
		}
	}
}
