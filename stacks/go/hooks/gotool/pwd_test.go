package gotool

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
)

// pwdProbe as the first argument turns the test binary into a child that prints its PWD and its
// GOTOOL_KEPT and exits. It is no variable, so that a child that lost the environment does not run
// the tests again.
const pwdProbe = "pwd-probe"

func init() {
	if len(os.Args) != 2 || os.Args[1] != pwdProbe {
		return
	}
	fmt.Print(os.Getenv("PWD"), "|", os.Getenv("GOTOOL_KEPT"))
	os.Exit(0)
}

// The child of Run gets the PWD of its folder; childenv holds the cases.
func TestRunSetsPWD(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stale := t.TempDir()
	t.Setenv("PWD", stale)
	t.Setenv("GOTOOL_KEPT", "yes")
	want := dir + "|yes"
	if runtime.GOOS == "windows" { // Windows has no PWD to keep: os/exec leaves it alone there
		want = stale + "|yes"
	}
	res, err := Run(t.Context(), toolrun.Call{Dir: dir, Env: os.Environ(), Name: self, Args: []string{pwdProbe}, MaxOut: 1 << 12})
	if err != nil || res.Stdout != want {
		t.Errorf("Run(%q) = %q, %v, want %q", dir, res.Stdout, err, want)
	}
}
