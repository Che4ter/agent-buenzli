// Package gitruntest keeps the tests that run git in their own repositories. Only tests import it.
package gitruntest

import (
	"log"
	"os"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
)

// LeaveHookRepository unsets the variables gitrun.ForeignEnv drops. A git hook sets them for the
// repository it runs in, and with them a test started from the hook makes its commits there. It is
// for TestMain: the variables a test sets itself stay.
func LeaveHookRepository() {
	env := os.Environ()
	kept := gitrun.ForeignEnv(env)
	for _, kv := range env {
		if name, _, _ := strings.Cut(kv, "="); name != "" && !slices.Contains(kept, kv) {
			if err := os.Unsetenv(name); err != nil {
				log.Fatalf("the tests would work on the repository of the git hook: %v", err)
			}
		}
	}
}
