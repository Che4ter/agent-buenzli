package fileio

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
		t.Run(c.goos+" "+c.root+" "+c.path, func(t *testing.T) {
			if got := withinOS(c.goos, c.root, c.path); got != c.want {
				t.Errorf("got withinOS(%s, %q, %q) %v, want %v", c.goos, c.root, c.path, got, c.want)
			}
		})
	}
}
