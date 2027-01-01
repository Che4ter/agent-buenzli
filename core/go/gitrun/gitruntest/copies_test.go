package gitruntest_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun/gitruntest"
)

// Each copy is a folder of its own, and the folder is built once.
func TestCopies(t *testing.T) {
	built := 0
	file := filepath.Join("sub", "file")
	copyTo := gitruntest.Copies(func(tb testing.TB, dir string) {
		tb.Helper()
		built++
		out, err := exec.CommandContext(tb.Context(), "git", "config", "--get", "maintenance.auto").Output()
		if err != nil || string(out) != "false\n" {
			tb.Errorf("maintenance.auto while the folder is built = %q, %v, want false", out, err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o700); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte("one"), 0o400); err != nil {
			tb.Fatal(err)
		}
	})
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.name")
	t.Setenv("GIT_CONFIG_VALUE_0", "kept")
	before := os.Environ()
	first, second := t.TempDir(), t.TempDir()
	copyTo(t, first)
	if after := os.Environ(); !slices.Equal(slices.Sorted(slices.Values(after)), slices.Sorted(slices.Values(before))) {
		t.Errorf("the environment after the build = %q, want %q", after, before)
	}
	if err := os.WriteFile(filepath.Join(first, file), []byte("changed"), 0o600); err != nil {
		t.Fatalf("a file of the copy cannot be written: %v", err)
	}
	copyTo(t, second)
	if got, err := os.ReadFile(filepath.Join(second, file)); err != nil || string(got) != "one" || built != 1 {
		t.Errorf("second copy = %q, %v after %d builds, want \"one\" after 1", got, err, built)
	}
}
