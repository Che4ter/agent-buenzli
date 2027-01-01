package gitruntest

import (
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
)

// NeedConfigHooks skips the test when this Git knows no hooks in its configuration (before 2.54).
func NeedConfigHooks(tb testing.TB, repo string) {
	tb.Helper()
	const usage = 129 // the exit code for an unknown subcommand; no hook is 1
	_, _, code, err := gitrun.Run(tb.Context(), repo, []string{"hook", "list", "pre-commit"}, time.Minute, false)
	if err != nil {
		tb.Fatal(err)
	}
	if code == usage {
		tb.Skip("this Git has no hooks in its configuration")
	}
}
