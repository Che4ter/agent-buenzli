package userdirs

import (
	"path/filepath"
	"testing"
)

// XDG Base Directory Specification, "Basics": a relative path in one of the variables is ignored.
func TestRelativeXDGIgnored(t *testing.T) {
	for _, c := range []struct {
		name, env string
		folder    func() (string, bool)
		def       []string
	}{
		{"state", "XDG_STATE_HOME", State, []string{".local", "state"}},
		{"cache", "XDG_CACHE_HOME", Cache, []string{".cache"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			home, set := t.TempDir(), t.TempDir()
			t.Setenv("HOME", home)
			def := filepath.Join(append([]string{home}, c.def...)...)
			for value, want := range map[string]string{set: set, "rel/dir": def, "": def} {
				t.Setenv(c.env, value)
				if got, ok := c.folder(); !ok || got != want {
					t.Errorf("%s=%q: got %q, %v, want %q", c.env, value, got, ok, want)
				}
			}
			t.Setenv("HOME", "rel") // a relative home is no home
			t.Setenv(c.env, "")
			if got, ok := c.folder(); ok || got != "" {
				t.Errorf("relative HOME: got %q, %v, want none", got, ok)
			}
		})
	}
}
