package credochanged

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrun"
)

// pwdProbe names the file into which the test binary, run as a Mix (first argument credo), writes
// its PWD before it reports no issue; a child that lost the variable fails and runs no test.
const pwdProbe = "CREDOCHANGED_PWD_PROBE"

func init() {
	if len(os.Args) < 2 || os.Args[1] != "credo" {
		return
	}
	if err := os.WriteFile(os.Getenv(pwdProbe), []byte(os.Getenv("PWD")), 0o644); err != nil {
		os.Exit(1)
	}
	fmt.Println(`{"issues":[]}`)
	os.Exit(0)
}

func TestRunCredoSetsPWD(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(top, "link")
	linkErr := os.Symlink(dir, link)
	stale := t.TempDir()
	t.Setenv("PWD", stale)
	got := filepath.Join(top, "pwd")
	t.Setenv(pwdProbe, got)
	for _, tc := range []struct{ name, root string }{{"folder", dir}, {"symlinked folder", link}} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.root == link && linkErr != nil {
				t.Skip(linkErr)
			}
			// Windows has no PWD to keep: os/exec leaves it alone there.
			want := tc.root
			if runtime.GOOS == "windows" {
				want = stale
			}
			_, err := runCredo(t.Context(), tc.root, "lib/a.ex", 20*time.Second, mixrun.Command{Runner: "mix", Args: []string{self}})
			if err != nil {
				t.Fatalf("runCredo = %v", err)
			}
			if pwd, err := os.ReadFile(got); err != nil || string(pwd) != want {
				t.Errorf("PWD of the child = %q, %v, want %q", pwd, err, want)
			}
		})
	}
}
