package cargoproj

import (
	"os"
	"slices"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun/gitruntest"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
)

// childVariable makes the test binary print the variables of childEnv instead of running the tests.
const childVariable = "CARGOPROJ_TEST_CHILD"

var childEnv = []string{"RUSTUP_AUTO_INSTALL", "CARGO_TERM_COLOR", "CARGO_TERM_PROGRESS_WHEN", "CARGO_TERM_QUIET", "CARGO_TERM_VERBOSE", "CARGOPROJ_TEST_PARENT"}

func TestMain(m *testing.M) {
	if os.Getenv(childVariable) != "" {
		for _, v := range childEnv {
			println(v + "=" + os.Getenv(v))
		}
		os.Exit(0)
	}
	gitruntest.LeaveHookRepository()
	os.Exit(m.Run())
}

func TestRunSetsEnvironment(t *testing.T) {
	for _, v := range slices.Concat(childEnv, []string{childVariable}) {
		t.Setenv(v, "own")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, err := Run(t.Context(), toolrun.Call{Name: exe})
	want := "RUSTUP_AUTO_INSTALL=0\nCARGO_TERM_COLOR=never\nCARGO_TERM_PROGRESS_WHEN=never\n" +
		"CARGO_TERM_QUIET=false\nCARGO_TERM_VERBOSE=false\nCARGOPROJ_TEST_PARENT=own\n"
	if err != nil || string(out.Stderr) != want {
		t.Errorf("the child saw %q, %v, want %q", out.Stderr, err, want)
	}
}
