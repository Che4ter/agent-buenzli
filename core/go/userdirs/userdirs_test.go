package userdirs

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// With HOME unset, Expand must still find the account's home (it falls back to the password database on
// POSIX and to USERPROFILE on Windows) instead of leaving "~".
// Windows: os.UserHomeDir reads USERPROFILE and Home() uses it the same way; the Windows branch
// is not exercised here (HOME has no meaning there).
func TestHomeFallsBackWhenHOMEIsUnset(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME is not the Windows source")
	}
	t.Setenv("HOME", "/set/home")
	if got := Home(); got != "/set/home" {
		t.Fatalf("Home with HOME set = %q", got)
	}
	t.Setenv("HOME", "")
	home := Home()
	if home == "" {
		t.Skip("no account database home in this environment")
	}
	if got := Expand("~"); got != home || strings.HasPrefix(got, "~") {
		t.Fatalf("Expand(~) = %q, want Home %q", got, home)
	}
	if got, want := Expand("~/x"), filepath.Join(home, "x"); got != want {
		t.Fatalf("Expand(~/x) = %q, want %q", got, want)
	}
}
