package childenv

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestWithPWD(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(top)
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(top, "link")
	linkErr := os.Symlink(dir, link)
	own := []string{"A=1", "PWD=/stale"}
	// set is own with the PWD of abs behind it; on Windows nothing is added.
	set := func(abs string) []string {
		if runtime.GOOS == "windows" {
			return own
		}
		return append(slices.Clone(own), "PWD="+abs)
	}
	for _, tc := range []struct {
		name, dir string
		env, want []string
	}{
		{name: "folder", dir: dir, env: own, want: set(dir)},
		{name: "relative folder", dir: "dir", env: own, want: set(dir)},
		{name: "symlinked folder", dir: link, env: own, want: set(link)},
		{name: "no folder", env: own, want: own},
		{name: "nil env", dir: dir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.dir == link && linkErr != nil {
				t.Skip(linkErr)
			}
			// spare room behind the slice: an append in place would show in it
			env := slices.Grow(slices.Clone(tc.env), 1)
			if tc.env == nil {
				env = nil
			}
			got := WithPWD(env, tc.dir)
			if !slices.Equal(got, tc.want) || (got == nil) != (tc.want == nil) {
				t.Errorf("WithPWD(%q, %q) = %q, want %q", tc.env, tc.dir, got, tc.want)
			}
			if spare := env[len(env):cap(env)]; len(spare) > 0 && spare[0] != "" {
				t.Errorf("WithPWD wrote %q into the caller's env", spare[0])
			}
		})
	}
}
